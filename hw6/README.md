# Product Search — HW6

The HW5 Product service (Go + Gin), extended with `GET /products/search?q=...` and deployed twice:

- **Part II:** one Fargate task (0.25 vCPU, 512 MB), load tested until it breaks.
- **Part III:** the same image behind an Application Load Balancer, with CPU-based auto scaling (2 to 4 tasks).

The HW5 Part V instrumentation is carried over and extended: Prometheus RED metrics and JSON request logs. Prometheus scrapes every task directly, so the Grafana dashboard keeps working when there are several tasks behind the ALB.

## Repository layout

```
.
├── src/
│   ├── product-service.go        # server: search, product endpoints, metrics, logs
│   ├── product-service_test.go   # bounded iteration, matching, API contract, health toggle
│   └── Dockerfile
├── terraform/                    # Part II by default; -var enable_scaling=true for Part III
│   └── modules/  network, ecr, logging, ecs, alb, autoscaling, dashboard
├── observability/
│   ├── docker-compose.yml        # Prometheus + Grafana (and the app, for local runs)
│   ├── discover-targets.sh       # finds the ECS tasks' IPs for Prometheus
│   └── grafana/dashboards/product-search.json
└── loadtest/locustfile.py        # FastHttpUser search test + step/ramp/spike shapes
```

## The search endpoint

`GET /products/search?q={query}`

| Status | When                                       |
| ------ | ------------------------------------------ |
| 200    | Always for a non-blank `q`, even with no matches |
| 400    | `q` missing or blank                       |
| 500    | Unexpected server error                    |

```json
{
  "products": [{ "product_id": 32370, "sku": "SKU-032370", "manufacturer": "Eta",
                 "category_id": 1, "weight": 2470, "some_other_id": 371,
                 "name": "Product Eta 32370" }],
  "total_count": 13,
  "search_time": "0.187ms"
}
```

- **Data:** 100,000 products are generated at startup and stored in a `sync.Map`. Names follow `Product <Brand> <ID>`, with 12 brands. Categories rotate over 10 names by `id % 10`; products carry only `category_id`, and the service maps it to a name.
- **Matching:** case-insensitive *containment* against the name or the category name. `electro` matches every Electronics product, and `PRODUCT` matches every product.
- **Bounded iteration:** each search checks **exactly 100 products, matched or not**, then stops. It returns the first 20 matches, and `total_count` counts the matches among those 100. The cost is bounded by products *checked*, not matches *found*. Stopping after 100 matches would scan the whole catalog for a rare term.
- **Deliberately not optimized:** the query is lowercased once, but each product name is lowercased again on every check. Precomputing lowercase names would shave off exactly the fixed work the experiment needs.
- **`search_time`** covers the search loop only (about 0.03–0.2 ms on a laptop). The `search_duration_seconds` histogram records the same thing, so the dashboard can compare it with whole-request time.

> **Check against `product-search.yaml`:** the field names `total_count` and `search_time`, the `search_time` format (a string in ms), and the extra `name` field on Product follow the assignment text. Adjust them in `SearchResponse` / `Product` if the YAML says otherwise.

Other endpoints: the HW5 endpoints are unchanged (`GET /products/{id}`, `POST /products/{id}/details`), plus `/health`, `/metrics`, and the admin endpoint below.

### Configuration

| Variable                 | Default  | Description                                                                 |
| ------------------------ | -------- | --------------------------------------------------------------------------- |
| `PORT`                   | `8080`   | Listen port                                                                 |
| `SEED_PRODUCTS`          | `100000` | Products generated at startup                                               |
| `ENABLE_ADMIN`           | `false`  | Enables `POST /admin/health?healthy=false\|true`, which makes this task's `/health` return 503 or 200. Terraform turns it on, for the failure experiments. |
| `ENABLE_FAULT_INJECTION` | `false`  | `X-Simulate-Error: 500` header triggers a 500 (as in HW5)                   |

The server starts listening only after seeding finishes (about 150 ms), so `/health` never says "ok" before the task can serve searches.

### Metrics added for HW6

| Metric                          | Why                                                                                     |
| ------------------------------- | --------------------------------------------------------------------------------------- |
| `search_duration_seconds`       | Search loop time alone: stays flat under load while request time grows                  |
| `search_products_checked_total` | Divided by the number of searches it must be exactly 100: the bounded-iteration check    |
| `http_requests_in_flight`       | Requests being handled now. Measured: it stays near 0 under load, because queuing happens before Go reads the request (kernel buffer, CPU throttling) |
| `process_cpu_seconds_total`     | Built into the Go client (Linux only); per-task CPU every 5 s instead of per minute       |

## Running locally

```bash
cd src
go test ./...                       # use GOWORK=off go test ./... if the repo's go.work breaks
go run .                            # http://localhost:8080
curl 'localhost:8080/products/search?q=electro'
```

## Deploying (Part II)

Prerequisites are the same as in HW5: Terraform, AWS CLI v2, a running Docker, and Learner Lab credentials (`aws configure` plus `aws configure set aws_session_token ...`, then check with `aws sts get-caller-identity`). With Docker Desktop on macOS, you may also need `export DOCKER_HOST=unix://$HOME/.docker/run/docker.sock`.

```bash
cd terraform
terraform init
terraform apply                      # 1 task, 256 CPU / 512 MB, no load balancer
```

Resource names start with `product-search`, so they don't clash with HW5's `product-service` stack. The image is tagged with a hash of `src/`, so after a code change a plain `terraform apply` rebuilds the image, pushes it, and rolls the service. The HW5 `-replace` and `force-new-deployment` steps are no longer needed.

Outputs include `dashboard_url`, the CloudWatch dashboard: ECS CPU (average, max, and min across tasks), memory, and desired/running/pending task counts. In Part III it also shows the ALB widgets.

### Find the task and verify the implementation

```bash
cd ../observability
./discover-targets.sh                # prints the task's IP:8080 and writes targets/ecs.json
IP=$(jq -r '.[0].targets[0]' targets/ecs.json)
curl "http://$IP/products/search?q=electro" | jq '{n: (.products|length), total_count, search_time}'
```

Checks before load testing:

- **Exactly 100 products per search:** the Grafana panel "Products checked per search" reads 100. The unit test `TestSearchChecksExactly100Products` checks this too.
- **Under 20 ms with 1 user:** use the server-side duration panel or `search_time`. Times measured from the laptop include about 25–35 ms of network round trip (measured in HW5), so they can't show this.
- **Some CPU load:** check ECS → service → Metrics tab, or the CloudWatch dashboard.

## Observability

```bash
cd observability
./discover-targets.sh --watch        # terminal 1: keeps Prometheus's target list in sync with ECS
docker compose up -d                 # Prometheus :9090, Grafana :3000
```

**Why not scrape through the ALB?** Each scrape of `http://<alb>/metrics` would land on a random task. Counters from different tasks would interleave into a series that jumps up and down, and `rate()` would read every drop as a counter reset. Instead, `discover-targets.sh` lists the service's running tasks, writes each task's public IP to `targets/ecs.json` with a `task` label, and Prometheus re-reads the file on its own. Tasks added by auto scaling, or killed in the resilience test, appear and disappear within about 15 s. The task security group allows the container port from `cidr_blocks` (default `0.0.0.0/0`; set your own `x.x.x.x/32` if you prefer) as well as from the ALB's security group.

Grafana dashboard "Product Search - RED + saturation":

| Row | Panels                                                                                               |
| --- | ---------------------------------------------------------------------------------------------------- |
| 1   | Rate by route · Errors % non-2xx                                                                     |
| 2   | Duration p50/p95 · **Search: whole request vs search loop alone**                                    |
| 3   | **CPU per task (% of 0.25 vCPU)**, 70%/90% lines · Search requests/s per task (load distribution)     |
| 4   | Requests in flight per task · Memory per task + number of tasks being scraped                        |
| 5   | Products checked per search (must be 100) · Requests/s by status code                                |

For the side-by-side screenshots, put this dashboard next to the CloudWatch dashboard (`terraform output dashboard_url`) for the same time window.

## Load tests (Part II)

```bash
conda activate locust
cd loadtest
# Test 1, baseline: 5 users, 2 minutes
locust -f locustfile.py --host http://$IP --headless -u 5 -r 5 -t 2m --csv results/p2_baseline SearchUser
# Test 2, breaking point: 20 users, 3 minutes
locust -f locustfile.py --host http://$IP --headless -u 20 -r 20 -t 3m --csv results/p2_breaking SearchUser
```

Users search common terms (category names, brands, and "product", in mixed case) with no wait between requests (`WAIT_MAX=0`, the default), so the user count is the only load knob. A first baseline run with a 0–100 ms wait (`WAIT_MAX=0.1`, kept in `results/p2_baseline_wait100ms*`) reached only 58 req/s and 10% CPU: the think time, not the server, limited the load.

**Measured breaking point.** With this implementation, 20 users only reach ~60% CPU (each request costs ~0.3 ms of CPU, cheaper than the assignment's estimate). A step test (`results/p2_step*`: +10 users per minute) puts the knee at ~40 users (92% CPU) and saturation at 60 users (~98% CPU), so `-u 60` (`results/p2_breaking60*`) is the load that breaks one task. Every response is checked against the contract: status 200, at most 20 products, and `total_count` ≥ the number of products returned.

Extra tests for the "stress test creatively" deliverable:

| Idea                         | Command                                                                  | What it shows                                                                 |
| ---------------------------- | ------------------------------------------------------------------------ | ----------------------------------------------------------------------------- |
| Find the exact knee          | `SHAPE=step STEP_USERS=5 STEP_TIME=60 MAX_USERS=40 locust ...`           | User count where p95 bends upward and throughput stops growing                |
| Zero-match queries           | `MISS_WEIGHT=1 locust ...`                                               | Same cost as common terms: the cost is fixed by the 100-product bound         |
| 200-character queries        | `LONG_WEIGHT=1 locust ...`                                               | Query length barely matters next to HTTP/JSON overhead                        |
| No think time                | `WAIT_MAX=0 locust ...`                                                  | Maximum pressure per user                                                     |

Screenshots to capture for each run: Locust charts (RPS, response times), the Grafana dashboard, and the CloudWatch dashboard, all over the same time window.

## Horizontal scaling (Part III)

```bash
cd terraform
terraform apply -var enable_scaling=true
terraform output alb_url             # http://product-search-alb-....elb.amazonaws.com
```

This adds:

- **ALB** (port 80): the single public entry point. It spreads requests over the healthy targets (round robin by default).
- **Target group:** target type `ip` (required for Fargate), HTTP on port 8080, health check `GET /health` every 30 s, with 2 successes to become healthy and 2 failures to become unhealthy. ECS registers each new task's IP here and deregisters stopped ones. Deregistration delay is 30 s, down from the 300 s default.
- **Auto scaling:** target tracking on `ECSServiceAverageCPUUtilization` at 70%, with min 2, max 4, and 300 s cooldowns for scale-out and scale-in.

The service keeps its public IPs, so `discover-targets.sh --watch` and Grafana keep working per task.

### Core test

Run the exact breaking-point tests against the ALB: the assignment's 20 users, and the 60 users that saturated one task in Part II:

```bash
ALB=$(terraform -chdir=../terraform output -raw alb_url)
locust -f locustfile.py --host $ALB --headless -u 20 -r 20 -t 3m --csv results/p3_core20 SearchUser
locust -f locustfile.py --host $ALB --headless -u 60 -r 60 -t 3m --csv results/p3_core60 SearchUser
```

Three minutes is about as long as auto scaling takes to *decide* to scale (see the timeline below). To also see the new tasks take traffic, run a second, longer pass, e.g. `-t 12m`. That run can also serve as the "increase the duration" exploration.

### What to expect: the scaling timeline

Derived from the configuration above. Compare it with what you measure.

| Step                                                                      | Time                                        |
| ------------------------------------------------------------------------- | ------------------------------------------- |
| CPU above 70% → scale-out alarm fires (3 consecutive 1-minute datapoints) | ~3 min, plus up to 1 min of metric delay    |
| ECS starts the task (ENI, image pull, seeding)                            | ~30–60 s                                    |
| Target becomes healthy (2 checks × 30 s)                                  | 30–60 s                                     |
| **Load → new task serving traffic**                                       | **~4–6 min**                                |
| Next scale-out allowed (scale-out cooldown)                               | 300 s after the previous one                |
| Scale-in alarm (15 datapoints below ~63%, i.e. 90% of the 70% target)     | ~15 min after load drops                    |
| Stopped task drains from the target group                                 | 30 s (deregistration delay)                 |

The gap between the "Desired" and "Running" lines on the CloudWatch task-count widget shows this delay: the decision has been made, but the capacity isn't there yet.

### Resilience test

During a run, stop one task in the console (ECS → Tasks → Stop), or with the CLI:

```bash
C=product-search-cluster
aws ecs stop-task --cluster $C --reason "resilience test" \
  --task $(aws ecs list-tasks --cluster $C --service-name product-search --query 'taskArns[0]' --output text)
```

What to watch:

- The target group: the stopped task goes to "draining", then disappears.
- Locust failures, if any, during the stop.
- The remaining tasks' CPU jumping in Grafana.
- ECS starting a replacement, because running drops below desired.

To stop several tasks at once, replace `taskArns[0]` with `taskArns[0:2]`.

### Making every target fail its health checks

`ENABLE_ADMIN` is on in the deployed tasks, so each task's `/health` can be switched to 503 directly by its IP:

```bash
for t in $(jq -r '.[].targets[0]' ../observability/targets/ecs.json); do
  curl -s -X POST "http://$t/admin/health?healthy=false"; echo
done
```

Things to look for:

- **ALB fail-open:** after about 60 s (2 failed checks × 30 s), all targets are unhealthy. An ALB whose targets are *all* unhealthy routes to all of them anyway, rather than rejecting every request: when everything fails at once, the health check itself is the likelier problem. Locust may keep succeeding.
- **ECS replacing tasks:** ECS also replaces tasks that fail their load balancer health checks. The switch lives in memory, so the replacements start healthy. Watch the task churn and the `HealthyHostCount` widget.

### Exploration recipes

Change one setting at a time with `-var`. `desired_count` is ignored after creation, so an apply between runs does not undo a scale-out. Raising `min_tasks` above the current count scales out immediately.

| Experiment                  | Command                                                                                     |
| --------------------------- | ------------------------------------------------------------------------------------------- |
| CPU target 50% / 90%        | `terraform apply -var enable_scaling=true -var cpu_target=50` (or `90`)                     |
| Min/max tasks               | `-var min_tasks=1 -var max_tasks=6`                                                         |
| Cooldowns                   | `-var scale_out_cooldown=60 -var scale_in_cooldown=600`                                     |
| Scale on requests per task  | `-var scaling_metric=requests -var request_count_target=N`, with N ≈ 70% of one task's saturated throughput from Part II × 60 |
| Scale on latency            | `-var scaling_metric=latency -var latency_target_seconds=0.05`                              |
| Gradual ramp                | `SHAPE=ramp MAX_USERS=40 RAMP_TIME=600 HOLD_TIME=300 locust ...`                            |
| Sudden spike, then recovery | `SHAPE=spike BASE_USERS=2 SPIKE_USERS=40 SPIKE_TIME=600 RECOVER_TIME=900 locust ...`        |
| Per-task CPU in CloudWatch  | `-var container_insights=enhanced` (costs more)                                             |

Shapes run without `-u/-r/-t`; they define users and duration themselves. Leave `--headless` off to watch the charts live at http://localhost:8089.

## Clean up

```bash
cd observability && docker compose down
cd ../terraform && terraform destroy
```

The ALB, the tasks, and Container Insights bill by the hour, so destroy the stack when you finish a session.
