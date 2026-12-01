# HW10: Replicated key-value store (leader-follower and leaderless)

The report is [REPORT.md](REPORT.md) ([JianZhang-HW10-REPORT.pdf](JianZhang-HW10-REPORT.pdf)). Part I write-ups: [TURBOQUANT.md](TURBOQUANT.md) (also in the report) and the draft reading post [reading-post-ch4.md](reading-post-ch4.md).

## Layout

| Path | What |
|---|---|
| `src/` | The KV node (Go, standard library only). One binary for all three roles: `MODE=leader-follower` (node `LEADER_ID` is the leader, the rest are followers) or `MODE=leaderless`. |
| `src/store.go` | In-memory map of `key → (value, version)`; `Apply` keeps only newer versions. |
| `src/node.go` | Write path (`Write`, `replicateAll`), read path (`Read`), the simulated delays, config broadcast. |
| `src/handlers.go` | HTTP API (below). |
| `src/cluster_test.go` | Part D tests against a real 5-node cluster (in-process, or a deployed one via `KV_LF_NODES` / `KV_LL_NODES`). |
| `src/store_test.go` | Version ordering, out-of-order replication, config validation. |
| `src/Dockerfile` | Distroless image of the node. |
| `loadtest/main.go` | `kvload`: open-loop Poisson load generator with Zipf keys; logs every operation to CSV. |
| `loadtest/analyze.py` | Staleness analysis, summary table and all report charts. |
| `loadtest/results/local/` | The 16 runs (CSV per run, console summary, `summary.csv`). |
| `figures/` | Report charts. |
| `docker-compose.yml` | Both clusters (10 containers) locally. |
| `scripts/local-cluster.sh` | Both clusters as local processes (no Docker). |
| `scripts/run-all.sh` | The 16 load-test runs. |
| `terraform/` | AWS: 5 EC2 nodes with fixed private IPs, each building `src/Dockerfile` and running two containers, plus an in-VPC load-test instance that uploads results to S3. |
| `loadtest/results/aws/` | The 16 AWS runs, plus `unit-tests-against-aws.txt` (Part D tests run against the deployed cluster). |
| `loadtest/results/discarded-noisy-run/` | Earlier local passes, kept for transparency: host noise, and the reset bug (REPORT 4.3). |
| `scripts/fill_report.py` | Fills the report's tables from `summary.csv`. |

## API

| Endpoint | |
|---|---|
| `POST /set` `{"key":"k","value":"v"}` | 201 `{"key","value","version","acks"}`. 400 on an empty key; `""` is a valid value. A follower answers 421 with the leader's URL. |
| `GET /get?key=k` | 200 `{"key","value","version","node","replicas","diverged"}` or 404. Reads R nodes (this one plus R−1 others) and returns the highest version. Headers `X-Replicas-Read`, `X-Replicas-Diverged`. |
| `GET /local_read?key=k` | This node's copy only, no coordination: the test endpoint. |
| `GET /config`, `PUT /config` `{"w":3,"r":3}` | Read or change W and R; a PUT on any node is applied to every node. N is the peer count (5). |
| `POST /admin/reset` | Clear every node and its counters, and start a new epoch (replication from before the reset is refused). |
| `GET /health`, `GET /stats` | Liveness; per-node counters (writes and reads coordinated, divergent reads, replication failures, out-of-order replicas ignored). |
| `POST /internal/replicate`, `GET /internal/read` | Node to node. The receiver sleeps 100 ms on replicate; a follower sleeps 50 ms on an internal read. |

## Run

```bash
# unit tests (starts two 5-node clusters in-process, real delays, ~30 s)
cd src && go test -race -v ./...

# both clusters locally, then the 16 load tests and the analysis
scripts/local-cluster.sh start
LF_NODES=http://127.0.0.1:9000,http://127.0.0.1:9001,http://127.0.0.1:9002,http://127.0.0.1:9003,http://127.0.0.1:9004 \
LL_NODES=http://127.0.0.1:9100,http://127.0.0.1:9101,http://127.0.0.1:9102,http://127.0.0.1:9103,http://127.0.0.1:9104 \
OUT=loadtest/results/local scripts/run-all.sh
python3 -m venv .venv && .venv/bin/pip install matplotlib numpy pandas
.venv/bin/python loadtest/analyze.py loadtest/results/local --figs figures/local
scripts/local-cluster.sh stop

# or with Docker
docker compose up -d --build     # lf0..lf4 on :8080-8084, ll0..ll4 on :8180-8184

# AWS (Learner Lab credentials in ~/.aws/credentials; no local Docker needed:
# each instance builds the images from the Dockerfiles)
BUCKET=kv-hw10-$RANDOM$RANDOM && aws s3 mb s3://$BUCKET --region us-west-2   # Learner Lab blocks Terraform's bucket resource
cd terraform && terraform init
terraform apply -var bucket=$BUCKET -var operator_cidr=$(curl -s https://checkip.amazonaws.com)/32   # optional: -var key_name=<key pair>
# the load-test instance starts by itself once all 10 nodes are healthy; ~20 min until s3://$BUCKET/aws/DONE
aws s3 sync s3://$BUCKET/aws ../loadtest/results/aws
KV_LF_NODES=$(terraform output -raw lf_nodes) KV_LL_NODES=$(terraform output -raw ll_nodes) \
  go test -C ../src -run Cluster -v ./...          # Part D tests against the deployed cluster (after the load test: they reset the cluster)
terraform destroy -var bucket=$BUCKET -var operator_cidr=0.0.0.0/32 && aws s3 rb s3://$BUCKET --force
```

Delays can be overridden for experiments with `AFTER_SEND_MS`, `REPLICA_APPLY_MS`, `REPLICA_READ_MS` (defaults 200/100/50).
