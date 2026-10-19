# Product API — HW5

A Product service for a simple online store, implemented in Go with the Gin framework.
It implements the **Product** section of [`api.yaml`](./api.yaml) exactly as specified:

| Method | Path                            | Purpose                           | Response codes     |
| ------ | ------------------------------- | --------------------------------- | ------------------ |
| `GET`  | `/products/{productId}`         | Retrieve a product                | 200, 404, 500      |
| `POST` | `/products/{productId}/details` | Add or update a product's details | 204, 400, 404, 500 |

Products are stored in memory in a `map[int32]Product` guarded by a `sync.RWMutex`.

## Repository layout

```
.
├── README.md
├── api.yaml                  # OpenAPI contract
├── test-endpoints.sh         # curl script that triggers every response code
├── screenshots/              # test, Locust, and Grafana screenshots
├── src/
│   ├── product-service.go    # server code
│   ├── go.mod / go.sum       # Go dependencies
│   └── Dockerfile            # multi-stage image build
└── terraform/                # infrastructure as code (see "Deploying to AWS")
```

## Running locally

**Prerequisites:** Go 1.23+, Docker, curl.

### With `go run`

```bash
cd src
go mod tidy                                   # first time only: fetches deps, writes go.sum
ENABLE_FAULT_INJECTION=true go run product-service.go
```

### With Docker

```bash
cd src
docker build --platform linux/amd64 -t product-service .
docker run -p 8080:8080 -e ENABLE_FAULT_INJECTION=true product-service
```

`--platform linux/amd64` matches the architecture ECS Fargate runs by default. It is needed when building on Apple Silicon.

### Configuration

| Variable                 | Default | Description                                                                                                                                                     |
| ------------------------ | ------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `PORT`                   | `8080`  | Port the server listens on. Must match `container_port` in `terraform/variables.tf`.                                                                            |
| `SEED_PRODUCTS`          | `100`   | Number of products (IDs 1..N) preloaded at startup.                                                                                                             |
| `ENABLE_FAULT_INJECTION` | `false` | When `true`, a request with header `X-Simulate-Error: 500` triggers a server panic, used to demonstrate the 500 response. Keep it off in deployed environments. |

A `GET /health` endpoint returns `{"status":"ok"}` for health checks.

## Examples: every response code

All examples assume the server runs on `localhost:8080` with fault injection enabled.
Error responses follow the spec's `Error` schema: `error` (machine-readable code), `message`, and optional `details`.

### `GET /products/{productId}`

**200 OK** — product exists

```bash
curl -i http://localhost:8080/products/1
```

```json
{
  "product_id": 1,
  "sku": "SKU-000001",
  "manufacturer": "Acme Corporation",
  "category_id": 2,
  "weight": 101,
  "some_other_id": 2
}
```

**404 Not Found** — product does not exist

```bash
curl -i http://localhost:8080/products/999999
```

```json
{
  "error": "PRODUCT_NOT_FOUND",
  "message": "Product not found",
  "details": "no product with id 999999"
}
```

**404 Not Found** — invalid ID (the spec defines no 400 for this GET, so an ID that can never exist is reported as not found)

```bash
curl -i http://localhost:8080/products/abc
```

```json
{
  "error": "PRODUCT_NOT_FOUND",
  "message": "Product not found",
  "details": "productId must be a 32-bit integer, got \"abc\""
}
```

**500 Internal Server Error** — simulated via fault injection

```bash
curl -i -H "X-Simulate-Error: 500" http://localhost:8080/products/1
```

```json
{ "error": "INTERNAL_ERROR", "message": "Internal server error" }
```

### `POST /products/{productId}/details`

**204 No Content** — valid update to an existing product (no response body)

```bash
curl -i -X POST http://localhost:8080/products/1/details \
  -H "Content-Type: application/json" \
  -d '{"product_id":1,"sku":"ABC-123-XYZ","manufacturer":"Acme Corporation","category_id":456,"weight":1250,"some_other_id":789}'
```

Confirm the update with `curl http://localhost:8080/products/1`.

**400 Bad Request** — each schema rule is checked. A few examples:

| Case                  | Request                                            | `details` in response                                                                              |
| --------------------- | -------------------------------------------------- | -------------------------------------------------------------------------------------------------- |
| Path ID below minimum | `POST /products/0/details`                         | `productId must be at least 1, got 0`                                                              |
| Malformed JSON        | body `{"product_id": 1,`                           | `malformed JSON or wrong field type: unexpected EOF`                                               |
| Empty body            | no body                                            | `request body is required`                                                                         |
| Missing fields        | body `{"product_id":1,"sku":"X"}`                  | `manufacturer is required; category_id is required; weight is required; some_other_id is required` |
| Wrong type            | `"weight":"heavy"`                                 | `malformed JSON or wrong field type: json: cannot unmarshal string into ... of type int32`         |
| Below minimum         | `"weight":-5`                                      | `weight must be at least 0, got -5`                                                                |
| String too long       | `sku` with 101 characters                          | `sku length must be 1-100 characters, got 101`                                                     |
| Body/path mismatch    | body `product_id: 2` sent to `/products/1/details` | `product_id in body (2) does not match productId in path (1)`                                      |

Example:

```bash
curl -i -X POST http://localhost:8080/products/1/details \
  -H "Content-Type: application/json" \
  -d '{"product_id":1,"sku":"X"}'
```

```json
{
  "error": "INVALID_INPUT",
  "message": "The provided input data is invalid",
  "details": "manufacturer is required; category_id is required; weight is required; some_other_id is required"
}
```

**404 Not Found** — valid body, but the product does not exist

```bash
curl -i -X POST http://localhost:8080/products/999999/details \
  -H "Content-Type: application/json" \
  -d '{"product_id":999999,"sku":"ABC-123-XYZ","manufacturer":"Acme Corporation","category_id":456,"weight":1250,"some_other_id":789}'
```

```json
{
  "error": "PRODUCT_NOT_FOUND",
  "message": "Product not found",
  "details": "no product with id 999999"
}
```

**500 Internal Server Error** — simulated via fault injection

```bash
curl -i -X POST http://localhost:8080/products/1/details \
  -H "Content-Type: application/json" -H "X-Simulate-Error: 500" \
  -d '{"product_id":1,"sku":"ABC-123-XYZ","manufacturer":"Acme Corporation","category_id":456,"weight":1250,"some_other_id":789}'
```

```json
{ "error": "INTERNAL_ERROR", "message": "Internal server error" }
```

### Automated test script

`test-endpoints.sh` runs all of the cases above and prints PASS/FAIL with each response body:

```bash
./test-endpoints.sh                                   # against localhost:8080
BASE_URL=http://<host>:8080 ./test-endpoints.sh       # against any other server
```

Results against `go run`:

![Test results with go run](screenshots/test-go-run.png)

Results inside the Docker container:

![Test results in Docker](screenshots/test-docker.png)

## Design notes

- **Data structure.** A map gives O(1) lookup and update by ID, which matches both endpoints. A `sync.RWMutex` lets concurrent GETs proceed in parallel while POSTs take an exclusive lock. Without it, concurrent map access would crash the process with an unrecoverable fatal error. The store returns copies of `Product` values, so no caller reads shared data after the lock is released.
- **POST semantics.** The spec describes POST as "add or update" and also lists 404. This implementation treats it as adding details to a product already in the catalog: unknown IDs return 404. The catalog is seeded at startup (`SEED_PRODUCTS`).
- **Validation order.** Path ID, then JSON decoding, then schema rules, then the store lookup. An invalid request returns 400 without touching shared state. All schema violations are reported together in `details`.
- **Out of scope.** The spec declares API-key and JWT security but defines no 401 for these endpoints, and authentication is not part of this assignment, so it is not implemented. Routes are served at `/products/...` without the `/v1` base path from `servers`.

## Deploying to AWS (Part III)

The whole stack (network, ECR repository, image build and push, CloudWatch logs, ECS cluster, task definition, and service) is created by Terraform.

### Prerequisites

- [Terraform](https://developer.hashicorp.com/terraform/install) 1.x
- [AWS CLI v2](https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html)
- Docker, running (Terraform builds the image through the local Docker daemon)
- An AWS Academy Learner Lab session (the ECS tasks use the lab's existing `LabRole`)

On macOS with Docker Desktop, if `/var/run/docker.sock` does not exist, point Terraform's Docker provider at Docker Desktop's socket:

```bash
export DOCKER_HOST=unix://$HOME/.docker/run/docker.sock
```

### 1. Configure credentials

Start the Learner Lab, open **AWS Details**, and copy the temporary credentials:

```bash
aws configure                                   # access key, secret key, region us-west-2
aws configure set aws_session_token <SESSION-TOKEN>
aws sts get-caller-identity                     # verify the credentials work
```

The token expires when the lab session ends. Repeat this step for every new session.

### 2. Deploy

```bash
cd terraform
terraform init                                  # downloads the AWS and Docker providers
terraform apply -auto-approve
```

This builds the image from `src/`, pushes it to ECR, and starts one Fargate task. Settings such as region, names, port, and task count are in `terraform/variables.tf`.

### 3. Find the server's public IP

Fargate assigns the task a new public IP each time it starts, so it is looked up rather than output by Terraform. From the `terraform/` directory:

```bash
IP=$(aws ec2 describe-network-interfaces \
  --network-interface-ids $(
    aws ecs describe-tasks \
      --cluster $(terraform output -raw ecs_cluster_name) \
      --tasks $(
        aws ecs list-tasks \
          --cluster $(terraform output -raw ecs_cluster_name) \
          --service-name $(terraform output -raw ecs_service_name) \
          --query 'taskArns[0]' --output text
      ) \
      --query "tasks[0].attachments[0].details[?name=='networkInterfaceId'].value" \
      --output text
  ) \
  --query 'NetworkInterfaces[0].Association.PublicIp' --output text)
echo $IP
```

The task needs a minute or so to start. If the command prints `None` or an error, wait and run it again.

### 4. Send requests

```bash
curl http://$IP:8080/health
curl http://$IP:8080/products/1
BASE_URL=http://$IP:8080 ../test-endpoints.sh
```

Every case passes except the two 500 checks: fault injection is off in the deployed container, by design, so those requests succeed normally.

Server logs are in CloudWatch under the log group `/ecs/product-service`.

### 5. Redeploy after changing the code

The image is always tagged `latest`, so Terraform does not notice code changes on its own. Force a rebuild and push, then tell ECS to start a new task with the new image:

```bash
terraform apply -auto-approve \
  -replace=docker_image.app -replace=docker_registry_image.app
aws ecs update-service \
  --cluster $(terraform output -raw ecs_cluster_name) \
  --service $(terraform output -raw ecs_service_name) \
  --force-new-deployment > /dev/null
```

The new task gets a new public IP; repeat step 3.

### 6. Clean up

```bash
terraform destroy -auto-approve
```

### Deployment evidence

`terraform apply` creating all 8 resources:

![terraform apply](screenshots/terraform-apply.png)

The ECS task running:

![ECS task running](screenshots/ecs-running.png)

The test script against the deployed server (14 passed; the two 500 checks fail as expected because fault injection is off):

![Tests against the ECS deployment](screenshots/test-ecs.png)

### Changes from the starter repo

- `src/`: replaced the album server (`main.go`) with `product-service.go`, its `go.mod` and `go.sum`, and the Part II Dockerfile, which cross-compiles a static `linux/amd64` binary.
- `terraform/variables.tf`: renamed the service and ECR repository to `product-service`. The port stays 8080, matching the server.
- `terraform/main.tf`: added `depends_on = [docker_registry_image.app]` to the ECS module, so the service is created only after the image has been pushed. Without it, Terraform sees no reference between the image push and the ECS module, and may start the service before the image exists.
- `.gitignore`: added rules for Go build output, secrets, and editor files on top of the starter's Terraform rules. `terraform/.terraform.lock.hcl` stays committed to pin provider versions.

## Load testing (Part IV)

The Locust test is in `loadtest/locustfile.py`. Raw results (CSV) are in `loadtest/results/`.

### Test design

- **Request mix: 9 GETs to 1 POST.** An online store is read-heavy: people browse far more than they edit. Weights are configurable with `READ_WEIGHT` and `WRITE_WEIGHT`.
- **Product IDs are picked at random from 1–100**, the products seeded at startup, so every request is valid and every non-2xx response counts as a real failure. Requests are grouped as `GET /products/[id]` so all IDs share one stats row.
- **No wait time between requests.** Each user sends its next request as soon as the previous one returns, which makes concurrency the only load knob.
- **Step load for the stress test** (`STEP_LOAD=1`): +50 users every 60 seconds up to 500. Holding each level for a minute makes it easy to see where throughput stops scaling.
- **`--processes 4`** for the larger runs, so the load generator itself is not the bottleneck (see below).

```bash
conda activate locust            # or any environment with locust installed
cd loadtest
# Stress test with the web UI at http://localhost:8089
STEP_LOAD=1 locust -f locustfile.py --host http://$IP:8080 --processes 4 FastProductUser
# Fixed-size headless run
locust -f locustfile.py --host http://$IP:8080 --headless -u 100 -r 20 -t 2m \
  --csv results/fast_100 FastProductUser
```

All runs target the ECS deployment (0.25 vCPU, 512 MB) in us-west-2 from a laptop in San Jose, so every request includes roughly 25–35 ms of network round trip.

### HttpUser vs FastHttpUser

Same tasks, same 100 users, 2 minutes each, single Locust process:

|                                                  | Throughput  | p50    | p95    | Locust CPU warning |
| ------------------------------------------------ | ----------- | ------ | ------ | ------------------ |
| `HttpUser`                                       | 581 req/s   | 120 ms | 190 ms | yes                |
| `FastHttpUser`                                   | 1678 req/s  | 51 ms  | 73 ms  | no                 |
| `FastHttpUser`, 4 processes (from the step test) | ~2180 req/s | 45 ms  | 57 ms  | no                 |

During the `HttpUser` run, Locust warned that its CPU was above 90%, while the server's CPU in CloudWatch peaked around 20%. The bottleneck was the load generator, not the server. Its measured latency was inflated too: responses arrived on time but the busy Python process was slow to handle them.

Both user types use gevent for concurrency. The difference is client-side CPU per request: `HttpUser` is built on `requests`, which goes through sessions, cookie handling, hooks, and urllib3 in pure Python; `FastHttpUser` uses `geventhttpclient`, whose HTTP parsing is in C. A single Locust process is limited to one CPU core, so a cheaper request means more requests per second from that core. The difference only shows up when the client is the bottleneck; if the server or network were the limit, both would measure about the same.

The third row shows that even single-process `FastHttpUser` was partly client-limited at 100 users, below Locust's 90% warning threshold. Splitting the load over 4 processes raised throughput by another 30% and lowered latency. **Lesson: when the load generator saturates, its numbers describe the load generator, not the server.**

### Stress test: where the server starts to struggle

![Requests per second](screenshots/locust-step-rps.png)
![Response times](screenshots/locust-step-latency.png)
![Users](screenshots/locust-step-users.png)

| Users   | Throughput       | p50       | p95       |
| ------- | ---------------- | --------- | --------- |
| 50      | ~1,150 req/s     | 43 ms     | 53 ms     |
| 100     | ~2,150 req/s     | 45 ms     | 57 ms     |
| **150** | **~2,850 req/s** | **48 ms** | **85 ms** |
| 200     | ~3,200 req/s     | 55 ms     | 100 ms    |
| 300     | ~3,400 req/s     | 77 ms     | 120 ms    |
| 400     | ~3,800 req/s     | 90 ms     | 180 ms    |
| 500     | ~4,000 req/s     | 100 ms    | 200 ms    |

1.86 million requests, **0 failures**.

- **Linear region (50–100 users):** doubling users doubles throughput, and latency stays at the network round trip.
- **Knee at about 150 users:** throughput growth slows and p95 jumps from 57 to 85 ms. Requests start queuing on the server.
- **Saturation (200+ users):** users grow 2.5× but throughput only about 25%, while p50 and p95 double. Little's Law checks out: at 500 users, 500 / 4,000 req/s ≈ 125 ms per request.
- **Graceful degradation:** Go serves each connection in its own goroutine, so overload shows up as queuing, not errors.

**Why it struggles: the task's CPU.** CloudWatch shows CPU at ~100% (max 99.9%) during the last steps:

![ECS CPU during the stress test](screenshots/ecs-cpu-stress.png)

Other causes are ruled out: the 4 Locust processes never warned about CPU; memory peaked at 5% (~27 MB; it grows with concurrent connections, not data, since the catalog stays at 100 products); and GET and POST latency distributions are identical at every step, so writers are not blocking readers on the lock.

### Trade-offs: request mix and the data structure

**Which operations are most common?** Reads. Shoppers browse many products for every change to the catalog. That is why the store is a map (O(1) lookup by ID) guarded by a `sync.RWMutex`, which lets many GETs hold the lock at once and gives writers exclusive access.

To test whether the lock matters, I ran 200 users with a 1:1 mix and compared it to the 9:1 mix at the same load:

| Mix                          | Throughput   | p50    | p95     |
| ---------------------------- | ------------ | ------ | ------- |
| 9 : 1 (step test, 200 users) | ~3,200 req/s | ~55 ms | ~100 ms |
| 1 : 1                        | ~2,900 req/s | 56 ms  | 100 ms  |

Raising writes from 10% to 50% left latency unchanged and cost about 10% throughput. GET and POST still had identical distributions (p50 56 ms, p99 170 ms for both), so lock contention is not a factor: the lock is held for about 100 ns per request, a tiny fraction of the per-request CPU cost. The throughput drop comes from POST being more expensive on its own (reading the body, JSON decoding, validation) while CPU is the bottleneck.

So at this scale the choice of lock barely matters; HTTP and JSON handling dominate. A read-write lock would pay off if more work happened under the lock, or with more CPU cores so that readers could truly run in parallel. With 0.25 vCPU there is little real parallelism to exploit.

## Observability (Part V)

Every request is recorded twice, as Prometheus metrics and as one JSON log line, both carrying the RED signals: **R**ate, **E**rrors (% non-2xx), and **D**uration.

### Running the stack locally

```bash
cd observability
docker compose up --build -d
```

| Service     | URL                                                                           |
| ----------- | ----------------------------------------------------------------------------- |
| Product API | http://localhost:8080                                                         |
| Prometheus  | http://localhost:9090 (targets page: `/targets`)                              |
| Grafana     | http://localhost:3000 (opens the "Product Service - RED" dashboard, no login) |

The Grafana data source and dashboard are provisioned from files in `observability/grafana/`, so the dashboard exists as soon as the stack starts. The stack is local only; it is not deployed to AWS.

Stop it with `docker compose down`.

### Metrics

The `observe()` middleware in `src/product-service.go` wraps every request and records:

| Metric                          | Type      | Labels                | Signal               |
| ------------------------------- | --------- | --------------------- | -------------------- |
| `http_requests_total`           | counter   | method, route, status | Rate                 |
| `http_request_errors_total`     | counter   | method, route         | Errors (non-2xx)     |
| `http_request_duration_seconds` | histogram | method, route         | Duration (p50 / p95) |

They are exposed at `GET /metrics`, which Prometheus scrapes every 5 seconds. Design choices:

- **Routes are labeled by template** (`/products/:productId`), never by raw path (`/products/42`). One time series per product ID would grow without bound, the "high cardinality" problem that exhausts Prometheus memory.
- **Histogram buckets start at 100 µs.** Prometheus's default buckets start at 5 ms, far above this service's sub-millisecond handlers; every request would land in the first bucket and percentiles would be meaningless.
- **The middleware is outermost**, so it also records the 500s that the recovery middleware writes after a panic.
- **Error series are initialized at zero**, so the error panel shows 0% instead of "no data" before the first error.
- Scrapes of `/metrics` itself are not measured.

### Dashboard: idle vs. loaded

The run below uses the Part IV locustfile against the local stack: about 2 minutes idle, 3 minutes of load, then idle again. `ERROR_WEIGHT=1` adds requests for nonexistent products, so the error panels have data:

```bash
cd loadtest
ERROR_WEIGHT=1 locust -f locustfile.py --host http://localhost:8080 --headless \
  -u 50 -r 10 -t 3m FastProductUser
```

The request mix is 9 valid GETs : 1 POST : 1 GET for a missing ID.

![Grafana RED dashboard](screenshots/grafana-red.png)

- **Rate:** 0 while idle; about 1,200 req/s on the GET route and 120 req/s on POST under load.
- **Errors:** 10% on the GET route under load, exactly the 1-in-10 GETs that ask for missing IDs; POST stays at 0%. The status-code panel confirms these are all 404s, no 5xx. While idle the panel is empty, because a percentage of zero requests is undefined.
- **Duration:** time spent inside the server. POST's p95 (about 0.23 ms) is clearly higher than GET's (about 0.1 ms): POST reads the body, decodes JSON, and validates every field. The spike at the start of the run is warm-up: new connections and cold code paths.

Two limits of these numbers:

1. **Histogram resolution.** Most GETs take 7–16 µs according to the logs below, but the dashboard shows a p50 of about 0.05 ms. All those requests fall in the first bucket (0–0.1 ms), and `histogram_quantile` can only interpolate linearly inside a bucket. Percentiles from a histogram are only as precise as its buckets.
2. **Server time is not user time.** The middleware starts timing when Gin receives the request. Time spent before that, queued in the TCP backlog, waiting for the Go scheduler, or waiting for CPU when the ECS task is throttled, is invisible here. In Part IV, clients saw over 100 ms at saturation while the server-side handler time stayed sub-millisecond. Client-side measurements (Locust, or a load balancer's metrics) are needed to see what users actually experience.

### Request logs

The same RED data, one JSON object per request on stdout:

```bash
cd observability
docker compose logs app --no-log-prefix | tail -n 20
docker compose logs app --no-log-prefix | grep '"status":404' | tail -n 5
```

Excerpt from the same run:

```json
{"time":"2026-10-19T04:36:53.576363186Z","level":"INFO","msg":"request","method":"POST","route":"/products/:productId/details","path":"/products/21/details","status":204,"duration_ms":0.212}
{"time":"2026-10-19T04:36:53.576394261Z","level":"INFO","msg":"request","method":"GET","route":"/products/:productId","path":"/products/99","status":200,"duration_ms":0.014}
{"time":"2026-10-19T04:36:53.577833927Z","level":"INFO","msg":"request","method":"GET","route":"/products/:productId","path":"/products/30","status":200,"duration_ms":0.133}
{"time":"2026-10-19T04:36:53.577853875Z","level":"INFO","msg":"request","method":"GET","route":"/products/:productId","path":"/products/96","status":200,"duration_ms":0.013}
{"time":"2026-10-19T04:36:53.5779386Z","level":"INFO","msg":"request","method":"POST","route":"/products/:productId/details","path":"/products/97/details","status":204,"duration_ms":0.034}
{"time":"2026-10-19T04:36:53.578764523Z","level":"INFO","msg":"request","method":"GET","route":"/products/:productId","path":"/products/850","status":404,"duration_ms":0.019}
{"time":"2026-10-19T04:36:53.578053673Z","level":"INFO","msg":"request","method":"GET","route":"/products/:productId","path":"/products/74","status":200,"duration_ms":0.012}
{"time":"2026-10-19T04:36:53.435062719Z","level":"INFO","msg":"request","method":"GET","route":"/products/:productId","path":"/products/622","status":404,"duration_ms":0.019}
```

Logs keep what metrics throw away:

- **The exact request.** The dashboard says "10% of GETs return 404"; the logs say which IDs (850, 622, ...), all outside the seeded range 1–100.
- **Exact durations and outliers.** `/products/30` took 0.133 ms, about 10× a typical GET, likely a GC pause or a scheduling delay. A histogram folds it into a bucket.
- **Both `route` and `path`.** Metrics can only use the template (cardinality), but each log line is independent, so it can carry the raw path too.

Concurrent requests are logged from different goroutines, so lines are not strictly in time order (note the timestamp going backwards above). Sort by `time` when reading them.

### Dashboard or logs?

**I look at the dashboard to notice that something is wrong and see its shape**: is it one route or all of them, did it start with a deploy, is it errors or latency, is it getting worse. It answers "what and when" at a glance, and works best while the problem is happening. **I go to the logs to find out exactly which requests were affected and why**: the specific IDs, status codes, and slow outliers. They answer "which one" after the fact, even if nobody had Grafana open at the time.
