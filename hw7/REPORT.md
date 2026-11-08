# HW7 Report: Sync vs Async Orders, Then Serverless

Jian Zhang · CS6650 · code in `hw7/` (Go service `src/`, Lambda `lambda/`, Terraform `terraform/`, Locust and measurement scripts `loadtest/`)

```
Sync:      Locust → ALB → receiver → payment (3 s, one at a time) → 200
Async:     Locust → ALB → receiver → SNS → 202
                                     ↓
                                     SQS → processor (N workers, 3 s each)
Part III:                            SNS → Lambda (3 s each)
```
Everything ran in us-west-2 on 2026-11-08 (times in UTC), built by Terraform: a VPC 10.0.0.0/16 with public subnets 10.0.1.0/24 and 10.0.2.0/24 (ALB, NAT gateway) and private subnets 10.0.10.0/24 and 10.0.11.0/24 (ECS), an internet-facing ALB, one ECS cluster with two Fargate services (256 CPU / 512 MB, `/health` checks), the SNS topic and the SQS queue (30 s visibility, 4-day retention, 20 s long polling, raw message delivery). Locust ran from a laptop with 20 users, 100–500 ms between requests.

**How the payment bottleneck is simulated.** A sleeping goroutine does not block a thread, so `time.Sleep(3s)` alone would let every request pay in parallel. The receiver's payment processor is a buffered channel of capacity 1 used as a semaphore: a request takes the slot, sleeps 3 s and releases it, so sync orders complete one every 3 s however many arrive. In the processor, each worker goroutine is its own payment processor. The poller asks SQS only for as many messages as there are idle workers, so no message waits inside the process while its 30 s visibility timeout runs out, and a message is deleted only after its payment completes.

## Part II

### Phase 1: the synchronous system

| Test | Orders completed | Failures | Throughput | p50 | p95 | Slowest |
|---|---|---|---|---|---|---|
| Normal: 5 users, 30 s | 9 | 0 | 0.33/s | 11.6 s | 14.6 s | 14.6 s |
| Flash sale: 20 users, 60 s | 19 | 0 | **0.33/s** | **30.1 s** | 56.2 s | **56.2 s** |

**What happens to the customers?** Normal load succeeds 100%, but a 3-second payment already takes 12 s on average, because everyone shares one payment slot. In the flash sale, four times the users get exactly the same 0.33 orders/s: only 19 customers got an order through in a minute, half of them waited over 30 s, and 20 more were still in line when the test stopped. The last in line waits about users × 3 s, so the slowest order waited 56.2 s, **3.8 s short of the ALB's 60 s idle timeout**. A longer sale or a few more users and the customers at the back get 504s.

### Phase 2: the bottleneck

- Payment processor speed: 1 order per 3 s.
- With 20 concurrent customers, maximum throughput = **0.33 orders/second**. Concurrency does not help: everyone waits for the same slot.
- Flash sale demand: 20 orders/second → orders lost per second = 20 − 0.33 = **19.67**.
- What can we change? Not the payment speed, but whether the customer waits for it: accept the order immediately and verify the payment in the background.

### Phase 3: the async solution

| Same flash sale (20 users, 60 s) | Sync | Async (1 worker) |
|---|---|---|
| Orders accepted | 19 | **3,371** |
| Accepted per second | 0.33 | **56.6** |
| Median response | 30.1 s | **45 ms** |
| p95 / slowest | 56.2 s / 56.2 s | 63 ms / 243 ms |
| Failures | 0 | 0 |

Async accepted **177 times** as many orders, 100% of them, about 670 times faster. Payments did not get faster; customers stopped waiting for them. The rate is 56.6/s rather than 60/s because Locust users are closed-loop: 20 users ÷ (≈ 50 ms response + 300 ms average wait) ≈ 57 requests/s, so the load generator, not the system, set the ceiling.

### Phase 4: the queue problem

- Order acceptance rate: ~60/s (measured 56.6/s).
- Single worker: 1 order per 3 s = 0.33/s (measured 0.33/s from the processor's own counters).
- Queue growth rate: 60 − 0.33 ≈ **59.7 messages/s** (measured 56.3/s).
- Time to clear the backlog: the 60 s test left 3,350 orders, which one worker needs **≈ 2.8 hours** to clear. A full one-hour sale at 60/s would leave ≈ 215,000 orders: **≈ 7.5 days**, longer than SQS's 4-day retention, so the oldest orders would be deleted unprocessed.

CloudWatch shows the queue jumping to ≈ 3.3 K at 06:23 and staying almost flat for the next 12 minutes (Figure 2), until I purged it to start Phase 5.

### Phase 5: scaling the workers

All four runs used the same 60-second, 20-user async flash sale, starting from an empty queue. Backlog is computed exactly as orders accepted (Locust's per-request log) minus orders completed (the processor's log every 10 s), because `ApproximateNumberOfMessagesVisible` is too noisy under load: two readings five seconds apart were 286 and 2,858.

| Workers | Processing rate (measured / w ÷ 3) | Peak backlog | Time until the queue is empty (from the start of the sale) | Processor CPU, max | Memory, max |
|---|---|---|---|---|---|
| 1 | 0.33 / 0.33 orders/s | 3,350 | ≈ 2.8 h (computed; purged after 13 min) | 1% | 8 MiB |
| 5 | 1.66 / 1.67 | 3,194 | 33 min | 2% | 8 MiB |
| 20 | 6.65 / 6.67 | 2,886 | 8.4 min | 5% | 8 MiB |
| 100 | 33.1 / 33.3 | 1,420 | 1.9 min | 17% | 9 MiB |

*CPU is the share of the task's 256 CPU units (Container Insights `CpuUtilized`), memory out of 512 MiB.*

- The processing rate is workers ÷ 3 within 1% in every run: each worker is busy 3 s per order, and nothing else limits it.
- **Minimum workers to prevent buildup at 60 orders/s: 60 × 3 = 180** (168 for the 56/s Locust actually sent). 100 workers still let the queue grow at ≈ 23/s during the sale and only drained it afterwards.
- Resources are not the constraint: the workers spend their time waiting for the "payment provider", so 100 goroutines used 17% of a quarter vCPU and 9 MiB. 180–200 workers fit in the same single task; no extra ECS tasks are needed.

Figure 1 plots the backlog for the four runs; Figures 3–4 are the CloudWatch view of the same runs.

### Mock interview answers

- **How many times more orders did async accept?** 3,371 vs 19 in the same minute: about **177×**.
- **What causes queue buildup, and how do you prevent it?** Orders arriving faster than workers finish them (56/s in vs 0.33/s out). Prevent it by sizing workers for the peak arrival rate × processing time (Little's law: 60 × 3 s = 180), and by scaling on queue depth or `ApproximateAgeOfOldestMessage`, not CPU, which stays near zero here.
- **When sync, when async?** Sync when the caller needs the result to continue and the work is fast and predictable (checking a price, a login). Async when the work is slow, bursty or depends on a slow third party, and the caller can be told "accepted" and notified later, as with payment verification during a sale. The price of async is a backlog to monitor and an eventual-consistency story for the customer ("where is my confirmation?").

## Part III: Lambda instead of SQS and workers

A Go Lambda (`lambda/`, runtime `provided.al2`, 512 MB, same 3 s payment) subscribed directly to `order-processing-events`. The Terraform subscription is behind `enable_lambda` (default off), so no Locust test could reach it. I sent 10 orders with curl through the existing `/orders/async` endpoint; the REPORT lines are in `loadtest/results/lambda_reports.csv`.

*Runtime note:* `provided.al2` is what the assignment asks for, but Amazon Linux 2 reached end of life on 2026-06-30 and the runtime was deprecated on 2026-07-31 (no security patches, not offered in the console; new functions are blocked from 2027-07-29). The API still accepted it in November 2026. Outside this assignment, `provided.al2023` runs the same binary unchanged.

### Cold starts

| Orders | How they were sent | Environment | Start | Init Duration | Duration | Billed |
|---|---|---|---|---|---|---|
| 1 | first ever | A | **cold** | **66.65 ms** | 3,004 ms | 3,072 ms |
| 2 | 6 s later | A | warm | – | 3,002 ms | 3,002 ms |
| 3, 4, 5 | at the same moment | A, B, C | warm, **cold**, **cold** | –, **62.24**, **71.85 ms** | ≈ 3,003 ms | 3,002 / 3,067 / 3,075 ms |
| 6, 7, 8 | 4 s apart | C | warm | – | 3,002 ms | 3,002 ms |
| 9, 10 | after 11 min idle | D (new) | **cold**, warm | **73.87 ms**, – | ≈ 3,003 ms | 3,077 / 3,004 ms |

- **How often?** 4 cold starts in 10 orders: the very first request, every request that arrives while all existing environments are busy (orders 4 and 5 arrived together and each got a new environment), and the first request after the environments sat idle long enough to be reclaimed (11 minutes). Orders a few seconds apart always reused a warm environment.
- **Overhead:** 62–74 ms on a 3,000 ms payment, **2.1–2.5%**, and it is billed (3,072 vs 3,002 ms).
- **Does it matter?** No. The customer already has a 202 in about 0.1 s; only the background payment finishes 70 ms later. Each invocation used 19 MB of the 512 MB.

### Cost

Per order: 3 s × 0.5 GB = 1.5 GB-s × $0.0000166667 = $0.000025 (+ $0.0000002 per request beyond 1 M).

| Orders per month | Lambda | ECS (2 always-on tasks, the assignment's figure) |
|---|---|---|
| 10,000 (the assignment's example) | **$0**: 15,000 GB-s, inside the free tier | $17 |
| 266,667 | $0: exactly the 400,000 GB-s free tier | $17 |
| ≈ 950,000 | ≈ $17: break-even | $17 |
| 13 M (5 orders/s around the clock, the scenario's normal load) | **≈ $320** | $17 (one task with 15 workers is enough, ≈ $9) |

- Free up to 400,000 ÷ 1.5 ≈ **267 K orders/month**.
- Break-even with $17/month: 266,667 + $17 ÷ $0.000025 ≈ **950 K orders/month**. (The assignment quotes ~1.7 M; with 1.5 GB-s per order and the free tier included it comes to 0.95 M.)
- Lambda bills wall-clock time, so a job that mostly *waits* is expensive on Lambda and nearly free as a sleeping goroutine. At the scenario's own 5 orders/s, Lambda costs about 20–35 times the container.
- Lambda replaces only SQS and the processor; the receiver, ALB and NAT gateway remain in both designs.

### Trade-offs observed

- **Gained:** no queue or worker count to tune: a burst becomes concurrency (a 60 orders/s sale needs ≈ 180 concurrent executions; this account's limit is 400), no processor service to monitor, no cost when idle.
- **Lost:** SQS's guarantees. SNS invokes Lambda asynchronously: an invocation that fails is retried twice and then dropped unless a dead-letter queue or on-failure destination is configured (throttled events are retried for up to 6 hours). SQS keeps every message for 4 days and redelivers it until it is deleted, and its depth and age are visible. Also lost: batching, and control of the processing rate (a fixed worker pool also protects a payment provider's own rate limit).

### Recommendation: should the startup switch?

**Not for the payment path as described; fix the operations instead.**

1. **Volume.** The scenario's normal load is 5 orders/s ≈ 13 M orders/month. There Lambda costs ≈ $320/month against $9–17 for containers; the "free" argument only holds below ≈ 267 K orders/month.
2. **Guarantees.** Payments are what must not disappear after two failed attempts. SQS retention, redelivery and a DLQ are what make the async design safe.
3. **The burnout has cheaper fixes.** Size the processor for the peak once (180–200 goroutines cost almost nothing, as measured), alarm on `ApproximateAgeOfOldestMessage` instead of raw depth, and auto-scale processor tasks on queue depth.

Lambda is the right choice for low or spiky volume (below ≈ 1 M orders/month) and for side work such as confirmation emails. If the team does adopt it for payments, it should be **SNS → SQS → Lambda** (SQS event source), which keeps the queue's guarantees and still hands scaling to AWS; the cost per order is the same.

## Appendix: Figures

<figure>
<img src="loadtest/results/backlog.png" alt="Figure 1">
<figcaption><strong>Figure 1.</strong> Backlog (orders accepted − orders completed) after the same 60 s flash sale, by worker count (<code>loadtest/analyze.py</code>).</figcaption>
</figure>

<figure>
<img src="screenshots/02_queue_depth_w1_spike_then_w5_draining.png" alt="Figure 2">
<figcaption><strong>Figure 2.</strong> CloudWatch <code>ApproximateNumberOfMessagesVisible</code> (1-minute maximum, UTC): the 1-worker spike to ≈ 3.3 K at 06:23, almost flat until the queue was purged at 06:36, then the 5-worker run filling and draining.</figcaption>
</figure>

<figure>
<img src="screenshots/03_queue_depth_w5_drains_to_zero.png" alt="Figure 3">
<figcaption><strong>Figure 3.</strong> 5 workers: a steady, linear drain from ≈ 3.1 K to 0 between 06:40 and 07:12.</figcaption>
</figure>

<figure>
<img src="screenshots/04_queue_depth_w5_w20_w100.png" alt="Figure 4">
<figcaption><strong>Figure 4.</strong> 5, 20 and 100 workers in one view: 33 min, 9 min and under 2 min to drain. The 100-worker peak reads ≈ 750 here against 1,420 computed: it lasted under 10 s, and one approximate sample per minute misses it.</figcaption>
</figure>

<figure>
<img src="screenshots/01_sqs_dashboard_w1_backlog_3276.png" alt="Figure 5">
<figcaption><strong>Figure 5.</strong> The SQS dashboard right after the 1-worker run: 3,276 messages waiting.</figcaption>
</figure>
