# HW7 Group Report: Sync vs Async Orders, Then Serverless

Harshita Jogi · Sushil Khati Chhetri · Jian Zhang · CS6650

Each of us built and ran the full assignment independently, in our own AWS account (us-west-2), with the same design: a Go order receiver on ECS behind an ALB, SNS `order-processing-events` → SQS `order-processing-queue` → an ECS order processor, Terraform for the VPC (10.0.0.0/16, two public and two private subnets), ALB, ECS, SNS and SQS, and Locust from a laptop (20 users, 100–500 ms between requests). The sync payment is a buffered channel of capacity 1 used as a semaphore (a sleeping goroutine alone would not limit throughput), so sync orders complete one every 3 s; each processor worker goroutine is its own 3 s payment processor. Three independent runs give the same picture, which is the main result of this report: **the numbers below are reproducible to within a few percent.**

## Part II

### Phase 1: the synchronous system

| | Harshita | Sushil | Jian |
|---|---|---|---|
| Normal (5 users, 30 s): orders / failures | 9 / 0 | 9 / 0 | 9 / 0 |
| Normal: median / slowest wait | 12 s / 15 s | 12 s (average) / – | 11.6 s / 14.6 s |
| Flash sale (20 users, 60 s): orders / failures | 19 / 0 | 19 / 0 | 19 / 0 |
| Flash sale: median / slowest wait | 30 s / 56 s | 30 s / 56 s | 30.1 s / 56.2 s |
| Flash-sale throughput | 0.32/s (19 in 60 s) | 0.32/s | 0.33/s |

**What happens to the customers?** Four times the users, the same 0.33 orders/s: everyone queues for the one payment slot. In a minute of flash sale only 19 customers got an order through, half waited over 30 s, and the slowest waited 56 s, **4 s short of the ALB's 60 s idle timeout**. None of us saw a 504 within 60 s, but the last in line waits about users × 3 s, so a longer sale or a few more users turns waiting into errors.

### Phase 2: the bottleneck

- Payment processor speed: 1 order per 3 s.
- With 20 concurrent customers: maximum throughput = **0.33 orders/second**. Adding customers does not help; they all wait for the same slot.
- Flash sale demand: 20 orders/second → orders lost per second = 20 − 0.33 = **19.67**.
- What can we change? Not the payment speed, but whether the customer waits for it: accept the order at once and verify the payment in the background.

### Phase 3: the async solution (same flash sale, 1 worker)

| | Harshita | Sushil | Jian |
|---|---|---|---|
| Orders accepted in 60 s | 3,008 | 3,543 | 3,371 |
| Accepted per second | 50.8 | 59.8 | 56.6 |
| Median response | 63 ms | 28 ms | 45 ms |
| Failures | 1 (laptop DNS error, never reached AWS) | 1 (status 0: no response reached Locust) | 0 |
| **Async ÷ sync** | **158×** | **186×** | **177×** |

All three accepted 100% of the orders that reached AWS, 160–190 times as many as sync. Payments did not get faster; customers stopped waiting for them. The differences in acceptance rate come from the load generator, not the system: Locust users are closed-loop, so a user with a shorter round trip to us-west-2 sends more (20 users ÷ (response + ≈ 300 ms think time) ≈ 51–60 orders/s).

### Phase 4: the queue problem

- Order acceptance rate: ~60/s (measured 51–60/s).
- Single worker: 1 order per 3 s = **0.33/s**, confirmed by all three from the processor's own counters.
- Queue growth rate: 60 − 0.33 ≈ **59.7 messages/s** (measured 50–59/s).
- Time to clear the backlog: one 60 s sale leaves ≈ 3,000–3,500 orders; one worker needs **≈ 2.5–3 hours**. A full one-hour sale at 60/s would leave ≈ 215,000 orders: **≈ 7.5 days**, longer than SQS's 4-day retention, so the oldest orders would expire unprocessed.

CloudWatch's `ApproximateNumberOfMessagesVisible` jumped to the 3 K range within the minute and then stayed almost flat with one worker (Figure 2). Customers are acknowledged in milliseconds but wait hours for confirmation: the "where's my order?" calls.

### Phase 5: scaling the workers

Time until the queue is empty is measured **from the end of the 60 s sale**.

| Workers | Expected rate (w ÷ 3) | Measured rate (Sushil / Jian) | Peak queue depth (Harshita / Sushil / Jian) | Time until empty (Harshita / Sushil / Jian) | Processor CPU (Harshita / Jian) |
|---|---|---|---|---|---|
| 1 | 0.33/s | 0.33 / 0.33 | 3,017 / ≈ 3,520 / 3,350 | ≈ 2.5–3 h (computed by all three) | 2% / 1% |
| 5 | 1.67/s | 1.69 / 1.66 | 3,080 / ≈ 3,400 / 3,194 | 31 min / ≈ 35 min (estimated) / 32 min | 3% / 2% |
| 20 | 6.67/s | 6.60 / 6.65 | 2,787 / 3,096 / 2,886 | 7 min / ≈ 8 min / 7.4 min | 7% / 5% |
| 100 | 33.3/s | 32.4 / 33.1 | 1,122 / 4,141* / 1,420 | 51 s / ≈ 2 min / 51 s | 22% / 17% |

\* Sushil's 100-worker peak includes messages left from an earlier run; his Phase 4 run was two sales back to back (peak ≈ 7,000), so his peaks are not single-run values. Jian's backlog is computed exactly as orders accepted (Locust log) minus orders completed (processor log), because the CloudWatch metric is approximate: two readings five seconds apart were 286 and 2,858.

- **The processing rate is workers ÷ 3 within 3% in every run by every member**: each worker is busy 3 s per order and nothing else limits it (Little's law).
- **Minimum workers to prevent buildup at 60 orders/s: 60 × 3 = 180** (≈ 200 with headroom). Even 100 workers let the queue grow by ≈ 18–28/s during the sale (51–60/s in, 32–33/s out) and only drained it afterwards.
- **Resources are not the constraint.** Memory stayed at ≈ 2% and CPU at ≤ 22% even with 100 goroutines, because the workers wait on the "payment provider" rather than compute. 180–200 workers fit in the same single 256 CPU / 512 MB task.

### Mock interview answers

- **How many times more orders did async accept?** 158–186× across our three runs (3,008–3,543 vs 19 in the same minute).
- **What causes queue buildup, and how do you prevent it?** Orders arriving faster than workers finish them. Prevent it by sizing workers for peak arrival rate × processing time (60 × 3 s = 180), and by scaling on queue depth or `ApproximateAgeOfOldestMessage`; CPU stays near zero here, so CPU-based scaling would never trigger.
- **When sync, when async?** Sync when the caller needs the result now and the work is fast and predictable. Async when the work is slow, bursty or depends on a slow third party and the caller can be notified later, as with payment verification in a flash sale. The cost of async is a backlog to monitor, at-least-once delivery (payments need an idempotency key such as `order_id`), and a way to tell the customer the outcome.

## Part III: Lambda instead of SQS and workers

Each of us deployed a Go Lambda (512 MB, the same 3 s payment) subscribed directly to the Part II SNS topic, sent 8–12 orders with curl through the existing `/orders/async` endpoint, and read the REPORT lines in CloudWatch Logs. Harshita and Jian used `provided.al2` as the assignment specifies; Sushil used `provided.al2023`, because Amazon Linux 2 reached end of life on 2026-06-30 and `provided.al2` was deprecated on 2026-07-31 (the API still accepts it until 2027-07-29). The same Go binary runs on both, and the results agree.

### Cold starts

| | Harshita (al2) | Sushil (al2023) | Jian (al2) |
|---|---|---|---|
| Orders sent | 12: 5 at once, 5 one by one, 2 after 10 min idle | 8: 4 five s apart, 3 at once, 1 later | 10: 1, 1, 3 at once, 3 four s apart, 2 after 11 min idle |
| Cold starts | 6 | 3 | 4 |
| Init Duration | 64–81 ms | 66.7–71.7 ms | 62.2–73.9 ms |
| Overhead on 3 s | ≈ 2.5% | ≈ 2.3% | 2.1–2.5% |
| Memory used | – | 20 MB of 512 | 19 MB of 512 |

- **How often?** Exactly once per execution environment: the first request; every order that arrives while all existing environments are busy (Harshita's 5 simultaneous orders were 5 cold starts); and the first order after the environments sit idle long enough to be reclaimed (≈ 10 minutes, seen by Harshita and Jian). Orders a few seconds apart always reused a warm environment. Cold starts track **concurrency**, not request count.
- **Overhead:** 62–81 ms on a 3,000 ms payment, ≈ 2–2.5%, and it is billed (e.g. 3,072 vs 3,002 ms).
- **Does it matter?** No. The customer already has a 202 in ≈ 0.1 s; only the background payment finishes 70 ms later.

### Cost

All three of us reached the same numbers. Per order: 0.5 GB × 3 s = 1.5 GB-s × $0.0000166667 ≈ **$0.000025** (requests are free below 1 M/month).

| Orders per month | Lambda | ECS (assignment's 2 tasks × $8.50) |
|---|---|---|
| 10,000 (the assignment's example) | **$0**: 15,000 GB-s, inside the 400 K GB-s free tier | $17 |
| ≈ 267,000 | $0: the free tier's limit (400,000 ÷ 1.5) | $17 |
| ≈ 950,000 | ≈ $17: **break-even** (267 K free + $17 ÷ $0.000025) | $17 |
| ≈ 13 M (5 orders/s around the clock, the scenario's normal load) | ≈ $320 | $17 (one task with 15 workers suffices, ≈ $9) |

The assignment quotes a break-even of ~1.7 M requests; with 1.5 GB-s per order and the free tier, all three of us get ≈ 0.95 M. Lambda bills wall-clock time, so a payment that mostly *waits* is cheap on a sleeping goroutine and comparatively expensive on Lambda; the receiver, ALB and NAT gateway stay in either design.

### Trade-offs

- **Gained:** no worker count or visibility timeout to tune, no processor service to monitor; a burst becomes concurrency (a 60 orders/s sale needs ≈ 180 concurrent executions; Jian's account limit was 400); nothing is billed when idle.
- **Lost:** SQS's guarantees. SNS invokes Lambda asynchronously: a failing invocation is retried twice and then dropped unless a dead-letter queue or on-failure destination is configured (throttled events are retried for up to 6 hours, invisibly). SQS keeps every message for 4 days, redelivers until it is deleted, and shows depth and age; Sushil saw it keep every order safe while his processor was down. Also lost: batching, and control of the processing rate toward the payment provider.

### Recommendation

We agree on every measurement and on the decisive condition: **for payments, keep SQS in front of whatever processes the orders**. Losing an order after two failed attempts is not acceptable for money, and the queue is what makes the async design safe.

Whether the processor behind the queue should be Lambda depends on volume, and this is where our individual reports differed only in the volume each assumed:

- **At low or spiky volume (the assignment's 10,000 orders/month, up to ≈ 1 M/month): switch to SNS → SQS → Lambda** (SQS event source). It is free or cheaper, removes worker tuning, queue-size firefighting and ECS health monitoring (the burnout in the scenario), and still keeps the queue's retention and redelivery. Harshita and Sushil recommend this for the startup today.
- **At sustained high volume (the scenario's normal 5 orders/s ≈ 13 M orders/month): keep the ECS workers.** Lambda would cost ≈ $320/month against $9–17, because the work is mostly waiting. The operational pain has cheap fixes: size the pool for the peak once (180–200 goroutines cost almost nothing, as measured), alarm on `ApproximateAgeOfOldestMessage`, and auto-scale processor tasks on queue depth. Jian's report makes this case.
- **Revisit at ≈ 1 M orders/month**, where the two cost curves cross.

The key insight from the assignment holds in our data: serverless did not make anything faster (the same 3 s, plus a 2% cold start); its value is removing operational work, and whether that is worth it depends on volume and on how much of SQS's guarantees you would otherwise have to rebuild.

## Appendix

### Who did what

All three members did every phase in their own account; this report merges the three runs.

- **Harshita Jogi:** full Part II and III; Lambda observations including idle cold start; cost model.
- **Sushil Khati Chhetri:** full Part II and III; Lambda on `provided.al2023`; processor resilience while the processor was down; per-phase CloudWatch screenshots.
- **Jian Zhang:** full Part II and III; exact backlog measurement (accepted − completed) and processor CPU/memory per run; Lambda concurrency limit and retry behavior; volume-based cost comparison. Code: `hw7/` in his repository.

### Figures (from Jian's run)

<figure>
<img src="../loadtest/results/backlog.png" alt="Figure 1">
<figcaption><strong>Figure 1.</strong> Backlog (orders accepted − orders completed) after the same 60 s flash sale, by worker count.</figcaption>
</figure>

<figure>
<img src="../screenshots/02_queue_depth_w1_spike_then_w5_draining.png" alt="Figure 2">
<figcaption><strong>Figure 2.</strong> CloudWatch <code>ApproximateNumberOfMessagesVisible</code> (1-minute maximum, UTC): the 1-worker spike to ≈ 3.3 K at 06:23, almost flat until the queue was purged at 06:36, then the 5-worker run filling and draining.</figcaption>
</figure>

<figure>
<img src="../screenshots/04_queue_depth_w5_w20_w100.png" alt="Figure 3">
<figcaption><strong>Figure 3.</strong> 5, 20 and 100 workers in one view: about 33 min, 9 min and under 2 min to drain.</figcaption>
</figure>
