大部分讲过了，散在上一题的 Q1 到 Q5 里。但这道题会被单独问到，最好把它们**组织成一个完整的回答**，另外还有三个上次没讲的点值得补上。

## 回答结构

按"为什么选 → 没加锁会怎样 → 加了锁还会怎样 → 怎么改进"四层来讲，从具体到抽象。注意题目问的是 "what would break"，要把**会崩溃**和**会变慢、会出错**区分开，这是这道题的关键。

## 英文讲稿（约 2 分钟）

**1. Why a map**

> I chose a map from product ID to Product, protected by a `sync.RWMutex`.
>
> The reason is the access pattern. Both endpoints look up a single product by ID. A map gives O(1) lookups and updates, so it's the simplest structure that fits.
>
> I chose `RWMutex` because an online store is read-heavy. People browse far more than they edit. A read lock lets many GETs run at the same time, and only writes need exclusive access.

**2. What breaks without the lock（会崩溃）**

> Go's `net/http` handles each request in its own goroutine, so requests really do run in parallel.
>
> Go maps aren't safe for concurrent use. If one goroutine writes while another reads, the runtime throws a fatal error and the whole process crashes. It can't be recovered, so my Recovery middleware wouldn't help. Every in-flight request would fail at once.

**3. What still breaks with the lock（不崩溃，但会出问题）**

> With the lock, it won't crash. But under heavy load, a few things get worse.
>
> First, **lock contention**. Every request goes through one lock. A write blocks all readers until it's done. As traffic grows, requests spend more time waiting, and tail latency goes up. That's something I'd expect to see in the p95 numbers during load testing.
>
> Second, **it only works inside one process**. If ECS runs two tasks of this service, each task has its own map. A POST that hits task A updates only task A. A GET that hits task B returns the old data. So the moment we scale out, the data becomes inconsistent.
>
> Third, **data is lost on restart**. Every redeploy or crash wipes the map, and we're back to the seeded data.

**4. How I'd improve it**

> For contention inside one process, I could shard the map into N pieces, each with its own lock, or use `sync.Map` for this kind of read-heavy workload.
>
> But the real fix for the second and third problems is to move the data out of the process, into Redis or a database. Then the service is stateless, and I can run as many copies as I need behind a load balancer.

## 上次没讲的三个新点

**1. 多副本数据不一致**

这是最重要的新点，而且和 Part III 直接相关：如果 Terraform 里把 ECS 的 `desired_count` 设成大于 1，你的服务就会出现上面说的问题。面试时可以说 "That's why I kept the task count at one for this assignment." 部署前去 `terraform/` 里确认一下这个值，如果是 1 就正好可以这么说。

**2. 写锁不会被读锁饿死**

可能的追问："If reads never stop, can a writer wait forever?"

> No. Go's `RWMutex` is designed to prevent that. Once a writer is waiting, new readers block until the writer gets its turn. So writes can't be starved by a constant stream of reads.

**3. 内存不会无限增长**

可能的追问："Can someone fill up your memory?"

> Not with my design. POST only updates products that already exist, so the map never grows past the seeded size. And `MaxBytesReader` caps each request body at 1 MB. If POST created new products instead, an attacker could keep sending new IDs until the server ran out of memory. So the 404 behavior actually protects memory too.

这一点很巧妙：把之前对规范 404 的解读和安全性联系起来了。

## 怎么演示

如果面试官问 "how would you prove that?"，可以说：

> I can remove the lock and run the server with `go run -race`, then hit it with Locust. The race detector reports the data race, and with enough load, the process crashes with the concurrent map error.

想更有说服力的话，可以真的试一次，截个图放进 README，这会是很好的"special sauce"。

要接着准备 "Show how you triggered each response code"，还是进入 Part III 的 Terraform？
