# Album Store — CS6650 Final Mastery (ChaosArena `v1-album-store`)

**Jian Zhang · CS6650 Fall 2026** · **ChaosArena best score 190/190** · Short report: [REPORT.md](REPORT.md) · Contract: [album-store.openapi.yaml](album-store.openapi.yaml)

## Architecture

```
ChaosArena ──HTTP──▶ ALB :80 ──▶ EC2 m5.large × 4, 2 AZs (Go binary under systemd, :8080)
                                   │
                                   ├── DynamoDB (on-demand)
                                   │     albums   PK album_id
                                   │     counters PK album_id → next_seq   (atomic ADD = seq)
                                   │     photos   PK photo_id → album_id, seq, status, url
                                   ├── S3: photos/<album_id>/<photo_id>  (public-read prefix = the photo URL)
                                   └── local spool dir + in-process worker pool (Go channel, 128 workers)
```

**Upload path** (`src/server.go` `uploadPhoto` → `process`):
1. Stream the `photo` multipart part to `/var/spool/albumstore/<album>_<photo>` (never buffered in memory; up to 200 MB).
2. `seq = UpdateItem(counters, ADD next_seq 1)`: atomic, per album, across instances.
3. `PutItem(photos, status=processing, seq)`, enqueue the job on a buffered channel, return **202**.
4. A worker uploads the spool file to S3 (multipart, 16 MiB parts × 8), then `UpdateItem status=completed, url` **conditioned on** `album_id = :a AND status = processing`. If the condition fails, the photo was deleted meanwhile → the worker deletes the S3 object it just wrote.

**Delete**: `DeleteItem` conditioned on `album_id = :a` (404 if missing or in another album) → `DeleteObject` → tombstone in memory so a still-queued job is skipped.

**Crash recovery**: a spool file exists exactly while a photo is accepted but not stored. On start, `Recover()` re-enqueues every spool file whose record is still `processing`. Upload and conditional update are idempotent, so redoing is safe.

## Layout

| Path | What |
|---|---|
| `src/` | the service: `main.go` (config, wiring), `server.go` (handlers, worker), `store.go` (Store interface + in-memory impl), `dynamo.go` (DynamoDB impl), `blob.go` (S3 + local-disk impls) |
| `src/server_test.go` | unit tests on the in-memory backend: CRUD, idempotent PUT, upload→completed→delete, 400s, concurrent seq, delete-while-processing, wrong-album delete |
| `arenasim/` | local stand-in for ChaosArena: S1–S10-style correctness checks + S11–S15-style concurrent load with p50/p95/p99 |
| `terraform/` | ALB, target group, 4 EC2 (m5.large), 3 DynamoDB tables, security groups |
| `scripts/deploy.sh` | cross-compile, upload binary to S3, rolling restart over SSH |
| `scripts/run_report.py`, `runs/` | fetch a ChaosArena run, save it (email stripped), print scores and violations |

## Run locally (no AWS needed)

```bash
cd src && GOWORK=off go test -race ./...            # unit tests
GOWORK=off go run . &                               # BACKEND=local: memory store + disk files on :8080
cd ../arenasim && GOWORK=off go run . -base http://localhost:8080
```

## Deploy

```bash
BUCKET=album-store-<suffix>
aws s3 mb s3://$BUCKET --region us-west-2           # outside Terraform (Learner Lab SCP)
aws s3api put-public-access-block --bucket $BUCKET --public-access-block-configuration \
  BlockPublicAcls=true,IgnorePublicAcls=true,BlockPublicPolicy=false,RestrictPublicBuckets=false
aws s3api put-bucket-policy --bucket $BUCKET --policy '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"s3:GetObject","Resource":"arn:aws:s3:::'$BUCKET'/photos/*"}]}'
BUCKET=$BUCKET scripts/deploy.sh                    # build + upload binary
cd terraform && terraform apply -var bucket=$BUCKET -var operator_cidr=$(curl -s ifconfig.me)/32
BUCKET=$BUCKET scripts/deploy.sh --restart          # later code changes: rolling restart
```
