# HW7 Part II: synchronous vs asynchronous order processing

**The written report is [`REPORT.pdf`](REPORT.pdf)** (source `REPORT.md`). This README covers how the code is built, deployed and measured.

```
Sync:   Locust → ALB → order-receiver ── payment (3 s, one at a time) ──→ 200
Async:  Locust → ALB → order-receiver → SNS order-processing-events → 202 (< 100 ms)
                                         ↓
                                 SQS order-processing-queue
                                         ↓
                                 order-processor (WORKERS goroutines, 3 s each)
```

| Path | What |
|---|---|
| `src/` | Go service, one image with two roles (`ROLE=receiver` / `ROLE=processor`) |
| `terraform/` | VPC 10.0.0.0/16 (public 10.0.1.0/24, 10.0.2.0/24; private 10.0.10.0/24, 10.0.11.0/24; one NAT gateway), ALB, ECS cluster with two services, SNS topic, SQS queue, ECR, logs |
| `loadtest/locustfile.py` | `SyncUser` / `AsyncUser`, 100–500 ms wait, per-request CSV log |
| `loadtest/queue_watch.py` | queue depth every 5 s, plus peak / time-to-empty summary |

## How the bottleneck is simulated

`time.Sleep(3 * time.Second)` alone does not limit throughput: a sleeping goroutine does not block a thread, so every request would sleep in parallel. The receiver's `PaymentProcessor` is a buffered channel of capacity `PAYMENT_SLOTS` (1) used as a semaphore: a request takes the slot, sleeps 3 s, and gives it back, so sync orders complete one every 3 s however many arrive.

In the processor, each worker goroutine is its own payment processor (3 s per order), so the rate is `WORKERS / 3` orders per second. The poller asks SQS for at most as many messages as there are idle workers (up to 10 per call, 20 s long polling). Prefetching more would leave messages sitting in the process while their 30 s visibility timeout expires, and SQS would deliver them twice. A message is deleted only after its payment completes.

## Running it

```bash
cd terraform
terraform init
terraform apply                              # processor starts with 1 worker
ALB=$(terraform output -raw alb_url)
curl -s $ALB/health
```

Phase 5 only changes the worker count (a new task definition; ECS replaces the processor task):

```bash
terraform apply -var processor_workers=5     # then 20, then 100
```

Load tests (`conda activate locust`, from `loadtest/`):

```bash
locust -f locustfile.py --host $ALB --headless -u 5  -r 1  -t 30s --csv results/sync_normal SyncUser
locust -f locustfile.py --host $ALB --headless -u 20 -r 10 -t 60s --csv results/sync_flash  SyncUser
# async: start the queue watcher first, stop it once the queue is empty again
python queue_watch.py watch --out results/w1_queue.csv &
locust -f locustfile.py --host $ALB --headless -u 20 -r 10 -t 60s --csv results/async_flash_w1 AsyncUser
python queue_watch.py summarize results/w1_queue.csv
```

**Never subscribe a Lambda to the topic while running these tests** (Part III); the load would hit the Lambda service.

Tear down: `terraform destroy`. The NAT gateway bills by the hour even when idle.

## Phase 2 / 4 / 5 arithmetic (to compare with the measurements)

- Payment processor: 1 order per 3 s → sync throughput ≈ **0.33 orders/s**, whatever the number of users.
- 20 users asking 20 orders/s → about **19.7 orders/s** cannot be served. In practice they queue for the one slot; a request that would wait more than the ALB's 60 s idle timeout gets a 504.
- Async acceptance ≈ 60/s against 0.33/s processing → queue grows **≈ 59.7 messages/s**.
  - after the 60 s test: ≈ 3,580 messages → **≈ 179 min** to drain with one worker;
  - after a full 1 h flash sale: ≈ 215,000 messages → **≈ 7.5 days**, longer than the 4-day retention, so the oldest orders would expire unprocessed.
- Workers: 5 → 1.67/s, 20 → 6.67/s, 100 → 33.3/s; to keep up with 60/s, at least 60 × 3 = **180** concurrent workers (Little's law).

The offered load is not exactly 20 or 60 orders/s: Locust users are closed-loop (each waits for its response, then 100–500 ms). Sync users therefore spend almost all their time waiting in line; async users, answered in about 50 ms, sent a measured **≈ 56 orders/s**, close to the scenario's 60.

The payment processor is read as one global processor (one slot), not one per request: the assignment points out that a sleeping goroutine does not limit throughput and asks for a buffered channel to create the bottleneck, and Phase 4 also uses 1 order per 3 s for a single worker.

## Results (us-west-2, 2026-11-08)

Raw data in `loadtest/results/`: per-request CSVs from Locust, `w*_progress.csv` (backlog every 10 s), `w*_resources.csv` (processor CPU/memory per minute), `summary.md` and `backlog.png` from `loadtest/analyze.py`.

### Phase 1 and 3: sync vs async under the same load

| Test | Orders accepted | Failures | Accepted/s | p50 | p95 | max |
|---|---|---|---|---|---|---|
| sync, 5 users, 30 s | 9 | 0 | 0.33 | 11.6 s | 14.6 s | 14.6 s |
| sync, 20 users, 60 s | 19 | 0 | **0.33** | **30.1 s** | 56.2 s | 56.2 s |
| async, 20 users, 60 s (1 worker) | **3,371** | 0 | **56.6** | **45 ms** | 63 ms | 243 ms |

- **Sync:** four times the users, the same 0.33 orders/s. In one minute of flash sale 19 customers got an order through, half of them waited more than 30 s, and 20 more were still waiting when the test stopped (Locust drops in-flight requests at the end, so they are not counted). The last in line waits about users × 3 s (5 users: 14.6 s; 20 users: 56.2 s), so the slowest order was **3.8 s short of the ALB's 60 s idle timeout**: run any longer, or add a few users, and the customers at the back get 504s.
- **Async:** 3,371 orders accepted in the same minute, **≈ 177 times** as many, all in under a quarter of a second. Payments did not get faster; customers just stopped waiting for them.

### Phase 4 and 5: the queue, by worker count

![backlog by worker count](loadtest/results/backlog.png)

Backlog = orders accepted (Locust log) − orders completed (processor log). SQS's `ApproximateNumberOfMessagesVisible` is too noisy under load for exact numbers (successive readings of 286 and 2,858 five seconds apart), so CloudWatch is used for the screenshots and this for the figures.

| Workers | Processing rate (measured / w÷3) | Peak backlog | Time until empty | Processor CPU (max, of 256 units) | Memory (max, of 512 MiB) |
|---|---|---|---|---|---|
| 1 | 0.33 / 0.33 orders/s | 3,350 | ≈ 2.8 h at that rate (queue purged after 13 min) | 2.4 (1 %) | 8 |
| 5 | 1.66 / 1.67 | 3,194 | 33 min | 6.1 (2 %) | 8 |
| 20 | 6.65 / 6.67 | 2,886 | 8.4 min | 12.0 (5 %) | 8 |
| 100 | 33.1 / 33.3 | 1,420 | 1.9 min | 43.3 (17 %) | 9 |

- The rate is exactly workers ÷ 3: each worker is busy for 3 s per order, so this is Little's law with no other bottleneck.
- **Minimum to prevent buildup at 60 orders/s: 60 × 3 = 180 workers.** At 56 orders/s measured, 100 workers still let the queue grow at about 23/s during the sale, then cleared it in under a minute.
- Resources are not the limit: the workers sleep while "waiting for the payment provider", so 100 goroutines used 17 % of a quarter vCPU and 9 MiB. 180–200 workers fit in the same 256/512 task.
CloudWatch screenshots (`ApproximateNumberOfMessagesVisible`, 1-minute Maximum, UTC):

| Screenshot | Shows |
|---|---|
| [01_sqs_dashboard_w1_backlog_3276.png](screenshots/01_sqs_dashboard_w1_backlog_3276.png) | SQS dashboard right after the 1-worker run: 3,276 messages waiting |
| [02_queue_depth_w1_spike_then_w5_draining.png](screenshots/02_queue_depth_w1_spike_then_w5_draining.png) | 06:23 spike to ≈ 3.3 K with 1 worker, nearly flat for 12 min (purged at 06:36); the 5-worker run starting to drain |
| [03_queue_depth_w5_drains_to_zero.png](screenshots/03_queue_depth_w5_drains_to_zero.png) | 5 workers: gradual, linear drain from ≈ 3.1 K to 0 between 06:40 and 07:12 |
| [04_queue_depth_w5_w20_w100.png](screenshots/04_queue_depth_w5_w20_w100.png) | 5, 20 and 100 workers side by side: 33 min, 9 min, under 2 min |

The 100-worker peak reads ≈ 750 in CloudWatch against 1,420 computed: it lasted under 10 s, and one approximate sample per minute misses it.

- What causes buildup is arrival rate > processing rate for longer than the queue can absorb; it is prevented by sizing workers for the peak (or scaling on queue depth / `ApproximateAgeOfOldestMessage`), not on CPU, which stays near zero here.

## Part III: Lambda instead of SQS + workers

`lambda/` is a Go function (`provided.al2`, 512 MB, 3 s payment) subscribed straight to the `order-processing-events` topic. The subscription is created only with `-var enable_lambda=true`; leave it off for any Locust test.

**Runtime note:** `provided.al2` is what the assignment asks for, and all the measurements below use it, but it is already deprecated: Amazon Linux 2 reached end of life on 2026-06-30, the runtime was deprecated on 2026-07-31 (no more security patches; the console no longer offers it), and the API blocks creating new functions with it from 2027-07-29 ([AWS Lambda runtimes](https://docs.aws.amazon.com/lambda/latest/dg/lambda-runtimes.html)). Terraform could still create it in November 2026. For anything beyond this assignment, use `provided.al2023` (supported until 2029): the same Go binary runs unchanged, so it is only `-var lambda_runtime=provided.al2023`.

```bash
../lambda/build.sh
terraform apply -var enable_lambda=true -var processor_workers=100   # keep the current worker count
# send 5-10 orders with curl to $ALB/orders/async, then:
python ../loadtest/lambda_reports.py --start <utc> --end <utc> --out results/lambda_reports.csv
```

### Cold starts (10 orders via curl, `loadtest/results/lambda_reports.csv`)

| Order(s) | How they were sent | Environment | Start | Init Duration | Duration | Billed |
|---|---|---|---|---|---|---|
| 1 | first ever | A | **cold** | **66.65 ms** | 3,004 ms | 3,072 ms |
| 2 | 6 s later | A | warm | – | 3,002 ms | 3,002 ms |
| 3, 4, 5 | at the same moment | A, B, C | warm, **cold**, **cold** | –, **62.24**, **71.85 ms** | ≈ 3,003 ms | 3,002 / 3,067 / 3,075 ms |
| 6, 7, 8 | 4 s apart | C | warm | – | 3,002 ms | 3,002 ms |
| 9, 10 | after 11 min idle, 6 s apart | D (new) | **cold**, warm | **73.87 ms**, – | 3,002 / 3,004 ms | 3,077 / 3,004 ms |

- **4 cold starts in 10 orders.** A cold start is the first invocation **of each execution environment**: the very first request, any request that arrives while all existing environments are busy (orders 4 and 5 arrived together and got new environments), and the first request after the environments have been idle long enough to be reclaimed (order 9, after 11 minutes, got a fresh environment D). Sequential orders a few seconds apart always reused a warm one.
- **Overhead: 62–74 ms on a 3,000 ms payment, 2.1–2.5 %**, and it is billed (3,072 vs 3,002 ms). Customers never see it: the API already answered 202 in ~0.1 s, and the payment itself takes 3 s.
- Each invocation used 19 MB of the 512 MB.
- Concurrency: a 60 orders/s flash sale needs about 60 × 3 = 180 concurrent executions; this account's limit is 400, so Lambda would absorb it with no tuning at all, where ECS needed 180+ workers configured in advance.

### Cost

Per order: 3.0 s × 0.5 GB = 1.5 GB-s → $0.0000250 compute + $0.0000002 request = **$0.0000252**.

| Monthly orders | Lambda | ECS processor (one 0.25 vCPU / 0.5 GB task, always on) |
|---|---|---|
| 10,000 | $0 (15,000 GB-s, inside the free tier) | ≈ $9 |
| 266,667 | $0 (exactly the 400,000 GB-s free tier) | ≈ $9 |
| ≈ 950,000 | ≈ $17 (break-even with the assignment's 2 × $8.50) | $17 |
| 13 M (5 orders/s around the clock, the scenario's "normal") | ≈ $320 | ≈ $9 (15 workers in one task) |

- Free tier: 400,000 GB-s ÷ 1.5 = **266,667 orders/month free**; the 1 M free requests run out later.
- Break-even at $17/month: below 1 M requests the requests are free, so it is 266,667 + $17 ÷ $0.000025 ≈ **950,000 orders/month**. (The assignment quotes ~1.7 M; with 1.5 GB-s per order it comes to about 0.95 M.)
- At the steady 5 orders/s the scenario describes, Lambda costs roughly 35 times the single always-on task, because a payment that mostly *waits* is billed by wall-clock time on Lambda but costs almost nothing as a sleeping goroutine.
- Either way the order receiver, the ALB and the NAT gateway stay; Lambda only replaces SQS + the processor service.

### What changes besides cost

- **Retries:** SNS → Lambda is an asynchronous invocation. A throttled event waits in Lambda's internal queue and is retried for up to 6 hours; an invocation that *fails* is retried twice and then dropped unless an on-failure destination or DLQ is configured. SQS instead keeps every message for 4 days and redelivers until it is deleted, and its depth is visible.
- **No backlog to watch, but no buffer either:** a burst becomes concurrency, up to the account limit (400 here). Past it, events wait in Lambda's internal queue, which is not visible like SQS depth.
- **No batching** and no control over processing order or rate (e.g. to respect a payment provider's own rate limit, which a fixed worker pool enforces for free).

### Recommendation

For the startup as described, keep SNS → SQS → workers for the payment path and fix its operations, rather than switch:

1. **Volume:** the scenario's normal load is 5 orders/s ≈ 13 M orders/month, where Lambda costs about $320 vs ≈ $9 for the task; the free-tier argument only holds below ~267 K orders/month.
2. **Guarantees:** payments are exactly what should not be dropped after two failed attempts; SQS retention, redelivery and a DLQ are what make the async design safe.
3. **The burnout is fixable without Lambda:** size the processor for the peak (180+ goroutines cost almost nothing, measured above), alarm on `ApproximateAgeOfOldestMessage` instead of raw depth, and auto-scale processor tasks on queue depth.

Lambda is the right call for low or spiky volume (under ~1 M orders/month), for side work such as confirmation emails, or as a burst absorber: SNS → SQS → Lambda (SQS event source) keeps the queue's guarantees and lets AWS do the scaling.
