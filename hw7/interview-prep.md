# HW7 模拟面试准备

每题三部分：**英文回答**（30 秒内能说完，可以照着练）、**数据出处**、**可能的追问**。数字全部来自 `REPORT.pdf`。

---

## 数字速查（先背这张）

| 项目 | 数字 |
|---|---|
| 同步吞吐 | 0.33 单/秒，5 用户和 20 用户一样 |
| 同步 20 用户 | 60 秒完成 19 单，中位等待 30.1 s，最慢 56.2 s（离 ALB 60 s 超时差 3.8 s） |
| 异步 20 用户 | 60 秒接 3,371 单，56.6 单/秒，中位 45 ms |
| 倍数 | 3,371 ÷ 19 ≈ **177 倍** |
| 积压峰值 | 1 worker 3,350；5 → 3,194；20 → 2,886；100 → 1,420 |
| 排空时间 | 1 worker ≈ 2.8 h（推算）；5 → 33 min；20 → 8.4 min；100 → 1.9 min |
| 处理速率 | = worker ÷ 3，误差 < 1% |
| 最少 worker | 60 × 3 = **180**（按实测 56/s 是 168） |
| 资源 | 100 worker：CPU 17%（43/256 单位），内存 9 MiB |
| 冷启动 | 10 单里 4 次，62–74 ms，占 3 s 的 2.1–2.5%，计费 |
| Lambda 免费额度 | 400K GB-s ÷ 1.5 ≈ **267K 单/月** |
| 盈亏平衡 | ≈ **95 万单/月**（≈ $17） |
| 题设正常负载 | 5 单/秒 ≈ 1,300 万单/月 → Lambda ≈ **$320**，ECS ≈ $9–17 |
| 并发 | 抢购需要 60 × 3 = 180 个并发执行；账号上限 400 |

---

## Part II

### Q1. How many times more orders did your asynchronous approach accept compared to your synchronous approach?

> About **177 times**. In the same one-minute flash sale with 20 users, sync completed 19 orders and async accepted 3,371. Sync is capped at 0.33 orders per second because every request waits for the single payment slot; async only publishes to SNS and returns 202 in about 45 ms. The payment itself didn't get faster: async changed *when* the customer gets an answer, not how fast payments are processed.

**数据：** Phase 1/3 表。**关键句：** 吞吐变了，处理能力没变。

**可能追问：**
- *"Then is async 177× better?"* → No. Acceptance is 177× higher, but processing is still 0.33/s with one worker; the backlog just moves into the queue. That's Phase 4.
- *"Why 56/s and not 60/s?"* → Locust is closed-loop: 20 users ÷ (≈ 50 ms response + 300 ms average think time) ≈ 57/s. The load generator set the ceiling, not the system.
- *"Why no 504s in sync?"* → The test was only 60 s; the slowest request waited 56.2 s. The last person in line waits about users × 3 s, so a few more users or a longer test crosses the ALB's 60 s idle timeout.

### Q2. What causes queue buildup, and how do you prevent it?

> Buildup happens whenever orders arrive faster than workers finish them. We accepted about 56 orders per second, and one worker finishes 0.33 per second, so the queue grew by about 56 per second. By Little's law, the workers you need are arrival rate times processing time: 60 × 3 seconds = 180. I measured the rate as exactly workers ÷ 3 at 1, 5, 20 and 100 workers. To prevent it: size the worker pool for the peak, and scale on queue depth or the age of the oldest message, not on CPU. CPU stayed under 17% even at 100 workers, because the workers are waiting, not computing.

**数据：** Phase 5 表、积压图（Figure 1）。

**可能追问：**
- *"Why not scale on CPU?"* → CPU stays near zero; the work is waiting on a slow third party. CPU-based auto scaling would never trigger. (HW6 is the opposite case: CPU-bound, CPU scaling works.)
- *"Is a growing queue always bad?"* → No, a queue *is* a buffer. It's fine if it drains before customers care and before the 4-day retention. One worker after a one-hour sale would need ~7.5 days, past retention, so orders would be lost.
- *"Why didn't you use ApproximateNumberOfMessagesVisible for your numbers?"* → It's approximate and sampled across partitions; two readings 5 s apart were 286 and 2,858. I computed backlog exactly as accepted (Locust log) minus completed (processor log), and used CloudWatch for the trend screenshots.
- *"What alarm would you set?"* → `ApproximateAgeOfOldestMessage`: it measures what the customer feels (how late their confirmation is), regardless of how many messages there are.

### Q3. When would you choose sync vs async in production?

> Sync when the caller needs the result to continue and the work is fast and predictable, like checking a price or logging in. Async when the work is slow, bursty, or depends on a slow third party, and the caller can be told "accepted" and notified later, like payment verification during a flash sale. Async isn't free: you now have a backlog to monitor, at-least-once delivery to handle, and you need a way to tell the customer the final result.

**可能追问：**
- *"What does at-least-once mean for payments?"* → SQS standard queues can deliver a message twice (for example if a worker crashes after charging but before `DeleteMessage`). The payment call needs an idempotency key, the `order_id`, so a retry doesn't charge twice. My processor deletes only after the payment finishes, so a crash causes a retry, not a lost order; idempotency is what makes that retry safe. *(老实说：我的代码没有做去重，这是生产环境要补的。)*
- *"How does the customer get the result?"* → Status endpoint (`GET /orders/{id}`) they poll, or a push (email/websocket) when the processor completes.
- *"Why SNS in front of SQS instead of writing to SQS directly?"* → Fan-out: other consumers (email, analytics, Part III's Lambda) can subscribe to the same topic without changing the receiver.

### 工程细节类追问（可能被问到怎么实现的）

- **怎么模拟支付瓶颈？** A goroutine that sleeps doesn't block a thread, so `time.Sleep` alone lets everyone sleep in parallel. I used a buffered channel of capacity 1 as a semaphore: take the slot, sleep 3 s, release it.
- **为什么 processor 只拉空闲 worker 数量的消息？** If I fetched 10 messages but had only one idle worker, the other 9 would sit in memory while their 30 s visibility timeout expired, and SQS would hand them to someone else: duplicate processing. So the poller requests at most as many messages as idle workers (max 10, long polling 20 s).
- **处理失败怎么办？** The message isn't deleted, so it reappears after 30 s and is retried. In production I'd add a dead-letter queue with `maxReceiveCount` so a poison message doesn't retry forever. *(我们没配 DLQ，承认即可。)*
- **为什么 ECS 放私有子网？** The tasks shouldn't be reachable from the internet; only the ALB is public. They reach ECR, SNS, SQS and CloudWatch through a NAT gateway (VPC endpoints would avoid the NAT cost).

---

## Part III

### Q4. How often did cold starts occur?

> Four times in ten orders. A cold start happens on the first invocation of each execution environment: the very first request; any request that arrives while all existing environments are busy, since my three simultaneous orders created two new environments; and the first request after the environments sat idle long enough to be reclaimed, which happened after 11 minutes. Orders a few seconds apart always reused a warm environment.

**数据：** 冷启动表，REPORT 行里有 `Init Duration` 的就是冷启动。

**可能追问：**
- *"So under a flash sale, how many cold starts?"* → Roughly one per concurrent environment: about 180 at 60 orders/s, all in the first seconds, then warm. Cold starts track concurrency, not request count.
- *"How do you avoid them?"* → Provisioned concurrency (pay to keep N warm), or accept them, since here they're invisible to the customer.

### Q5. What's the overhead, and does it matter for 3-second payment processing?

> Init Duration was 62 to 74 ms on a 3,000 ms payment, about 2 to 2.5%, and it's billed. It doesn't matter here: the customer already got a 202 in about 100 ms, and only the background payment finishes 70 ms later. It would matter for a synchronous, user-facing call with a tight latency budget.

### Q6. Is the cost advantage compelling?

> At the assignment's example, 10,000 orders a month, yes: Lambda is free, versus about $17 for two always-on tasks. It stays free up to about 267,000 orders a month, which is the 400,000 GB-second free tier divided by 1.5 GB-seconds per order, and breaks even with $17 at roughly 950,000. But the scenario's own normal load is 5 orders per second, about 13 million a month, where Lambda costs around $320 against $9 to $17 for containers. Lambda bills wall-clock time, so a job that mostly *waits* is expensive on Lambda and nearly free as a sleeping goroutine.

**可能追问：**
- *"The assignment says break-even is 1.7 million. Why 0.95 million?"* → 1.5 GB-s × $0.0000166667 = $0.000025 per order. $17 ÷ $0.000025 = 680K paid orders, plus 267K free ≈ 950K. Requests stay free below 1M, so they don't change it.
- *"Does SQS → Lambda change the cost?"* → No, it's the same GB-seconds per order; SQS adds only cents per million messages.
- *"What stays the same in both designs?"* → The receiver, ALB and NAT gateway. Lambda only replaces SQS and the processor.

### Q7. Can you accept losing SQS guarantees?

> Not for payments. SNS invokes Lambda asynchronously: if the function fails, Lambda retries twice and then drops the event unless there's a dead-letter queue or on-failure destination. Throttled events do wait and retry for up to six hours, but they're invisible. SQS keeps every message for four days, redelivers until it's deleted, and shows depth and age. If we go serverless, I'd use SNS → SQS → Lambda with an event source mapping, which keeps those guarantees and still lets AWS handle scaling, at the same cost per order.

**可能追问：**
- *"Is it really 'processed immediately or lost'?"* → Not exactly; that's the assignment's simplification. Failures get 2 retries; throttling is retried up to 6 h in Lambda's internal queue. The real problem is that neither is visible or replayable like SQS.
- *"What else do you lose?"* → Control of the rate. A fixed worker pool naturally limits how hard you hit the payment provider; Lambda can burst to hundreds of concurrent calls. Reserved concurrency would cap it.

### Q8. Should your startup switch to Lambda? Why or why not?

> Not for the payment path as described. First, volume: at the scenario's 5 orders per second, Lambda costs about 20 to 35 times as much. Second, guarantees: payments shouldn't disappear after two failed attempts. Third, the burnout has cheaper fixes: size the processor for the peak once (180 to 200 goroutines cost almost nothing, as I measured), alarm on the age of the oldest message instead of raw depth, and auto-scale processor tasks on queue depth. Lambda is the right call for low or spiky volume under about a million orders a month, or side work like confirmation emails. And if we do adopt it for payments, put SQS in front.

**可能追问：**
- *"Your teammates recommended switching. Who's right?"* → We agree on the numbers; we differ on the assumed volume. At 10K orders/month (their assumption) Lambda wins; at 13M/month (the scenario's normal load) containers win. Both of us would keep SQS in front for payments.
- *"What's the key insight?"* → Serverless isn't about performance; it's about removing operational work. Whether it's worth it depends on volume and on how much of the guarantees you need to rebuild.

---

## 一分钟总结（如果被要求"简单介绍一下你做了什么"）

> I built an order service on ECS with a synchronous and an asynchronous endpoint. Sync is capped at one payment every 3 seconds, so a flash sale makes customers wait up to a minute. Async publishes to SNS and SQS and answers in 45 ms, accepting 177 times more orders, but the work moves into a queue: one worker would take nearly three hours to clear one minute of orders. Scaling worker goroutines gave exactly workers ÷ 3 orders per second, so 180 workers keep up with 60 orders per second, using almost no CPU. Then I replaced the workers with a Lambda: cold starts were 2% overhead and invisible to customers, and it's free at low volume, but at the scenario's normal load it costs about 20 times more and gives up SQS's guarantees, so I'd keep the queue.
