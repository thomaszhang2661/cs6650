# HW8: Shopping cart on MySQL (RDS) and DynamoDB

The report is [REPORT.md](REPORT.md) ([JianZhang-REPORT.pdf](JianZhang-REPORT.pdf)).

## Layout

| Path | What |
|---|---|
| `src/` | Go service (gin). `STORE=mysql`, `dynamodb` or `memory` picks the store behind one API. Every response has `X-Store-Ms`, the time spent in the store. `/stats` shows the MySQL pool counters and the server's `max_connections`. |
| `terraform/` | VPC (public and private subnets, NAT), ALB with one listener per store (`:80` mysql, `:8081` dynamodb, `:8082` memory), ECS Fargate, RDS MySQL 8.4 db.t3.micro (private, port 3306 from the tasks only), DynamoDB table plus GSI, ECR image build |
| `loadtest/cart_test.py` | the required test: 50 create, 50 add, 50 get, in the required JSON format plus `store_ms`; `--carts/--adds-per-cart/--concurrency` for load |
| `loadtest/combine.py` | Step III Part 0–1: checks 150 operations per file, writes `combined_results.json`, the comparison tables and chart |
| `loadtest/consistency.py` | read-after-write and concurrent-update experiments (calls `POST /experiments/consistency`) |
| `loadtest/history_test.py` | customer history query (`GET /customers/{id}/shopping-carts`) |
| `loadtest/cw_metrics.py` | CloudWatch metrics for a time window, to CSV |
| `loadtest/pool_chart.py`, `pool_size_chart.py`, `sustained_chart.py` | charts for the 100-session, pool-size and sustained experiments |
| `loadtest/results/` | all raw data: required tests, `combined_results.json`, `pool/` (100 sessions), `round2/` (pool sweep, full carts, history, persistence, GSI), `sustained/` (3-minute runs, 4 tasks, routing; raw runs gzipped, read with `gzip -dc`), consistency, CloudWatch CSVs |
| `screenshots/` | CloudWatch graphs (`cw-*`), AWS console screenshots (`console-*`), `verification-combined-results.png` |
| `teamates-results/` | teammates' results used in the cross-team comparison |

## Run

```bash
# local: memory store, or MySQL / DynamoDB Local in Docker
cd src && go test -race ./...
STORE=memory PORT=8080 go run .

# AWS (Learner Lab credentials in ~/.aws/credentials)
cd terraform
export DOCKER_HOST=unix://$HOME/.docker/run/docker.sock
terraform init && terraform apply -auto-approve
ALB=$(terraform output -raw mysql_url | sed 's/:80$//')

cd ../loadtest
python cart_test.py --host $ALB:80   --out results/mysql_test_results.json
python cart_test.py --host $ALB:8081 --out results/dynamodb_test_results.json
python combine.py results/mysql_test_results.json results/dynamodb_test_results.json --out results/combined_results.json
python cart_test.py --host $ALB:80 --carts 100 --adds-per-cart 10 --gets-per-cart 2 --concurrency 100 --out results/pool/mysql_c100.json
python consistency.py --host $ALB:8081 --name dynamodb --out results/consistency_dynamodb.json

cd ../terraform && terraform destroy -auto-approve
```

Variables: `db_max_open` and `db_max_idle` (MySQL pool per task, default 20), `ddb_max_idle_conns` (default 100) and `gsi_projection` (`ALL` or `KEYS_ONLY`).
