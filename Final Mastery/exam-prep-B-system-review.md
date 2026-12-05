# Final Mastery 备考 · Part B：Code / System Review（10 分钟）

面试官会让你讲系统、指着代码问。准备三样东西：**① 2 分钟开场讲解**（背熟）；**② 代码地图**（被问到哪里能立刻翻到哪一行）；**③ 16 题的英文回答 + 追问**。所有数字来自 `runs/` 里的 ChaosArena 原始报告和 CloudWatch，**不要临场编数字**。

---

## 0. 数字速查（先背这张）

| 项目 | 数字 |
|---|---|
| 最终分数 | **190/190**（正确性 110 + 负载 80），排行榜 32 人中并列第一档（前 6 名都是 190）|
| 提交次数 | 4 次；**第 1 次就过了全部 10 个正确性场景** |
| 分数变化 | 182 → 183 → 182 → **190** |
| S12 p95 变化 | 3814 → 3582 → 4464 → **1958 ms**（7–8 分 → 15 分）|
| S12 负载 | 约 2,000 个 128 KB 上传，约 3 秒内发完，几乎全在**同一个相册** |
| 限流证据 | photos 表 `WriteThrottleEvents`：262 / 279 / 268（run 1–3）→ **0**（run 4）|
| DynamoDB 服务端延迟 | 最大约 22–30 ms（说明慢的不是 DynamoDB 本身，是客户端重试退避）|
| 服务端分阶段 | 接收 p95 ≈ 45 ms，中位数端到端约 45 ms；限流时 accept/finish 尖峰 600–800 ms |
| 错误的假设 | 以为是 CPU：2 台 → 4 台，S12 反而 4464 ms；`vmstat` 每秒 CPU 峰值约 80%，没满 |
| 但加机器有用的地方 | 元数据：S11 p99 659 → 16 ms，S13 p95 11 → 6 ms |
| 一分钟请求量 | ALB 一分钟 106,766 个请求（大部分是 ChaosArena 轮询状态的 GET）|
| 其他负载分 | S11 p95 9 ms；S13 p95 6 ms；S14 p95 15 ms；S15 p95 3712 ms（200 MB × 10，accept 主要是传输时间）|
| 相册总数 | 约 19.6 万个，GET /albums 27 MB，服务端约 0.8 s（每次运行增加约 6.5 万）|
| 部署 | 4 × m5.large，2 个 AZ，ALB，3 张 DynamoDB 表（按需计费），1 个 S3 桶 |
| Worker | 每台 128 个 goroutine，channel 缓冲 100,000 |
| S3 分片 | 16 MiB 一片，8 片并行 |

---

## 1. 两分钟开场（背下来）

> "My service is a Go binary running on four m5.large instances in two availability zones behind an Application Load Balancer. Metadata is in DynamoDB — three tables: albums, a per-album counter, and photos — and photo files are in S3, with a public-read prefix so the photo URL is just the S3 URL.
>
> The interesting path is upload. The POST handler streams the multipart file straight to a local spool file, so even a 200 MB upload never sits in memory. Then it assigns `seq` with a DynamoDB atomic counter — `UpdateItem ADD 1` — writes the photo record as `processing`, puts a job on an in-process Go channel, and returns 202. That's usually about 10 milliseconds of server time.
>
> A pool of 128 worker goroutines per instance takes jobs off the channel, uploads the file to S3, and marks the photo completed with a **conditional write**: only if the record still exists in that album and is still processing. That's how I handle the race with DELETE — if the delete wins, the condition fails and the worker deletes the file it just uploaded, so nothing is orphaned.
>
> I scored 190 out of 190. Correctness passed on the first submission because I tested the whole contract locally first. The hard part was S12, concurrent uploads: the fix was changing the photos table's partition key from album_id to photo_id, because thousands of photos in one album were all hitting a single DynamoDB partition and getting throttled."

**讲的时候指着：** 架构图（README 顶部）→ `server.go:191 uploadPhoto` → `dynamo.go:145 NextSeq` → `server.go:417 process` → `dynamo.go:195 FinishPhoto`。

---

## 2. 代码地图（被问到时翻到这里）

| 被问到 | 打开 | 要说的一句话 |
|---|---|---|
| 路由 / 有哪些接口 | `src/server.go:49 Routes` | Go 1.22 自带的 `ServeMux`，按方法+路径匹配，不用框架 |
| 上传处理 | `src/server.go:191 uploadPhoto` | 流式写盘 → 分配 seq → 写记录 → 入队 → 202 |
| 流式写盘 | `src/server.go:234 io.Copy(f, part)` | `MultipartReader` 一块一块读，不用 `ParseMultipartForm`（那个会缓存到内存/临时文件）|
| seq 在哪分配 | `src/server.go:260` 调 `dynamo.go:145 NextSeq` | `ADD next_seq :one`，`ReturnValues=UPDATED_NEW` |
| 为什么验证完才分配 seq | `src/server.go:260` 上面的注释 | 400 的请求不消耗编号，不留空洞 |
| 入队 | `src/server.go:385 enqueue` | `select` 非阻塞发送；队列满就开新 goroutine，绝不阻塞请求 |
| Worker | `src/server.go:395 StartWorkers`、`:417 process` | `for j := range s.jobs` 阻塞等待 = 推送，不轮询 |
| 删除竞态 | `src/server.go:451 if !ok` + `dynamo.go:210` | 条件写失败 = 已被删除 → 删掉刚上传的 S3 对象 |
| 删除 | `src/server.go:331 deletePhoto`、`dynamo.go:221` | 条件删除 `album_id = :a`；不存在/相册不对 → 404，永不 5xx |
| 崩溃恢复 | `src/server.go:461 Recover` | 启动时扫 spool 目录，记录还是 processing 就重新入队 |
| 重试 | `src/server.go:86 retry` | 3 次，25/50/100 ms 指数退避 |
| 强一致读 | `dynamo.go:88, 111, 181` | `ConsistentRead: true`，PUT 后马上 GET 必须读到 |
| 201 vs 200 | `dynamo.go:65 PutAlbum`、`:76` | `PutItem` + `ReturnValues=ALL_OLD`，一次往返就知道是新建还是覆盖 |
| 列出所有相册 | `dynamo.go:98 ListAlbums` | 16 段并行 Scan，每段跟着 `LastEvaluatedKey` 翻页 |
| 存储接口 | `src/store.go`（`Store`）、`src/blob.go`（`Blob`）| 接口 + 两个实现：AWS 版和本地版，所以能本地测 |
| 连接池 | `src/main.go:81` 里 `MaxIdleConnsPerHost = 1024` | SDK 默认每个主机只留 10 个空闲连接，高并发下会反复 TLS 握手 |
| 优雅关闭 | `src/main.go` 末尾 | SIGTERM → 停止接请求 → 最多等 30 s 让队列跑完 |
| 部署 | `terraform/main.tf`、`terraform/app.sh.tftpl`、`scripts/deploy.sh` | 交叉编译 → 传 S3 → systemd；滚动重启 |
| 测试 | `src/server_test.go`、`arenasim/main.go` | 单元测试 + 自己写的 ChaosArena 模拟器 |

---

## 3. 16 题：英文回答 + 追问

### Q1. How many submissions before you passed all critical scenarios? Most common failure?

> "Just one. All ten correctness scenarios passed on the first submission, because I'd already run the whole contract locally — unit tests plus a simulator I wrote that mimics S1 through S15. After that the only thing I was losing points on was performance: S12, concurrent uploads, cost me 7 or 8 points in the first three runs. I also hit two Learner Lab deployment denials — a custom EBS volume and the c5.xlarge instance type."

**追问：**
- *"What did the simulator not catch?"* → The load shape. My simulator spread uploads over many albums, ChaosArena put ~2,000 into **one** album, which is what created the hot partition. Lesson: test with the skewed distribution, not a uniform one.

### Q2. Where are your photo files stored, and why?

> "In S3, under `photos/<album>/<photo>`, and that prefix is public-read, so the URL I return is the plain S3 URL. S3 is shared by all four instances — local disk wouldn't be, since the next request can land on any instance — it's durable, and S3 serves the file instead of my servers. S3 is also strongly consistent for deletes, so after my DELETE returns, the URL stops returning 200 immediately. DynamoDB can't hold 200 MB — items are limited to 400 KB — and presigned URLs would expire with Learner Lab's temporary credentials."

**追问：**
- *"Isn't a public bucket a security issue?"* → Only the `photos/` prefix is public, read-only; the build artifact isn't. In production I'd put CloudFront in front with signed URLs or origin access control. Here the contract requires a URL anyone can fetch.
- *"After delete, what does the URL return?"* → 403 (S3 returns 403, not 404, for a missing key when the caller can't list the bucket). The contract only says "must no longer return 200".
- *"Why not serve files through your service?"* → I built that too (`/files` route, `DIRECT_URLS=false`) but direct S3 takes the load off my instances.

### Q3. Describe your deployment setup.

> "Four m5.large EC2 instances across two availability zones behind one ALB. Each runs the Go binary under systemd, which restarts it if it crashes. The instances use the lab IAM role to reach DynamoDB and S3 over HTTPS. Security groups: the ALB is open on port 80; the instances only accept port 8080 from the ALB's security group, plus SSH from my IP. Everything except the S3 bucket is Terraform — the bucket is made with the CLI because Learner Lab's policy breaks Terraform's bucket resource. I cross-compile the binary, upload it to S3, and instances download it at boot; redeploys are a rolling restart."

**追问：**
- *"Why EC2 and not ECS/Fargate or Lambda?"* → Lambda: 200 MB uploads exceed API Gateway's 10 MB payload limit, and the background worker needs a long-lived process. ECS would work fine; EC2 + one static binary was the simplest thing with the fewest moving parts and no image registry.
- *"Why four instances?"* → Started with two. Four didn't fix S12 (that was the database), but it did cut metadata tail latency (S11 p99 659 → 16 ms). Learner Lab only allows up to `large`.
- *"Why two AZs?"* → The ALB requires subnets in at least two AZs, and it means an AZ outage doesn't take the service down.

### Q4. Did you use a reverse proxy or load balancer? What role does it play?

> "Yes, an Application Load Balancer — an L7 reverse proxy. It gives ChaosArena one stable URL, spreads requests across four stateless instances, and health-checks `/health` every five seconds, so a dead instance stops getting traffic within about 15 seconds. That also gives me zero-downtime deploys: I restart one instance at a time and the ALB routes around it. I raised its idle timeout to 300 seconds so 200 MB uploads don't get cut off."

**追问：**
- *"L4 vs L7?"* → ALB reads HTTP: path routing, HTTP health checks, per-request balancing. An NLB would just forward TCP connections — lower overhead, but balancing per connection, not per request.
- *"Does your service need sticky sessions?"* → No — all state is in DynamoDB/S3, so any instance can serve any request. The one exception is the upload job itself, which runs on the instance that received it — that's fine because nothing else needs to reach it.
- *"Your health check just returns ok — shouldn't it check DynamoDB?"* → Deliberately shallow (liveness). If `/health` pinged DynamoDB, a brief DynamoDB hiccup would make the ALB mark **every** instance unhealthy at once, turning a blip into a full outage. A deep check belongs in a separate readiness/diagnostic endpoint.

### Q5. How does your background worker get notified? Queue, polling, or something else?

> "An in-process queue: a buffered Go channel, with 128 worker goroutines per instance blocked on it. When the handler sends a job, an idle worker wakes immediately — effectively push, no polling interval. I chose that over SQS because the uploaded file is already on that instance's local disk, so the job has to run on the same machine anyway; SQS would add a network round trip on a path that's scored by latency. The trade-off is durability, which I cover with the spool file and the `processing` record."

**追问：**
- *"What if the channel is full?"* → `enqueue` does a non-blocking send; if the buffer (100,000) is full, it starts a goroutine for that job instead of blocking the request (`server.go:385`).
- *"When would you use SQS?"* → If workers ran on separate machines, or if I stored the raw upload in S3 first — then any worker could process it, and SQS's visibility timeout gives retries for free. That's exactly my "another week" change.
- *"Why 128 workers?"* → S3 uploads are I/O-bound (~40–60 ms each), so many workers is cheap. With 2 instances × 32 workers, queue wait p95 was ~450 ms under the S12 burst; with 4 × 128 it was 0. (Both changed at once, so I can't split the credit — but either way the queue stopped being the bottleneck.)

### Q6. Why must `seq` be assigned in the POST handler? How did you ensure correctness under concurrency?

> "Two reasons. The 202 response has to include `seq`, so it must exist before the handler returns. And `seq` is supposed to reflect upload order; if the worker assigned it, it would follow processing order — a small photo finishing before an earlier large one would get the lower number.
>
> For concurrency I use a DynamoDB atomic counter: one item per album, `UpdateItem ADD next_seq 1`, returning the new value. DynamoDB does the read-modify-write atomically on that one item, so two uploads — even on different instances — can never get the same number, and there are no lost updates the way there would be with read-then-write. I assign it only after validating the body, so a rejected upload doesn't leave a gap."

**追问：**
- *"What's wrong with an in-memory counter or a mutex?"* → It's per instance. With four instances behind a load balancer, each would hand out its own 1, 2, 3. The counter has to live in shared storage — that's why the spec says "distributed atomic counter".
- *"How would you do it in MySQL/Postgres?"* → `UPDATE albums SET next_seq = next_seq + 1 WHERE id = ? RETURNING next_seq` (or `SELECT ... FOR UPDATE` inside a transaction). The row lock serializes concurrent updates.
- *"Isn't a single counter item a hot key?"* → Yes, in principle — one item tops out around 1,000 writes/s. ChaosArena's peak was roughly 670/s on one album (≈2,000 uploads in ≈3 s); in run 4 the counters table had only 27 throttle events versus ~270 on the old photos table, absorbed by retries. If it mattered I could hand out blocks of numbers per instance — but then numbers wouldn't be strictly in arrival order across instances.
- *"What if NextSeq succeeds but PutPhoto fails?"* → That number is burned and there's a gap. The client got a 503, not a 202, so it never saw that seq. It needs a DynamoDB failure in the middle of a request to happen; a transaction (`TransactWriteItems`) would close it at extra latency.
- *"Can seq go backwards after a delete?"* → No. Deleting doesn't touch the counter; the next photo gets the next number (tested: delete seq 1, next upload gets 2).

### Q7. What happens if the worker crashes halfway through processing a photo?

> "The record stays `processing` and the spool file stays on disk — the spool file exists exactly while a photo is accepted but not yet stored. systemd restarts the process within a second, and on startup `Recover` scans the spool directory and re-queues every file whose record is still `processing`. Redoing is safe because both steps are idempotent: the S3 PUT just overwrites the same key, and the completion update is conditional. Transient S3 errors are retried three times, then the photo is marked `failed`. The honest gap is losing the whole instance: the spool disk goes with it and those photos stay `processing` forever."

**追问：**
- *"How would you fix that gap?"* → Stream the upload into S3 first (`raw/` prefix), send an SQS message, and let any worker process it; SQS redelivers after the visibility timeout if a worker dies. Plus a sweeper that marks rows stuck in `processing` beyond N minutes as `failed`.
- *"At-least-once — could a photo be processed twice?"* → Yes, after a crash it can. That's fine because processing is idempotent (same S3 key, conditional status update).
- *"What about graceful shutdown?"* → On SIGTERM the server stops accepting requests and waits up to 30 s for queued jobs to finish (`main.go`); anything left stays in the spool and is recovered.

### Q8. What does your database schema look like?

> "Three DynamoDB tables. `albums`, keyed by `album_id`, holds the four contract fields. `counters`, keyed by `album_id`, holds `next_seq`. I split that out so that re-PUTting an album — which replaces the whole item — can never reset the counter, and so that uploading to an album that doesn't exist yet doesn't create a half-empty album in the list. `photos` is keyed by `photo_id` and holds `album_id`, `seq`, `status` and `url`. It used to be keyed by album plus photo; I changed it because of the hot partition."

**追问：**
- *"Why DynamoDB and not RDS?"* → Every access is by key, and I needed exactly two primitives — an atomic counter and conditional writes — which DynamoDB has natively. On-demand mode means no capacity planning and no connection-pool limit under bursts. RDS would have worked too (`UPDATE ... RETURNING`, row locks), but a small RDS instance's connection limit and single writer could become the bottleneck at 1,000+ requests/s, and I'd have to manage a connection pool.
- *"With photo_id as the key, how would you list an album's photos?"* → Add a GSI on `album_id` (sort key `seq`). The contract has no such endpoint, so I didn't pay for it.
- *"How do you stop someone reading a photo through the wrong album?"* → `GetPhoto` checks `album_id` matches; delete and complete are **conditional** on `album_id = :a`.

### Q9. Did you add any indexes?

> "No secondary indexes. Every request reads by primary key — `GetItem` by album_id or by photo_id — and listing albums is a full Scan by design, because the contract wants every album; it pages through all results in 16 parallel segments. The decision that actually mattered was the primary key itself: moving the photos partition key from album_id to photo_id. In DynamoDB the partition key decides which physical partition stores an item, so it's both your index and your load distribution."

**追问：**
- *"What's an index costing you?"* → Faster reads, but every write also updates the index (extra write capacity), and a GSI is eventually consistent — bad for the read-after-write checks here.
- *"Isn't a full Scan bad?"* → It reads the whole table — ~196k albums, 27 MB, 0.8 s now — and grows linearly. It's acceptable because the contract demands everything, but it's my second "another week" item.

### Q10. Which load test was hardest, and what bottleneck did you discover?

> "S12, concurrent photo uploads. ChaosArena sent about 2,000 uploads in roughly three seconds, almost all into one album. My photos table's partition key was album_id, so every one of those writes went to the same partition, and a DynamoDB partition tops out around 1,000 write units a second. Each upload does two writes — create the record and mark it complete — so we blew past it. CloudWatch showed around 270 write-throttle events per run, and the SDK's retry backoff turned those into 600–800 millisecond stalls. My first guess was CPU, so I doubled the instances — and S12 got no better, 4.4 seconds, with CPU peaking around 80%. That told me it wasn't compute."

**追问：**
- *"Why does a throttle add hundreds of ms when DynamoDB answers in 5 ms?"* → The SDK retries throttled calls with exponential backoff and jitter. A couple of retries is easily hundreds of ms — which is why DynamoDB's own latency metric stayed under 30 ms while my calls were slow.
- *"Why did one slow request hurt everyone's p95?"* → From the timeline, ChaosArena's p95 was roughly the length of the whole upload burst — it appears to finish sending before polling, so stalls during sending delay every photo's "completed" observation.

### Q11. What was the single most impactful change?

> "Re-keying the photos table by photo_id. A random UUID spreads writes and status polls across all partitions. Write throttles went from about 270 per run to zero, S12's p95 went from 4.5 seconds to under 2, from 7 points to 15, and my total from 182 to 190. It was a one-line key change in Terraform plus making the code check album_id as a regular attribute."

**追问：**
- *"Couldn't you have kept album_id and added a suffix?"* → That's write sharding (`album_id#N`) — it works but then reading one photo needs to know N. With photo_id as key, every read is still one GetItem.

### Q12. How did you handle concurrent writes?

> "The instances are stateless and take no application locks — every race is settled by one atomic or conditional DynamoDB write. Album PUT is an idempotent PutItem on the album key, last writer wins, and `ALL_OLD` tells me 201 versus 200 in the same round trip. Seq is the atomic ADD. Completion versus delete is a conditional write: complete only if it's still processing in this album — if delete won, the worker cleans up the S3 object. Deletes are conditional on album_id, so concurrent double deletes give one success and one 404, never a 5xx. Throttling is absorbed by SDK retries plus my own three-try retry."

**追问：**
- *"Two PUTs to the same album with different titles at the same time?"* → Last writer wins; both get success; the record is whichever landed second. That's what idempotent create-or-replace means here. If I needed to prevent it: a version attribute and a conditional write (optimistic locking).
- *"S8, concurrent deletes of the same photo?"* → The conditional `DeleteItem` succeeds for exactly one; the others fail the condition → 404. S3 `DeleteObject` is idempotent.
- *"Optimistic vs pessimistic?"* → Conditional writes are optimistic concurrency control: no lock held, the write fails if the condition changed.

### Q13. Describe a bug and how you diagnosed it with logs.

> "The S12 latency. ChaosArena only reports p95 for load tests, no event log, so I added my own timing logs: for each upload, how long reading the body, getting seq and writing the record took, and later in the worker, queue wait, S3 time and completion time. I joined the accept and completion lines by photo_id and bucketed them every 250 ms. That showed the median was only about 45 ms, but there were periodic 600–800 ms spikes, always on DynamoDB calls. DynamoDB's own latency metric maxed around 30 ms, so the time was in client-side retries — and `WriteThrottleEvents` on the photos table confirmed throttling. The slow-request log showed all slow POSTs were for the same album: a hot partition."

**追问：**
- *"What did you learn about debugging?"* → Measure before changing things: my CPU hypothesis cost one run. Break latency into phases, and compare client-side and server-side numbers — the difference is where the time hides.
- *"What does ChaosArena's event log look like for correctness?"* → Timestamped REQUEST/RESPONSE/VIOLATION lines per scenario; mine had no violations, so for correctness I relied on my own tests.

### Q14. How did you test locally?

> "Storage sits behind two interfaces — a Store for metadata and a Blob for files — with AWS implementations and local ones, in-memory and a directory. So the whole service runs on my laptop with no AWS. Unit tests with the race detector cover CRUD, idempotent PUT, the full upload-complete-fetch-delete cycle, bad requests, 50 concurrent uploads per album getting exactly 1 to 50, delete while still processing using a deliberately slow blob store, and delete through the wrong album. Then I wrote `arenasim`, a Go client that runs S1–S10-style checks and S11–S15-style load with percentiles, first against localhost and then against the ALB, before submitting."

**追问：**
- *"What does the race detector do?"* → Instruments memory accesses and reports two goroutines touching the same memory without synchronization — it found none.
- *"Testing the Dynamo implementation?"* → The interface tests ran on the in-memory store; the DynamoDB code I tested by running arenasim against the deployed service after every change.

### Q15. With another week, what one thing would you change?

> "Make the photo pipeline survive losing an instance. Right now a job lives on one instance's disk, so if that instance is terminated, its in-flight photos stay `processing` forever. I'd stream uploads into S3 under a raw prefix, send an SQS message, and let any worker process it — SQS redelivers if a worker dies — plus a sweeper that fails rows stuck in processing. Score-wise, the risk I'd watch is GET /albums: ChaosArena keeps adding albums, so the full scan grows by about 65,000 rows every run."

### Q16. How did you add value over and above what Claude could do?

> "Honestly, Claude wrote most of the code and drove most of the debugging. What I bring is accountability and judgment: I have to understand every trade-off well enough to defend it or change it — and I can tell you where it breaks. The lesson I took is from the run history: the obvious fix, more CPU, made things worse; measuring each phase found the real cause. Knowing which numbers to trust is the part a tool doesn't do for you."

**这题的关键：** 说实话，然后马上用行动证明——面试官接下来问任何一个设计点，你都能讲清楚取舍。这比夸大自己的贡献安全得多。

**可能追问：**
- *"Give an example of a decision you'd make differently."* → 提前想好一个**你自己真正的**看法，例如：生产环境我会先上传到 S3 再用 SQS 通知（耐久性优先于几十毫秒延迟）；或者 health check 我会另加一个检查依赖的 readiness 接口。
- *"How did you verify Claude's work?"* → 只说你真正做过的。至少：读懂 Part B 的代码地图，自己跑一次 `go test -race ./...` 和 `arenasim`，这样被问时是真实经历。

---

## 4. 主动承认的弱点（被问"what would break?"时说）

1. **任务绑在单台机器上**：spool 在本地盘，机器没了，正在处理的照片永远停在 processing（Q7、Q15）。
2. **GET /albums 全表扫描**：线性增长，19.6 万个相册已经 27 MB；没有分页（合同要求返回全部）。
3. **上传到不存在的相册也接受**：合同没要求 404，我选择接受（计数器表独立，所以不会在列表里多出假相册）。真实系统应该先查相册存在。
4. **公开桶**：只是为了满足"URL 任何人可取"；生产应该用 CloudFront + 签名 URL。
5. **单个相册计数器是热键**：约 1,000 次/秒上限；目前峰值约 670/s 没问题。
6. **NextSeq 成功但 PutPhoto 失败会留空洞**（概率极低，客户端拿到的是 503）。
7. **墓碑（tombstone）只在本机内存**：只是优化，正确性靠条件写，不靠它。

## 5. 课程概念对照（面试官问 "how does this relate to the course?"）

| 课程概念 | 在本项目哪里 |
|---|---|
| Async / 202 / 队列解耦（HW7）| 上传返回 202，Go channel + worker 池 |
| Idempotency | PUT album；S3 覆盖同一个 key；条件状态更新；恢复时重做安全 |
| Atomic / distributed counter | `ADD next_seq` |
| Optimistic concurrency / CAS | 条件写（FinishPhoto、DeletePhoto）|
| Strong vs eventual consistency（HW10）| 所有读都 `ConsistentRead`，因为测试 PUT 后马上 GET；S3 删除强一致 |
| Partitioning / hot keys | photos 表重新选分区键 |
| Load balancing + health checks（HW5/6）| ALB、/health、滚动重启 |
| Stateless horizontal scaling | 4 台无状态实例；状态在 DynamoDB/S3 |
| Bottleneck analysis / Little's law | 32 → 128 workers 消除排队；CPU 假设被数据否定 |
| Tail latency (p95) | 计分方式；为什么一次慢请求拉高所有人 |
| Retries + backoff | `retry()`；SDK 重试把限流变成延迟 |
| Backpressure | 队列满时不阻塞请求（这里选择了接受而不是拒绝）|
| Failure recovery | spool + Recover；systemd 自动重启；优雅关闭 |
| Observability | 结构化 JSON 日志、分阶段计时、CloudWatch 指标 |
| Infrastructure as code | Terraform |
