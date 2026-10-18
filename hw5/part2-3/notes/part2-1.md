还是先用中文讲透，你确认理解了我再出英文版。

## 一、先给全局：文件结构（30 秒）

讲之前先让面试官知道代码分了哪几层，后面讲流程时就不会乱：

> 这个文件从上到下分成六块：
>
> 1. **Schema 结构体**：`Product`、`productInput`、`ErrorResponse`，对应 api.yaml 里的数据结构
> 2. **存储层**：`ProductStore`，一个 map 加一把读写锁
> 3. **校验函数**：`parseProductID`、`decodeProduct`、`validateProduct`
> 4. **Handler**：`getProduct`、`addProductDetails`，负责处理具体请求
> 5. **中间件**：recovery 和故障注入
> 6. **启动代码**：`newRouter` 注册路由，`main` 读配置、预置数据、启动服务器
>
> 职责分得比较清楚：handler 只负责 HTTP 层面的事情，比如解析参数和决定返回哪个状态码；存储层只负责安全地读写数据，不知道 HTTP 的存在。

最后这句很重要，体现分层意识。

## 二、主线：跟着一个 GET 请求走一遍

用 `GET /products/1` 举例，按时间顺序讲。

**第 1 步：启动时做好准备（main 和 newRouter）**

> 服务启动时，`main` 先读环境变量（端口、预置数量、故障注入开关），创建 `ProductStore`，预置 1 到 100 号商品，然后调用 `newRouter`。
>
> `newRouter` 用 `gin.New()` 创建一个空的 engine，挂上三个中间件：Logger、Recovery、故障注入，然后注册两个路由，把路径和 handler 函数绑定起来。最后 `Run(":8080")` 开始监听端口。

**第 2 步：请求到达，Go 和 Gin 接手**

> 请求到达 8080 端口后，先由 Go 标准库 `net/http` 接收。它会给每个连接分配一个 goroutine，所以多个请求是**并发**处理的，这一点后面讲锁的时候很关键。
>
> `net/http` 把请求交给 Gin 的 engine。Gin 从对象池（`sync.Pool`）里取出一个 `gin.Context` 复用，避免每个请求都分配新对象。然后在路由树里查找：方法是 GET，路径 `/products/1` 匹配到 `/products/:productId`，同时把 `productId = "1"` 记到 context 里。
>
> 匹配成功后，Gin 把**中间件和 handler 串成一条链**，依次执行。

**第 3 步：经过中间件**

> 请求依次经过三个中间件：
>
> - **Logger** 先记下开始时间，然后调用 `c.Next()` 把请求往后传，等后面全部执行完再回来打印日志，包括状态码和耗时。
> - **Recovery** 用 `defer` 设置好 panic 捕获，然后 `c.Next()`。后面任何地方 panic 都会被它接住。
> - **故障注入** 检查开关和 header，正常请求直接 `c.Next()` 放行。

这里可以提一句：中间件是**洋葱模型**，进去时从外到内，出来时从内到外。Logger 在最外层，所以它能量到整个请求的耗时。

**第 4 步：进入 handler**

> 到达 `getProduct`。它先用 `c.Param("productId")` 拿到字符串 `"1"`，交给 `parseProductID` 解析：`ParseInt` 按 int32 解析，再检查是否 ≥ 1。通过后得到整数 1。

**第 5 步：访问数据结构**

> handler 调用 `h.store.Get(1)`。`Get` 里先加**读锁**，从 map 里取值，`defer` 保证函数返回时解锁。
>
> 要注意，map 里存的是 `Product` **值**，不是指针，所以返回的是一份**拷贝**。锁释放后，即使有别的请求在修改这个商品，也不会影响我手上这份数据。

**第 6 步：返回**

> 找到了，handler 调用 `c.JSON(200, p)`。Gin 把 `Product` 结构体按照 json tag 序列化，比如 `ProductID` 变成 `product_id`，设置 `Content-Type: application/json`，写入响应。
>
> 然后控制权按原路返回：故障注入、Recovery 依次结束，Logger 打印这条请求的日志。Gin 把 context 放回对象池，`net/http` 把响应发回客户端。

## 三、POST 请求：重点讲和 GET 不同的地方

不用从头再讲一遍，只讲差异：

> POST `/products/1/details` 的路由、中间件流程和 GET 一样，区别在 handler 里多了几道关卡，任何一关失败都直接返回 400：
>
> 1. `parseProductID` 解析路径参数
> 2. `decodeProduct` 读取并解码请求体。这里有三个保护：`MaxBytesReader` 限制 body 最大 1 MB，防止有人发超大请求把内存撑爆；类型不对或数字超出 int32 时解码直接失败；还会检查 body 里是否只有一个 JSON 对象。
> 3. `validateProduct` 按 schema 逐条检查：必填、最小值、字符串长度，以及 body 的 `product_id` 是否和路径一致。它会**收集所有错误**再一起返回，客户端一次就能看到全部问题。
>
> 全部通过后，调用 `store.UpdateExisting`。这里加的是**写锁**，是独占的。在锁内先检查商品是否存在，存在就覆盖，不存在返回 false，handler 据此返回 404。
>
> 成功时用 `c.Status(204)`，只写状态码，没有响应体。

**加分点：为什么"检查是否存在"和"写入"要在同一把锁里？**

> 如果先在锁外查一次存在，再加锁写入，两步之间可能有别的请求改变了状态，这是典型的 check-then-act 竞态。放在同一把锁里，两步就是原子的。

## 四、错误路径：怎么"回来"

**404**：handler 里查不到数据，直接 `c.JSON(404, ErrorResponse{...})` 然后 `return`，后面的代码不再执行。

**400**：同理，每道校验失败都是写响应加 `return`，这叫 early return 风格，让正常流程保持在最外层、没有深层嵌套。

**500**：这条路径最有意思，值得讲细一点：

> 带着 `X-Simulate-Error: 500` 的请求进入故障注入中间件时，它会 panic。panic 会沿着调用栈往上冒，handler 根本不会执行。直到 Recovery 中间件里的 `defer` 把它接住，调用 `recoveryHandler` 记录日志，并用 `AbortWithStatusJSON` 返回 500 加 Error 格式的响应体。
>
> `Abort` 的作用是阻止链上后续的 handler 继续执行。整个过程服务器不会崩溃，下一个请求照常处理。

**未匹配的路由**：比如 `GET /foo`，路由树里找不到，走 `NoRoute`，返回 Error 格式的 404，保证所有错误响应格式统一。

## 五、可能的追问

**Q1：为什么用 map？还有什么选择？**

按 ID 查找和更新都是 O(1)，正好匹配这两个接口的访问模式。如果以后要按类别筛选或者分页列出商品，map 就不够了，需要额外的索引或者换成数据库。slice 按下标存也行，但 ID 不连续时会浪费空间，而且查找不如 map 灵活。

**Q2：如果不加锁会怎样？**

Go 的 map 不是并发安全的。运行时会检测并发读写，一旦发现就直接 `fatal error: concurrent map read and map write`，整个进程崩溃。这个错误**无法被 recover 捕获**，所以 Recovery 中间件也救不了。可以用 `go run -race` 跑压测来检测数据竞争。

**Q3：为什么用 `RWMutex` 而不是 `Mutex`？**

读多写少。`RWMutex` 允许多个读锁同时持有，GET 之间不会互相阻塞；只有写操作需要独占。电商场景浏览远多于修改，所以收益明显。但如果写很频繁，`RWMutex` 的额外开销反而可能比 `Mutex` 大，这需要压测来验证，正好可以在 Part IV 做。

**Q4：高并发下这个设计的瓶颈在哪？怎么改进？**

所有请求争同一把锁，写请求会阻塞所有读请求。改进方向从简单到复杂：

- **分片锁**：按 ID 取模分成 N 个 map，每个有自己的锁，不同分片的请求互不影响
- **`sync.Map`**：针对读多写少、key 稳定的场景做了优化
- 根本问题是数据在单个进程的内存里，没法水平扩展，重启就丢。真正的方案是放进外部存储，比如 Redis 或数据库，服务本身变成无状态的，就可以起多个副本

**Q5：为什么返回值拷贝而不是指针？**

如果返回指针，锁释放后 handler 在序列化 JSON 时读这个对象，而同时另一个请求可能正在写它，就产生了数据竞争。返回拷贝就彻底避免了这个问题。Product 只有几个字段，拷贝成本可以忽略。

**Q6：`gin.Context` 能在 handler 里开 goroutine 使用吗？**

不能直接用。context 是从对象池里取的，handler 返回后会被回收给下一个请求复用。如果在 goroutine 里异步使用，可能读到别的请求的数据。需要的话要先用 `c.Copy()` 复制一份。我的代码里没有这种情况。

**Q7：为什么校验在加锁之前做？**

校验只涉及请求本身，不碰共享数据，不需要锁。放在锁外可以尽量缩短持锁时间，减少其他请求的等待。这是并发编程的通用原则：**锁内只做必须的事**。

**Q8：为什么用 `gin.New()` 而不是 `gin.Default()`？**

`gin.Default()` 会自动带上 Logger 和默认的 Recovery。我需要自定义 Recovery，让 500 也按规范的 Error 格式返回，而不是返回一个空响应体，所以用 `gin.New()` 手动挂中间件。Part V 还会把 Logger 换成 JSON 结构化日志，这样也更方便。

## 六、讲的时候的建议

1. **打开代码，跟着请求滚动**：从 `main` 开始，到 `newRouter`，再跳到 handler，再跳到 `ProductStore`。屏幕上跟着走，比口头描述清楚得多。

2. **核心线只讲一遍，讲透**：GET 完整走一遍，POST 只讲差异，错误路径重点讲 500 的 panic 恢复。不要每个分支都讲。

3. **主动引出并发**：讲到 goroutine 那一步时点一句"所以多个请求是并发的"，讲到存储层时自然就接上了锁。这正好也是下一个面试题 "what would break if many requests hit it at once"，可以一气呵成。

4. **时间控制**：主线 3 分钟左右，追问留给面试官。

## Part 1: Overview of the File (30 seconds)

> The file has six parts, from top to bottom.
>
> 1. **Schema structs**: `Product`, `productInput`, and `ErrorResponse`. They match the schemas in api.yaml.
> 2. **The storage layer**: `ProductStore`, which is a map plus a read-write lock.
> 3. **Validation functions**: `parseProductID`, `decodeProduct`, and `validateProduct`.
> 4. **Handlers**: `getProduct` and `addProductDetails`. They handle the actual requests.
> 5. **Middleware**: recovery and fault injection.
> 6. **Startup code**: `newRouter` registers the routes, and `main` reads config, seeds data, and starts the server.
>
> The responsibilities are separated. The handlers only deal with HTTP things, like parsing parameters and picking the status code. The store only deals with reading and writing data safely. It doesn't know HTTP exists.

## Part 2: Following a GET Request

Use `GET /products/1` as the example.

**Step 1: Startup**

> When the server starts, `main` reads the environment variables: the port, how many products to seed, and the fault injection switch. It creates the `ProductStore`, seeds products 1 to 100, and calls `newRouter`.
>
> `newRouter` creates an empty engine with `gin.New()`. It adds three middleware: Logger, Recovery, and fault injection. Then it registers the two routes, which binds each path to a handler function. Finally, `Run(":8080")` starts listening.

**Step 2: The request arrives**

> When a request hits port 8080, Go's `net/http` package receives it first. It handles each connection in its own goroutine. So requests are handled **concurrently**. That's going to matter when we get to the lock.
>
> `net/http` passes the request to Gin's engine. Gin grabs a `gin.Context` from a `sync.Pool`, so it reuses objects instead of allocating a new one for every request. Then it looks up the route tree. The method is GET, and the path `/products/1` matches `/products/:productId`. Gin stores `productId = "1"` in the context.
>
> Once there's a match, Gin chains the **middleware and the handler together** and runs them in order.

**Step 3: Middleware**

> The request goes through three middleware.
>
> - **Logger** records the start time, then calls `c.Next()` to pass the request along. When everything after it finishes, control comes back, and it logs the status code and latency.
> - **Recovery** sets up a `defer` to catch panics, then calls `c.Next()`. Any panic further down gets caught here.
> - **Fault injection** checks the switch and the header. For a normal request, it just calls `c.Next()`.
>
> Middleware works like an onion. You go in from the outside, and you come back out in reverse order. Logger is the outermost layer, so it measures the full request time.

**Step 4: The handler**

> Now we reach `getProduct`. It calls `c.Param("productId")` and gets the string `"1"`. It passes that to `parseProductID`, which parses it as an int32 and checks that it's at least 1. Now we have the integer 1.

**Step 5: The data structure**

> The handler calls `h.store.Get(1)`. Inside `Get`, we take a **read lock**, read from the map, and `defer` the unlock so it always gets released.
>
> One detail: the map stores `Product` **values**, not pointers. So `Get` returns a **copy**. After the lock is released, even if another request updates that product, my copy isn't affected.

**Step 6: The response**

> The product exists, so the handler calls `c.JSON(200, p)`. Gin serializes the struct using the JSON tags. For example, `ProductID` becomes `product_id`. It sets `Content-Type: application/json` and writes the response.
>
> Then control unwinds back through the chain. Fault injection and Recovery finish, and Logger prints the log line. Gin puts the context back in the pool, and `net/http` sends the response to the client.

## Part 3: A POST Request — Just the Differences

> The POST to `/products/1/details` goes through the same routing and middleware. The difference is that the handler has a few more checkpoints. If any of them fails, it returns 400 right away.
>
> 1. `parseProductID` parses the path parameter.
> 2. `decodeProduct` reads and decodes the body. It has three protections. `MaxBytesReader` caps the body at 1 MB, so nobody can blow up memory with a huge request. Decoding fails if a type is wrong or a number doesn't fit in int32. And it checks that the body contains exactly one JSON object.
> 3. `validateProduct` checks every rule in the schema: required fields, minimums, string lengths, and whether the body's `product_id` matches the path. It **collects all the errors** and returns them together, so the client sees every problem at once.
>
> If everything passes, it calls `store.UpdateExisting`. This one takes a **write lock**, which is exclusive. Inside the lock, it checks whether the product exists. If it does, it overwrites it. If not, it returns false, and the handler sends a 404.
>
> On success, it calls `c.Status(204)`. That's just the status code, no body.

**Bonus point: why are the existence check and the write under the same lock?**

> If I checked existence outside the lock and then locked to write, another request could change things in between. That's a classic check-then-act race condition. Doing both under one lock makes them atomic.

## Part 4: Error Paths — How We Get Back

**404**

> If the store doesn't have the product, the handler calls `c.JSON(404, ErrorResponse{...})` and returns. Nothing after that runs.

**400**

> Same idea. Each failed check writes a response and returns. It's an early-return style. The happy path stays at the top level, with no deep nesting.

**500**（重点讲）

> This path is the interesting one. When a request with `X-Simulate-Error: 500` hits the fault injection middleware, it panics. The panic travels up the call stack, so the handler never runs. The `defer` in the Recovery middleware catches it. It calls `recoveryHandler`, which logs the panic and uses `AbortWithStatusJSON` to send a 500 with the Error body.
>
> `Abort` stops the rest of the chain from running. The server doesn't crash, and the next request is handled normally.

**Unmatched routes**

> If someone requests something like `GET /foo`, the route tree has no match, so it goes to `NoRoute`. That returns a 404 in the same Error format. So every error response looks the same.

## Part 5: Follow-up Questions

**Q1: Why a map? What else could you use?**

> Lookups and updates by ID are both O(1), which matches exactly how these two endpoints access data.
>
> If we later needed to filter by category or list products with pagination, a map alone wouldn't be enough. We'd need extra indexes, or a database.
>
> A slice indexed by ID could work too, but it wastes space if the IDs aren't contiguous, and it's less flexible than a map.

**Q2: What happens without the lock?**

> Go maps aren't safe for concurrent use. The runtime detects concurrent reads and writes and throws `fatal error: concurrent map read and map write`. The whole process crashes.
>
> And that error **can't be recovered**, so my Recovery middleware can't save it. You can catch these bugs by running with `go run -race` under load.

**Q3: Why `RWMutex` instead of `Mutex`?**

> Because reads are much more common than writes. `RWMutex` lets many readers hold the lock at the same time, so GETs don't block each other. Only writes need exclusive access. In an online store, people browse far more than they edit, so that's a real win.
>
> But if writes were frequent, `RWMutex` has extra overhead and could actually be slower than a plain `Mutex`. That's something I'd want to measure in the load tests.

**Q4: What's the bottleneck under heavy load? How would you improve it?**

> Every request competes for one lock, and a write blocks all reads. There are a few ways to improve this, from simple to more involved.
>
> - **Sharded locks**: split the data into N maps by ID, each with its own lock. Requests on different shards don't block each other.
> - **`sync.Map`**: it's optimized for read-heavy workloads where keys don't change much.
> - The real issue is that the data lives in one process's memory. It can't scale horizontally, and it's lost on restart. The real fix is to move data to an external store, like Redis or a database. Then the service becomes stateless, and we can run multiple copies of it.

**Q5: Why return a copy instead of a pointer?**

> If I returned a pointer, the handler would read the object while serializing JSON, after the lock is released. Another request could be writing to it at the same time. That's a data race. Returning a copy avoids it completely. A Product only has six fields, so the copy is basically free.

**Q6: Can you use `gin.Context` inside a goroutine?**

> Not directly. The context comes from a pool. After the handler returns, it gets reused for another request. If a goroutine used it later, it might see another request's data. If you need it in a goroutine, you call `c.Copy()` first. My code doesn't do that anywhere.

**Q7: Why validate before taking the lock?**

> Validation only looks at the request. It doesn't touch shared data, so it doesn't need the lock. Doing it outside keeps the lock held for as short a time as possible, which means less waiting for other requests. It's a general rule in concurrent code: **only do what you must inside the lock.**

**Q8: Why `gin.New()` instead of `gin.Default()`?**

> `gin.Default()` automatically adds Logger and the default Recovery. I wanted a custom Recovery, so that a 500 comes back in the spec's Error format instead of an empty body. So I used `gin.New()` and added the middleware myself. It also makes Part V easier, because I'll replace the Logger with structured JSON logging.

## Part 6: 练习提示

1. **几个过渡句可以背下来**，讲的时候能让结构更清楚：
   - "Let me start with the big picture."
   - "Now let's follow a single request."
   - "The POST works the same way, except for a few things."
   - "The most interesting path is the 500."

2. **几个词提前练发音**：goroutine（/ˈɡoʊruːˌtiːn/）、mutex（/ˈmjuːtɛks/）、serialize、concurrently、atomic。

3. **讲到 goroutine 时停一下**，说 "That's going to matter when we get to the lock." 这句话会让面试官觉得你在有意识地组织内容，而且自然引出下一道题。

下一道题是 "Explain why you chose your data structure, and what would break if many requests hit it at once"，其实上面 Q1 到 Q4 已经覆盖了大部分内容。要不要接着准备 Part III 的 Terraform？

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
