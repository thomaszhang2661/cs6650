# Final Mastery 备考 · Part A：快答概念卡（5 分钟，每题 20–30 秒）

用法：遮住右边两列，看左边能不能在 **一句话** 内说出英文答案。英文答案就是可以直接说出口的版本；"你的例子"一列是你自己做过的作业，被追问时用它把答案落地（面试官最喜欢"我在 HWx 里测到……"）。

> 答题公式：**定义（一句）+ 为什么重要/权衡（半句）+ 你的例子（可选）**。不要展开，20 秒到就停。

---

## 1. 性能与扩展性基础

| 题目 | 英文答案（照着说） | 你的例子 |
|---|---|---|
| Latency vs throughput | Latency is how long one request takes; throughput is how many requests per second the system completes. Improving one can hurt the other (batching raises throughput but adds latency). | HW7：异步把接单吞吐提高 177 倍，但支付处理速度没变 |
| Why p95/p99, not average? | Tail latency: the average hides the slow requests users actually feel; with fan-out, one slow call makes the whole request slow. | 本项目按 p95 计分 |
| Little's Law | L = λ × W: items in the system = arrival rate × time each spends there. Use it to size worker pools or queues. | HW7：60 单/秒 × 3 s = 180 个 worker |
| Amdahl's Law | Speedup is limited by the serial fraction: if 10% is serial, max speedup is 10× no matter how many cores. | HW4 MapReduce 的 reduce/合并阶段 |
| Vertical vs horizontal scaling | Vertical = bigger machine (simple, has a ceiling, single point of failure); horizontal = more machines (needs stateless services and a load balancer). | 本项目：4 台 EC2 在 ALB 后面 |
| Stateless service | The server keeps no per-client state between requests, so any instance can serve any request — that is what makes horizontal scaling and load balancing work. | 本项目状态都在 DynamoDB/S3 |
| Bottleneck | The one resource that saturates first and caps throughput; find it by measuring (CPU, connections, DB, network), not guessing. | HW6 CPU-bound；HW7 等第三方 |
| Open-loop vs closed-loop load test | Closed-loop: N users each wait for a reply before sending again, so the load generator slows when the server slows. Open-loop: requests arrive at a fixed rate regardless — reveals queueing collapse. | HW7 Locust 是 closed-loop |
| Coordinated omission | A closed-loop tester stops sending while the server stalls, so the stall is under-sampled and the reported tail latency looks better than reality. | |
| Throughput knee | Past a certain load, latency rises sharply while throughput flattens — queues are forming at the bottleneck. | |

## 2. 负载均衡、扩缩容

| 题目 | 英文答案 | 你的例子 |
|---|---|---|
| L4 vs L7 load balancer | L4 (NLB) routes by IP/port, doesn't read HTTP, very fast; L7 (ALB) reads HTTP so it can route by path/host, terminate TLS, do HTTP health checks. | 期中 file-transfer：ALB 在 HTTP 侧，NLB 在 UDP 侧 |
| Reverse proxy | A server in front of your app servers that clients talk to; it forwards requests, hides the backends, and can load-balance, terminate TLS, cache, and limit. | 本项目 ALB |
| Health check | The LB periodically calls an endpoint (e.g. /health) and stops sending traffic to targets that fail it. | 本项目 ALB 每 5 s 查 /health |
| Load-balancing algorithms | Round robin, least outstanding requests, weighted, IP hash / consistent hashing (for stickiness). | ALB 默认 round robin |
| Sticky sessions | LB keeps sending a client to the same server; needed only if the server holds session state — a smell that the service isn't stateless. | |
| Auto scaling metric | Scale on the metric that reflects the bottleneck: CPU for CPU-bound work, queue depth / age of oldest message for queue workers, request count per target for I/O-bound. | HW6 CPU 扩容有效；HW7 CPU 只有 17% 不该用 |
| Cooldown / warm-up | Time after a scaling action before another, so the new instances can start and metrics stabilize — prevents flapping. | HW6 |
| Connection draining (deregistration delay) | When a target is removed, the LB stops new requests but lets in-flight ones finish for N seconds. | 本项目 30 s |

## 3. 异步、队列、消息

| 题目 | 英文答案 | 你的例子 |
|---|---|---|
| Sync vs async | Sync: caller waits for the work to finish. Async: caller gets "accepted" (202) immediately, work happens later; better for slow/bursty work, but you must track status. | 本项目上传返回 202；HW7 |
| HTTP 202 | "Accepted": the request is valid and queued, but processing isn't finished; usually paired with a status URL to poll. | 本项目 |
| Message queue purpose | Decouples producer and consumer, buffers bursts, lets each side scale independently. | HW7 SQS |
| SNS vs SQS | SNS = pub/sub push, fan-out to many subscribers; SQS = a queue that consumers pull from, each message processed by one consumer. | HW7 SNS→SQS |
| Visibility timeout | After a consumer receives an SQS message it is hidden for this long; if not deleted in time it reappears — this is how SQS retries crashed work. | HW7 |
| At-least-once delivery | Every message is delivered, but possibly more than once, so consumers must be idempotent. | SQS 标准队列 |
| Exactly-once | Hard in practice; usually approximated by at-least-once delivery + idempotent processing (dedup by ID). | |
| Dead-letter queue | Where messages go after failing N times, so a poison message doesn't block or loop forever. | |
| Backpressure | Slowing or rejecting producers when consumers can't keep up (bounded queues, 429/503), instead of letting queues grow without bound. | 期中：UDP 队列满时丢包 |
| Polling vs push | Polling: consumer asks repeatedly (simple, wastes calls/latency). Push / long-polling: notified when there's work. | 本项目 Go channel（阻塞 = 推送）|
| Producer–consumer in Go | A buffered channel is a thread-safe queue; worker goroutines `range` over it. | 本项目 worker pool |

## 4. 可靠性与容错

| 题目 | 英文答案 | 你的例子 |
|---|---|---|
| Idempotency | Doing an operation twice has the same effect as once — makes retries safe. PUT and DELETE should be idempotent; POST usually isn't. | 本项目 PUT /albums |
| Idempotency key | A client-supplied unique ID; the server stores it and returns the first result on a retry instead of redoing the work. | |
| Retry with exponential backoff + jitter | Wait longer after each failure (e.g. 25, 50, 100 ms) with randomness so clients don't retry in lockstep and cause a thundering herd. | 本项目 `retry()` |
| Circuit breaker | After repeated failures to a dependency, stop calling it for a while (open), then test with a few calls (half-open) — fails fast and protects the dependency. | |
| Bulkhead | Isolate resources (separate pools per dependency) so one failing part can't exhaust everything. | 期中：并发许可=4 |
| Timeout | Every remote call needs one; without it a slow dependency ties up all your threads/connections. | 本项目 DELETE 4 s 上限 |
| Graceful degradation | Keep serving a reduced version (cached / partial results) when a dependency fails. | |
| Single point of failure | A component whose failure takes down the whole system; remove with redundancy. | 一台 EC2 = SPOF，所以用多台、跨 2 个 AZ |
| Failover | Switching to a standby/replica when the primary fails. | HW10 leader 挂了 |
| Rate limiting – token bucket | Tokens refill at rate r up to capacity b; each request takes a token, so short bursts up to b are allowed but the average is capped at r. | |
| Graceful shutdown | On SIGTERM stop accepting new work, finish in-flight work, then exit. | 本项目 main.go |

## 5. 一致性、复制、CAP

| 题目 | 英文答案 | 你的例子 |
|---|---|---|
| CAP theorem | During a network partition you must choose consistency (refuse some requests) or availability (answer, possibly stale). Without a partition you can have both. | |
| PACELC | If Partition: A or C; Else: Latency or Consistency — even without failures, stronger consistency costs latency. | HW10：W=5 写入 ~1210 ms |
| Strong consistency (linearizability) | Every read sees the latest completed write, as if there were one copy. | 本项目 ConsistentRead=true |
| Eventual consistency | If writes stop, all replicas converge eventually; reads in between may be stale. | DynamoDB 默认读 |
| Read-your-writes | A client always sees its own previous writes. | ChaosArena S2：PUT 后马上 GET |
| Monotonic reads | A client never sees data go backwards in time. | |
| Quorum: R + W > N | Read and write sets overlap in at least one replica, so a read always sees the latest acknowledged write. | HW10：24 万次读零陈旧 |
| Leader–follower replication | All writes go to the leader, which replicates to followers; simple ordering, but the leader is a bottleneck and failover is needed. | HW10 |
| Leaderless replication | Clients write to / read from several replicas directly with quorums (Dynamo style); no failover, but needs read repair / conflict handling. | HW10 |
| Sync vs async replication | Sync: write acknowledged after replicas confirm (durable, slower). Async: acknowledged by leader only (fast, can lose recent writes on failover). | |
| Replication lag | Delay before a follower reflects the leader's write; causes stale reads. | HW10 69% 窗口内旧值 |
| Split brain | Two nodes both believe they are leader after a partition; prevented with quorum/consensus and fencing tokens. | |
| Consensus (Raft/Paxos) | Protocol for nodes to agree on a value/log despite failures, needs a majority (2f+1 nodes tolerate f failures). | |
| Lamport clock vs vector clock | Lamport gives a total order consistent with causality; vector clocks can also detect concurrent (conflicting) updates. | |
| Two-phase commit | Coordinator asks all participants to prepare, then commit; atomic across nodes but blocks if the coordinator dies. | |
| Saga | A long transaction split into local steps, each with a compensating action to undo on failure. | |

## 6. 数据库与存储

| 题目 | 英文答案 | 你的例子 |
|---|---|---|
| ACID | Atomicity, Consistency, Isolation, Durability — transaction guarantees of relational DBs. | HW8 MySQL |
| BASE | Basically Available, Soft state, Eventually consistent — the NoSQL trade-off. | |
| SQL vs NoSQL choice | SQL for relations, joins, multi-row transactions; NoSQL (DynamoDB) for known key-based access patterns at scale with predictable latency. | HW8 对比 |
| Isolation levels | Read uncommitted → read committed → repeatable read → serializable; stronger prevents more anomalies (dirty, non-repeatable, phantom reads) but costs concurrency. | |
| Lost update | Two read-modify-write transactions overwrite each other; fix with atomic update, row lock (SELECT … FOR UPDATE), or optimistic version check. | 本项目 seq 用原子 ADD |
| Optimistic vs pessimistic locking | Optimistic: no lock, check a version at write and retry on conflict (good with low contention). Pessimistic: lock first (good with high contention). | |
| Index | A sorted structure (B-tree) on a column so lookups don't scan the whole table; speeds reads, slows writes, costs storage. | |
| DynamoDB partition key / sort key | Partition key picks the partition (hash); sort key orders items within it, enabling range queries on one partition. | 本项目 photos: album_id + photo_id |
| GSI vs LSI | GSI: different partition key, eventually consistent, any time. LSI: same partition key, different sort key, defined at creation, can be strongly consistent. | |
| Hot partition | Too much traffic on one key overwhelms one partition; spread with better keys or write sharding. | 一个相册的计数器是热键 |
| Conditional write | A write that succeeds only if a condition holds (e.g. attribute_exists, version = n) — DynamoDB's compare-and-set. | 本项目 FinishPhoto |
| Atomic counter | `UpdateItem ADD n` — the server does read-modify-write atomically on one item. | 本项目 seq |
| Scan vs Query | Query reads one partition by key (cheap); Scan reads the whole table (expensive, paginates at 1 MB). | GET /albums 必须翻页 |
| Connection pool | Reuse DB connections instead of opening one per request (TCP+TLS+auth is expensive); size it to the DB's limit. | HW8 |
| N+1 query problem | One query to list items plus one per item; fix with joins or batch gets. | |
| Sharding / partitioning | Split data across nodes by key (range or hash) to scale writes and storage. | |
| Consistent hashing | Map keys and nodes onto a ring so adding/removing a node only moves ~1/N of the keys. | |
| Object vs block vs file storage | Object (S3): whole objects by key over HTTP, cheap, huge. Block (EBS): a disk for one instance. File (EFS): shared filesystem. | 本项目照片在 S3 |
| S3 consistency | Strong read-after-write for PUT and DELETE (since 2020). | 删除后 URL 立即 404 |
| S3 multipart upload | Upload a big object in parts in parallel, retry parts independently; needed above 5 GB, recommended above ~100 MB. | 本项目 16 MiB 分片 |
| Presigned URL | A time-limited URL signed with credentials that lets anyone GET/PUT one S3 object without AWS creds. | |

## 7. 缓存

| 题目 | 英文答案 | 你的例子 |
|---|---|---|
| Cache-aside | App checks cache, on miss reads DB and fills the cache. | |
| Write-through vs write-back | Write-through: write cache and DB together (consistent, slower writes). Write-back: write cache, flush later (fast, can lose data). | |
| Cache invalidation / TTL | Remove or expire stale entries; TTL bounds staleness. | |
| Thundering herd / cache stampede | Many requests miss at once and all hit the DB; fix with request coalescing, locks, jittered TTLs. | |
| CDN | Caches static content at edge locations near users to cut latency and origin load. | |
| Why not cache in this project? | With 2 instances, a local cache isn't coherent: an update on one instance leaves the other stale, and the contract checks read-after-write. | 本项目 |

## 8. 计算平台

| 题目 | 英文答案 | 你的例子 |
|---|---|---|
| VM vs container | VM virtualizes hardware with its own OS kernel; a container shares the host kernel, isolating processes — lighter and faster to start. | |
| ECS / Fargate | ECS runs containers; Fargate is the serverless mode where AWS manages the hosts. | HW5/HW6 |
| Lambda cold start | First invocation of a new execution environment pays to start the runtime and load code; later warm calls reuse it. | HW7：62–74 ms |
| When Lambda vs servers | Lambda for spiky, low-average traffic (pay per request); always-on servers are cheaper at steady high load. | HW7 盈亏平衡 ≈ 95 万单/月 |
| MapReduce | Map transforms input into key/value pairs in parallel, shuffle groups by key, reduce aggregates each group. | HW4 |
| Infrastructure as code | Define infra in files (Terraform) so it's reproducible, reviewable, and versioned. | 每次作业都用 Terraform |

## 9. 网络与 API

| 题目 | 英文答案 | 你的例子 |
|---|---|---|
| TCP vs UDP | TCP: connection, ordered, reliable, congestion control. UDP: datagrams, no guarantees, lower overhead — reliability must be added by the app. | 期中 FTP_6650 |
| REST | Resources identified by URLs, manipulated with HTTP verbs, stateless requests. | 本项目 |
| gRPC vs REST | gRPC: HTTP/2 + protobuf, binary, typed contracts, streaming; REST: JSON, human readable, universal. | HW3 RPC |
| Status codes 400 / 404 / 409 / 429 / 503 | Bad input / not found / conflict / too many requests (rate limit) / service unavailable (overloaded or dependency down, retry later). | |
| Keep-alive / connection reuse | Reusing TCP (and TLS) connections avoids handshake cost per request. | 本项目调大 AWS SDK 连接池 |
| multipart/form-data | Encoding for file uploads: the body is split into parts by a boundary, each with its own headers. | 本项目上传 |

## 10. 可观测性

| 题目 | 英文答案 | 你的例子 |
|---|---|---|
| Three pillars | Metrics (numbers over time), logs (events), traces (one request across services). | HW5 observability |
| RED / USE | RED for services: Rate, Errors, Duration. USE for resources: Utilization, Saturation, Errors. | |
| SLI / SLO / SLA | Indicator (measured, e.g. p95 latency) / objective (target, p95 < 200 ms) / agreement (contract with penalties). | |
| Structured logging | Logs as key-value JSON so they can be searched and aggregated. | 本项目 slog JSON |

---

## 速记：本项目一句话版（面试开场用）

> "It's a Go service on four EC2 instances behind an ALB. Album and photo metadata live in DynamoDB, photo files in S3. An upload is streamed to a local spool file, gets its seq from a DynamoDB atomic counter, is recorded as processing, and returns 202; a worker pool picks it up from an in-process queue, uploads it to S3, and flips it to completed with a conditional write so a concurrent delete always wins."
