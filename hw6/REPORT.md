# HW6 Report: Finding the Bottleneck, Then Scaling Out

Product search service (Go + Gin) on ECS Fargate, 0.25 vCPU / 512 MB per task, in us-west-2. Each search checks exactly 100 of 100,000 in-memory products, so every request costs the same amount of work. Locust (FastHttpUser, no think time) ran from a laptop in San Jose, about 30 ms round trip from us-west-2. Metrics came from three sources:

- **Grafana / Prometheus:** scraped each task directly, with the HW5 RED metrics plus per-task CPU.
- **CloudWatch:** ECS, ALB, and Container Insights metrics.
- **Locust:** what the client saw.

Times below are Pacific; CloudWatch screenshots show UTC (+7 h).

## Part II: one task under increasing load

| Users | Throughput | Client p50 / p95 / p99 | Task CPU | Memory | Server p95 | Search loop p95 |
| ----- | ---------- | ---------------------- | -------- | ------ | ---------- | --------------- |
| 5     | 139 req/s  | 33 / 44 / 89 ms        | 24%      | 11%    | 0.25 ms    | 0.24 ms         |
| 20    | 456 req/s  | 41 / 54 / 110 ms       | 60%      | 11.5%  | 0.29 ms    | 0.25 ms         |
| 40 (step) | 800 req/s | p95 67 ms           | 92%      | 11.5%  | 0.2 ms     | 0.2 ms          |
| 60    | 915 req/s  | 52 / 110 / 210 ms      | **97%**  | 11.6%  | 0.25 ms    | 0.24 ms         |

*Screenshots: `2.grafana.png` and `2.cloudwatch.png` (same 22:00–22:20 window, side by side; the "Scaling target" line on the CloudWatch CPU widget was added for Part III and was not active here); Locust reports `loadtest/results/p2_*.html`.*

**What happened as load increased.** Throughput grew in step with users until about 40 users. There CPU passed 90%, throughput growth flattened (40 → 60 users added only 14%), and client p95 doubled: 44 → 110 ms from 5 to 60 users, and p99 went 89 → 210 ms. There were no errors. Go queues the overflow instead of rejecting it, so overload shows up as latency, not as failures.

Note on the assignment's numbers: 20 users reached only ~60% CPU, not ~100%. The bounded iteration is correct (the products-checked metric reads exactly 100 per search, which is also unit-tested). Each request simply costs ~0.27 ms of CPU, so the task saturates near 60 users. A first baseline with a 0–100 ms think time reached only 58 req/s and 10% CPU: there, the load generator was the limit, not the server.

**Evidence that this needs more compute, not better code:**
- **CPU is the only resource that runs out.** It went 24% → 97% while memory stayed flat at ~11%. The 100k products are allocated once at startup.
- **The work per request never changes.** The search loop's p95 stayed at 0.24 ms at every load level, and CPU per request was constant (CPU ÷ throughput). Nothing got slower; requests just waited longer for their turn on the CPU.
- **All the added latency is queuing.** Client p95 rose by ~65 ms while in-server time stayed at ~0.25 ms. Requests wait before Go even sees them: in the accept queue, and while the task's CPU quota is throttled.
- **So optimizing code buys little.** The cost is fixed by design and is mostly HTTP, JSON, and logging, with the search itself ~0.03 ms. Adding CPU raises capacity in proportion. **Would doubling CPU to 512 units fix it?** Yes for this load: capacity would roughly double, to ~1,800 req/s. But that is vertical scaling: one size step at a time, a redeploy to apply it, and still a single point of failure (see Part III).

**CloudWatch for the scaling decision.** Sustained CPUUtilization above ~70% together with flat memory points to a CPU-bound service, so add CPU or add tasks. The key is that CPU near 100% cannot be read alone; it has to come with flat memory and flat per-request work.

**What each dashboard showed that the other didn't (same test, side by side):**
- **Grafana (request level):** the user-facing cost. Rate and p95, 0% errors, and the flat search-loop time that proves the code did not slow down.
- **CloudWatch (infrastructure level):** why it happened (CPU at the limit, memory not) and the capacity view the autoscaler acts on.
- **Where they disagree:** at 20 users CloudWatch said 60% CPU, i.e. "plenty of headroom", yet client p95 was already 10 ms above baseline. In-server duration never moved at all, so a dashboard built only on in-process latency would have missed the slowdown entirely. The latency signal that matters has to be measured outside the process: the client, or the load balancer's TargetResponseTime (see Part III).

**Stress tests beyond the two required runs:** a step load (+10 users per minute up to 60) to find the exact knee; a fixed 60-user run at the measured saturation point; and a think-time comparison (0–100 ms vs none), which showed when the load generator, not the server, sets the ceiling.

## Part III: ALB + auto scaling (2–4 tasks, target 70% CPU)

**Roles of the components:**
- **ALB:** the single public entry point. It spreads requests over healthy targets; the request split was 214 vs 212 req/s per task.
- **Target group:** the list of task IPs (target type `ip` for Fargate). It runs `/health` checks every 30 s, needs 2 successes to put a target in rotation, and drains targets that are leaving (30 s).
- **Auto scaling (target tracking):** changes the ECS service's desired count to hold average CPU near 70%. ECS then starts the tasks, registers them in the target group, and replaces any that stop or fail.

**Core test, same load as Part II:**

| Load (users) | Tasks | Throughput | Client p50 / p95 / p99 | CPU per task | ALB target p95 | Failures |
| ------------ | ----- | ---------- | ---------------------- | ------------ | -------------- | -------- |
| 20           | 2 (no scale-out) | 431 req/s | 42 / 60 / 150 ms | ~31% | — | 0 |
| 60, before scale-out | 2 | ~1,200 req/s | — | 69–73% | 16–26 ms | 0 |
| 60, after scale-out  | 3 | ~1,210 req/s | — | 52–56% | 3–4.6 ms | 0 |
| 60, whole 15 min (vs Part II: 52 / 110 / 210) | 2→3 | 1,202 req/s | 44 / 76 / 170 ms | — | — | 0 of 1.08 M |

*Screenshots: `3.event.png`, `3.event2.png` (scale-out events), `3.EC2-product-search-tg.png` (3 healthy targets), `3.Grafana.png` and `3.Grafana-1.png` (per-task CPU and load), `3.cloudwatch.png` (same window, side by side), `Locust-p360.pdf`.*

**How it solved the Part II bottleneck.** The 60-user load that pinned one task at 97% CPU now ran at ~72% on two tasks, then ~55% on three. p95 fell from 110 to 76 ms, p99 from 210 to 170 ms, and nothing failed. Throughput stayed ~1,200 req/s before and after the scale-out. Locust's 60 users are a closed loop limited by the ~30 ms round trip, so the extra task bought headroom and lower queuing (ALB p95 fell ~6×), not more throughput.

**When instances were added (scale-out timeline):**

| Time  | Event |
| ----- | ----- |
| 22:44 | Load starts |
| 22:45 | CPU above 70% |
| 22:50:42 | Alarm fires: desired count set to 3 |
| 22:51:00 | New task pending |
| 22:51:19 | New target healthy |
| 22:51:38 | Running count = 3 |

That is about 6.5 minutes from load to decision, but only ~1 minute from decision to serving. The decision lag is systematic, not bad luck. The scale-out alarm needs 3 consecutive one-minute datapoints above 70%, and the alarm history shows it fires ~2.5 minutes after the third datapoint's minute ends: CloudWatch metric publication plus alarm evaluation. CPU first crossed 70% in the 22:45 minute; the alarm fired at 22:50:38. The ramp experiment below shows the same ~5.5-minute delay. A second scale-out never came: 3 tasks at ~55% is under target. Scale-in happened at 23:16, 17.5 minutes after the load stopped (15 minutes below 63%, plus metric delay).

**CPU or a request metric as the scaling trigger?** In our data, the ALB's TargetResponseTime p95 was already 16–26 ms, versus ~3 ms when unloaded, during the whole period CPU sat at 70–73%, i.e. *before* the CPU alarm fired. A latency or requests-per-target trigger would therefore have scaled out minutes earlier. In-process signals would never have triggered at all: in-server duration (0.25 ms) and requests-in-flight (≈0) don't see queuing that happens before Go accepts the request.

For this workload I would use **ALBRequestCountPerTarget**. Every request costs the same, so requests per target maps linearly to CPU and is a load-proportional target; it is measured at the load balancer, so it sees demand directly; and AWS supports it natively for target tracking. Set the target to ~70% of one task's measured capacity: ~0.7 × 900 req/s × 60 ≈ 38,000 requests per target per minute. Latency reacts early too, but it is not proportional to capacity and also rises for reasons more tasks won't fix, e.g. a slow dependency, which risks pointless scale-outs. CPU works well here only because the service is purely CPU-bound with a fixed cost per request. It just reacts late.

**Horizontal vs vertical scaling:**

|                    | Vertical (256 → 512 CPU units) | Horizontal (ALB + more tasks) |
| ------------------ | ------------------------------ | ----------------------------- |
| Effort             | Change one number               | ALB, target group, health checks, stateless service |
| Ceiling            | Largest task size (16 vCPU)    | Max task count, and dependencies |
| Single failure     | Full outage                    | Tolerated (see the resilience test) |
| Elasticity         | Redeploy per step              | Automatic, both ways |
| Precondition       | None                           | Stateless instances: every task holds the same read-only catalog, so any task can serve any request |

**Resilience and failure experiments (60 users each):**

| Experiment | What happened | Result |
| --- | --- | --- |
| Stop 1 of 2 tasks | Remaining task hit 99–100% CPU for ~30 s. ALB p95 rose to 54 ms for that minute. ECS's service scheduler (not auto scaling; desired stayed 2) had a replacement healthy 61 s later. The stopped task was drained before shutdown. | **0 failures** of 578 k |
| Stop both tasks | Requests kept succeeding while the old tasks drained (30 s). Then the ALB had no target and returned 503 for 20 s, until the first replacement passed its health checks. | 26,939 failures (4.6%), all 503, in one 20 s window. The Grafana error panel stayed at **0%** throughout: the ALB generated the 503s, so they never reached the app. Only CloudWatch's `HTTPCode_ELB_5XX_Count` (~15 k in that minute) and Locust saw the outage |
| All targets fail health checks (`/health` → 503 on all 3 tasks) | All 3 targets unhealthy at 23:42:23, yet traffic kept flowing: **ALB fails open** when every target is unhealthy. ECS then *started* 3 replacements before stopping the unhealthy tasks. | **0 failures** of 603 k |
| Gradual ramp, 1 → 60 users over 10 min, then hold 3 min | CPU climbed in step with users (24% at 269 req/s → 83% at 1,200 req/s). ALB p95 stayed 1.5–4 ms up to 62% CPU, then jumped to 11 ms at 68%, 29 ms at 74%, and ~50 ms at 79–83%: the latency knee came *before* the 70% target. CPU was above 70% from 23:57, but the alarm fired only at 00:02:38, ~1 minute **after the test had ended**. Desired went 2 → 3 with no load left. | 0 failures of 598 k, but **no scale-out while the load lasted**: the whole 4-minute overload ran on 2 tasks |
| Sudden spike 2 → 60 users, CPU target 50% | Not the clean test intended. The new 50% alarm's first datapoints were the ramp test's ~80% CPU tail, so it fired at once and target tracking set desired 2 → **4 in one step** (proportional: 2 × 80/50 ≈ 3.3, rounded up). The spike then arrived with 4 tasks already running: CPU held at 50–52%, i.e. exactly the target, and ALB p95 stayed at 3–6 ms (vs 16–26 ms while the 70%-target core test waited ~6.5 min for its scale-out). | 0 failures of 1.09 M. Client p50 / p95 / p99 44 / 57 / 120 ms, the best of all runs. Shows that capacity provisioned *before* a spike absorbs it; a 50% target holds 4 tasks at this load vs 3 at 70% |

*Screenshots: `4.cloudwatch.png` and `4.grafana.png` (23:02–23:45: stop 1, stop 2, all unhealthy), `4.cloudwatch2.png` (ramp and spike), `4.event.png` (scale-in at 23:16).*

**Predictions for other load patterns and settings:**
- **Target 90%:** 60 users never trigger a scale-out (CPU tops out ~73% on 2 tasks). This is cheapest, but it runs with ALB p95 at 16–26 ms.
- **Target 50%:** scales out earlier and further. 60 users settle at 4 tasks at ~50% CPU and ALB p95 3–6 ms: better latency, but ~33% more task-hours than the 70% target.
- **Longer scale-out cooldown:** slows multi-step scale-outs. **Shorter scale-in cooldown:** risks flapping. With our load sitting at the threshold, 2 tasks run at ~72% and 3 tasks at ~55%, which is below the 63% scale-in line. So a sustained 60-user load could oscillate between 2 and 3 tasks every ~15–20 minutes.
- **Min instances:** sizing this to the expected peak is the only defense against a spike faster than the ~6.5-minute alarm-plus-start delay. The ramp test, whose overload lasted only 4 minutes, got its scale-out after the load was gone; the spike test, with capacity already in place, never noticed its spike.

**Takeaway.** For fixed-cost, CPU-bound work, adding instances fixes what code changes can't. The infrastructure metrics say *when* you are out of capacity; only request-level metrics measured outside the process say *what users feel* while you wait for the scale-out.
