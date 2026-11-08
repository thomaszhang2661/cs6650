# file-transfer-playservice 学习笔记

> 这份笔记记录读 `file-transfer-playservice` 源码和做扩展性实验的过程。
> 分成六部分：系统全景 → Go 语法 → 代码精读 → 丢包机制 → 实验结果 → 修复方向。
> 想快速回忆系统长什么样，看第一部分；想查某个 Go 写法，看第二部分；
> 想复现实验结论，直接跳第五部分。

---

# 第一部分：系统全景

## 1.1 三个可执行程序

这个仓库编译出来是**三个独立的程序**，分别跑在不同的地方：

| 程序                 | 角色                    | 跑在哪           |
| -------------------- | ----------------------- | ---------------- |
| **网关**（gateway）  | 对外的 HTTP 服务        | AWS，ALB 后面    |
| **后端**（server）   | 存文件、按 UDP 协议发送 | AWS，NLB 后面    |
| **客户端**（client） | 命令行下载工具          | 本机，调试用     |

前两个是服务，部署在云上；第三个是工具，本地跑。

## 1.2 代码目录

```
transfer-frontend/    网关（HTTP 这一侧）
transfer-server/      后端（UDP 这一侧）
transfer-client/      客户端逻辑（网关内部也用它）
transfer-data/        分片格式，三方共用
terraform/            AWS 部署配置
```

有个地方容易绕：**`transfer-client` 不只是命令行工具用，网关内部也在用它**，因为网关本身就是"后端的客户端"。

## 1.3 两个"客户端"，别搞混

```
Locust  →  网关  →  udp-client  →  后端
```

| | 谁 | 说什么协议 | 代码在哪 |
|---|---|---|---|
| 外层客户端 | **Locust / curl / 浏览器** | HTTP | 自己写 |
| 内层客户端 | **udp-client** | FTP_6650 over UDP | `transfer-client/udp/` |

`udp-client` **不是模拟，是真实运行的代码**，它跑在网关内部。同一个 `Fetch` 函数有两个入口：

| 调用者 | 场景 |
|---|---|
| `RunClient` | 命令行直接跑，绕过网关 |
| 网关的 `handleGetFile` | 有人访问 HTTP 接口 |

`Fetch` 被刻意设计成"不退出程序、不碰磁盘"，所以才能被 web 服务器安全调用。而 `RunClient` 出错就 `log.Fatal`（直接退出），还会写文件——这两件事在网关里都是灾难，所以作者把它们分开了。

**对实验的意义**：命令行客户端可以直连后端，零成本、无网关干扰，实验一、二全靠它。

## 1.4 分层：别把 HTTP 和 UDP 对比

一个容易犯的错是说"网关把 HTTP 转成 UDP"——这是把一边的应用层和另一边的传输层放在一起比了。准确的分层是：

| 层 | 客户端 ↔ 网关 | 网关 ↔ 后端 |
|---|---|---|
| 应用层（L7） | **HTTP** | **FTP_6650**（`OPEN` / `RETY`） |
| 传输层（L4） | **TCP** | **UDP** |

对等的比较应该是：HTTP ↔ FTP_6650，TCP ↔ UDP。
准确说法：**网关把"跑在 TCP 上的 HTTP"翻译成"跑在 UDP 上的 FTP_6650"**。

仓库自己证明了这个区分：`statusFor` 里同时处理 `*udp.ServerError` 和 `*tcp.ServerError`，而且有两套客户端（`transfer-client/udp/`、`transfer-client/tcp/`）。**同一个 FTP_6650 应用协议，既能跑在 UDP 上，也能跑在 TCP 上**——`OPEN a.txt` 这条命令本身不关心底下是什么。

这也解释了那些重试逻辑的意义：跑 TCP 时可靠性由 TCP 保证，`RETY` 基本用不上；跑 UDP 时应用层必须自己重新实现一遍丢包检测和重传。`TCP_Pack`、`UDP_Pack` 这些类型名看着怪，其实是在模仿 TCP 分段和重传的思路。

**这个区分是实验三的根基**：ALB 工作在应用层，因为它要解析 HTTP；NLB 只能工作在传输层，因为 FTP_6650 是自定义协议，**没有任何标准负载均衡器认识它**。所以不是"NLB 比较弱"，而是根本没有能理解 FTP_6650 的七层负载均衡器。

> 选择自定义 UDP 协议，代价之一就是放弃了整个七层可观测性生态。

## 1.5 自定义协议只有两条命令

```
OPEN <文件名>              把整个文件发我
RETY <文件名> <编号>        第几块没收到，补发
```

数据报的格式：

```
<ID> <NUM_CHUNKS> <SIZE_OF_CHUNK> <64字节数据>
```

**每个包都带着总块数**，所以客户端收到任意一个包就知道该有多少块，才能点名找缺口。

## 1.6 一次请求的完整旅程

```
① 用户：GET /files?name=a.txt
            ↓
② 网关：取出文件名，检查合法性（validateName）
            ↓
③ 网关：申请一个"并发许可"（信号量，最多 4 个同时进行）
            ↓
④ 网关 → 后端："OPEN a.txt"
            ↓
⑤ 后端：从 S3 拉文件 → 切成 64 字节的块 → 逐个发回
            ↓        （这里按概率丢弃一部分）
⑥ 网关：收块，存进 map，等到 2 秒没新包为止
            ↓
⑦ 网关：对照 1..N 点名，发现缺了第 3、7 块
            ↓
⑧ 网关 → 后端："RETY a.txt 3"、"RETY a.txt 7"
            ↓        （最多来回 5 轮）
⑨ 网关：块齐了 → 按编号拼回完整文件
            ↓
⑩ 用户：HTTP 200 + 文件内容
```

**第 ⑤ 到 ⑧ 步会反复发生**，用户完全看不到。他只看到一次请求、一次响应，和一段等待时间——中间可能是 650 次 RETY、20 秒的等待、几千个 UDP 数据报的往返。

## 1.7 网关的两个路由

```go
router.GET("/files",  handleGetFile(upstream, fetch, inflight, queueWait))
router.GET("/health", gateway.handleHealthCheck())
```

**`/files`** —— 真正干活的接口。`?name=a.txt` 用 `c.Query("name")` 取出，校验后交给 `fetch`。

```bash
curl "http://<网关地址>/files?name=test.bin" -o test.bin
```

**`/health`** —— 不是给用户的，是**给 ALB 用的**。ALB 每隔几秒访问一次：

- 返回 **200** → 这台好着呢，继续发流量
- 返回 **503** → 把它从后备池里摘掉

收到 SIGTERM 时先调 `StartDraining()`，`/health` 开始返回 503，ALB 停止发新请求，这台实例把手头的文件传完再退出。这就是**排空（draining）**。

## 1.8 网关的关键细节：许可持有多久

```go
select {
case inflight <- struct{}{}:
    defer func() { <-inflight }()     // 拿到许可
case <-c.Request.Context().Done():    // 客户端断开
    c.AbortWithStatus(503)
    return
case <-timer.C:                       // 排队 5 秒超时
    c.JSON(503, gin.H{"error": "the gateway is busy, try again"})
    return
}
```

拿到许可之后：

```go
file_data, err := fetch(upstream, name)
```

**这里没有超时，也没有把 HTTP 的 context 传进去。**两个后果：

1. 许可会被占到整个 UDP 传输结束，最坏约 **20 秒**。
2. 客户端中途断开，`fetch` **不会被取消**，照样跑完，许可照样被占。

算一下单个网关任务的吞吐上限：

$$\frac{\text{max\_inflight}}{\text{单次传输耗时}} = \frac{4}{20\text{s}} = 0.2 \text{ 请求/秒}$$

而扩容目标是 100 请求/分钟/任务 ≈ 1.67 请求/秒。**在高丢包、大文件场景下，网关物理上达不到扩容阈值**——它会先被慢请求占满，新请求排队 5 秒后吐 503。

## 1.9 状态码：免费的实验仪表盘

`statusFor` 把底层失败翻译成 HTTP 状态码：

| 状态码 | 含义 | 说明什么 |
|---|---|---|
| **200** | 成功 | — |
| **404** | `ERR file-not-found` | 文件不存在 |
| **502** | 其他 `ERR` 回复 | 协议层面出错 |
| **504** | `ErrNoData` / `ErrIncomplete` / 网络错误 | **丢包导致传输失败** |
| **503** | 排队 5 秒超时 / 客户端断开 | **网关饱和** |

**不用加任何日志，光看 Locust 的状态码分布就能区分两种失败原因**：504 = 网络/重试失败，503 = 并发饱和。这是实验三现成的测量手段。

一个小遗憾：`ErrNoData`（连第一个包都没收到）和 `ErrIncomplete`（收了大半补不齐）都映射成 504，区分不了。想区分的话，这正是题目允许"添加额外日志"的地方。

## 1.10 三道关卡

系统里有三个地方会"卡住"或"丢东西"，实验基本都围绕它们：

| 关卡                   | 位置         | 满了会怎样              |
| ---------------------- | ------------ | ----------------------- |
| **网关信号量**（4 个） | 网关入口     | 排队 5 秒，超时返回 503 |
| **模拟丢包**（百分比） | 后端收发两端 | 包直接蒸发              |
| **后端队列**（32 格）  | 后端入口     | 静默丢弃，记一条日志    |

记住这三道关卡，很多现象就能解释。比如"为什么 1% 丢包会让 4MB 文件彻底失败"——不是第二道关卡的问题，是第三道。

## 1.11 AWS 上的样子

```
        用户
         │
    ┌────▼────┐
    │   ALB   │  七层，懂 HTTP，能统计请求数
    └────┬────┘
    ┌────▼────────┐
    │  网关 × 2~4 │  按"每任务请求数"扩容（目标 100/min）
    └────┬────────┘
    ┌────▼────┐
    │   NLB   │  四层，只转发，看不懂 UDP 里是什么
    └────┬────┘
    ┌────▼────────┐
    │  后端 × 2~4 │  只能按 CPU 扩容（目标 60%）
    └────┬────────┘
    ┌────▼────┐
    │   S3    │  文件真正存放的地方
    └─────────┘
```

两层的**扩容依据不同**，这是老师特意埋的点。

## 1.12 这个服务到底是什么

表面上是个文件下载服务。实际上是**一个人为制造麻烦的教学玩具**：

| 设计 | 正常做法 | 它的做法 |
|---|---|---|
| 分片大小 | 几 KB 到几十 KB | **64 字节** |
| 传输协议 | TCP（自带可靠性） | **UDP + 手写重传** |
| 丢包 | 想尽办法避免 | **故意注入** |
| 重传 | 退避、限流 | **一次性全部齐发** |

每一个"糟糕"的设计都是故意的教具，为的是在一个小系统里复现大系统的经典问题。

> 一句话概括：一个 HTTP 文件下载服务，内部把"取文件"交给一个自己手写的、跑在 UDP 上的不可靠协议。因为 UDP 不保证送达，它必须自己实现分片、检测缺失、重传——**相当于在应用层重新发明了一遍 TCP，而且只发明了一半**（有重传，没有流控）。

---

# 第二部分：Go 语法手册

读这个仓库时反复用到的语法，按出现频率排。

## 2.1 函数签名：名字在前，类型在后

```go
func Serve(transport Transport, source FileSource, workers int) {
```

和 C/Java 相反：

| | C/Java | Go |
|---|---|---|
| 参数 | `int workers` | `workers int` |
| 返回类型 | 写在最前 | 写在参数列表**之后** |

**首字母大写 = 导出（包外可见）**，小写 = 包内私有。Go 没有 `public`/`private` 关键字。

`Send(to protocol.Peer, message []byte) error` 里：
- `protocol.Peer` 是**限定标识符**（包名.类型名），因为 `Peer` 定义在别的包
- `[]byte` 是**字节切片**，用它而不是 `string` 是因为文件可能是二进制

## 2.2 接口：只规定方法，隐式实现

```go
type FileSource interface {
    Fetch(name string) ([]byte, error)
}
```

和 Java 最大的不同：**不需要写 `implements`**。任何类型只要有 `Fetch(string) ([]byte, error)` 这个方法，它自动就是 `FileSource`。

这个仓库里的几个接口，全都只有一两个方法：

| 接口 | 方法数 | 抽象的是 |
|---|---|---|
| `FileSource` | 1 | 文件从哪来 |
| `Transport` | 2 | 消息怎么收发 |
| `net.Addr` | 2 | 一个网络地址 |
| `io.Writer` | 1 | 能接收字节的东西 |

> The bigger the interface, the weaker the abstraction.

小接口容易实现、容易组合、容易伪造。标准库最著名的 `io.Reader`、`io.Writer` 各只有一个方法。

**接口还可能约定并发契约**（编译器不检查，只能靠文档和纪律）：

```go
// Serve calls Receive from a single goroutine only, but calls Send
// from many goroutines at once, so every implementation's Send must
// be safe for concurrent use.
```

这就是为什么 `Receive` 可以复用外层的 `buf`（单 goroutine 调用），而 `Send` 必须并发安全。

## 2.3 `make`：不是构造函数

Go **没有构造函数**。`make` 是内建函数，**只能用于 slice、map、channel**：

```go
s := make([]int, 0, 10)      // 切片：长度0，容量10
m := make(map[string]int)    // 映射
c := make(chan job, 32)      // 通道：缓冲32
```

这三种类型内部都有运行时结构（底层数组、哈希桶、缓冲区+等待队列+锁），光分配内存不够，必须初始化这些结构才能用。

参数含义**按类型各自定义**，不是统一签名——所以它必须是编译器内建的。

对比三种创建方式：

```go
make(chan job, 8)                    // slice/map/chan 专用
job{message: msg, from: peer}        // 结构体：复合字面量
new(int)                             // 任意类型，返回指针，内容置零
```

`new(chan job)` 没用——零值是 `nil`，`nil` channel 永远阻塞。

## 2.4 复合字面量：直接写出一个值

```go
&UDPTransport{conn: conn, sendLossPercent: 5}
```

- `UDPTransport` 类型名，`{...}` 字面量，`字段名: 值`
- `conn: conn` 看着重复，是因为左边是**字段名**、右边是**变量名**，恰好同名
- **没写的字段一律取零值**（数字 0、字符串 ""、bool false、指针/接口 nil）
- 前面的 `&` 是取地址，得到指针

这里**必须**用 `&`，因为方法的接收者是 `*UDPTransport`，只有指针类型才满足 `Transport` 接口。

同样的花括号语法也用于：

```go
[]int{1, 2, 3}                    // 切片
map[string]int{"a": 1}            // 映射
struct{}{}                        // 空结构体的值 ← 信号量用的
```

`struct{}{}` 看着像乱码：前面 `struct{}` 是**类型**（匿名空结构体），后面 `{}` 是**字面量**。

也可以省略字段名按顺序填（`&UDPTransport{conn, 5, 0}`），但很脆弱——加个字段就全错位，所以实践中几乎总是写字段名。

## 2.5 方法与接收者

```go
func (transport *UDPTransport) Send(...) error
//   ^^^^^^^^^^^^^^^^^^^^^^^^^ 接收者，相当于 this/self
```

**什么时候必须用指针接收者：**

1. 要修改结构体字段
2. 结构体含 `atomic.Bool`、`sync.Mutex` 等不能复制的类型
3. 结构体很大，不想每次调用都复制

值接收者会**复制整个结构体**，`Add(1)` 加在副本上，外面纹丝不动；而且 `atomic` 类型内部有 `noCopy` 标记，复制会被 `go vet` 报错。

## 2.6 函数是一等公民

```go
var IntN = rand.IntN      // 没括号 → 传递函数本身
IntN(100)                 // 有括号 → 调用它
```

**有括号 = 调用，没括号 = 函数值本身**，这条规则没有例外。

严格说函数值**不是指针**：不能解引用、不能取地址再调用、不能互相比较（只能和 `nil` 比）。底层确实含一个代码指针，但 Go 的类型系统把它隐藏了。

作者把 `rand.IntN` 做成变量的理由写在注释里：

```go
// It is a variable only so tests can script which messages are dropped.
```

**变量可以被替换，函数不能。**所以可以这样编排丢包：

```go
// 想让所有消息都被丢弃
loss.IntN = func(n int) int { return 0 }

// 想按剧本丢弃第 2、5、7 个
calls := 0
loss.IntN = func(n int) int {
    calls++
    if calls == 2 || calls == 5 || calls == 7 { return 0 }
    return 99
}
```

这是最轻量的依赖注入——只需要替换一个函数时，比定义接口方便。代价是包级变量是全局可变状态，只适合测试和实验。

**两个时刻别混淆：**

```go
var IntN = rand.IntN      // 时刻 A：程序启动时执行一次，不产生随机数
return IntN(100) < percent // 时刻 B：每个数据报执行一次，消耗一个随机数
```

4 MB 文件发出时，时刻 B 发生 65536 次，每次独立——这就是 $(1-p)^N$ 模型成立的根据。

## 2.7 `:=`、`_`、多返回值

```go
_, err := transport.conn.WriteTo(message, to)
```

- `:=` 短变量声明，类型由编译器推断，只能在函数内用
- `_` 空白标识符，**显式丢弃不要的值**

Go 规定**声明了的变量必须使用**，否则编译失败：

```go
n, err := conn.WriteTo(...)   // ❌ 后面不用 n 就编译不过
_, err := conn.WriteTo(...)   // ✅
```

这是强制的，好处是不会有僵尸变量。

**多返回值 + 最后一个是 error**，是 Go 的错误处理惯例（没有异常机制）：

```go
data, err := source.Fetch("a.txt")
if err != nil {
    // 出错了，data 不可用
}
```

出错时其他返回值取零值，调用方不该使用。

## 2.8 map 的两值查法

```go
_, found := chunks[id]
if !found {
    missing = append(missing, id)
}
```

查 map 时可以要**两个**返回值：值 + "这个键存不存在"。这里不关心值本身（用 `_` 丢掉），只关心存不存在。

**注意：Go 的 map 不是并发安全的。**多个 goroutine 同时写会直接 panic（运行时报 "concurrent map writes"）。这正是"如果给后端加缓存"会引入的第一个真正需要锁的地方。

## 2.9 goroutine：一个字启动并发

```go
doSomething()      // 执行完才往下走
go doSomething()   // 启动后立刻往下走，不等它
```

**和线程的区别：**

| | 操作系统线程 | goroutine |
|---|---|---|
| 初始栈 | 1–8 MB | **2 KB**（按需增长）|
| 创建成本 | 高，要进内核 | 极低，用户态 |
| 开几万个 | 会崩 | **很正常** |
| 谁调度 | 操作系统 | Go 运行时 |

**那个奇怪的写法：**

```go
func() { ... }       // 定义一个匿名函数
func() { ... }()     // 定义并立刻调用（注意结尾括号）
go func() { ... }()  // 在新 goroutine 里调用
```

结尾那对 `()` 是调用。没有它 `go` 就没东西可跑（编译器会报错，`go` 后面必须跟函数调用）。

**最大的风险是竞态：**

```go
count := 0
for i := 0; i < 1000; i++ {
    go func() { count++ }()   // ❌ 结果不确定
}
```

`count++` 不是原子操作（读→加→写三步），中间可能被打断。

两种解法：**用 channel 传递（推荐）**，或**用 atomic/锁保护**。

检查工具：

```bash
go run -race main.go
go test -race ./...
```

加 `-race` 会直接告诉你哪两行在抢同一个变量。

## 2.10 channel：带锁的队列 + 阻塞唤醒

### 为什么不用共享列表

```go
tasks := []string{"活1", "活2", ...}   // 所有人都能看到

go func() {
    for len(tasks) > 0 {
        t := tasks[0]        // worker A、B 可能同时拿到"活1"
        tasks = tasks[1:]    // 列表被砍两次，"活2"凭空消失
        做(t)
    }
}()
```

要修就得到处加锁，忘一个就出 bug。

### channel 的做法

```go
jobs := make(chan job, 32)

jobs <- 活1              // 发送方塞进去

go func() {              // 8 个 worker 取
    for t := range jobs {
        做(t)
    }
}()
```

**Go 保证：一个值只会被一个接收方取到。**不需要任何锁。

### 关键在于所有权转移

```
发送之前：  活1 属于主循环
            ↓  jobs <- 活1
发送之后：  活1 属于 channel
            ↓  t := <-jobs
取出之后：  活1 属于 worker A
```

每个时刻**只有一个 goroutine 能碰到这个值**，所以不存在"两个 goroutine 同时读写同一数据"——**竞态在设计上被排除了，不是靠锁去防**。

比喻：共享内存+锁像一块公共白板（谁都能写，靠"先拿笔"的纪律维持）；channel 像传递一个文件夹（递给你就在你手里，我不可能同时翻它）。

### 内部结构

```go
type hchan struct {
    buf      unsafe.Pointer  // 环形缓冲区
    qcount   uint            // 当前元素数
    dataqsiz uint            // 容量
    sendq    waitq           // 等待发送的 goroutine
    recvq    waitq           // 等待接收的 goroutine
    lock     mutex           // 一把锁
}
```

三样东西：**环形缓冲区 + 一把锁 + 两个等待队列**。

那两个等待队列是和普通队列最大的区别。普通队列满了只能忙等轮询；channel 满了，发送方 goroutine 被**挂起**进 `sendq`，让出 CPU，有人取走后被**唤醒**。

**"阻塞"的真相不是忙等，是真的睡过去了。**而且挂起的是 goroutine 不是线程——不进内核，纳秒级。8 个 worker 全在等，实际可能只占用 1–2 个操作系统线程。

### 阻塞行为表

| 情况 | 发送 `c <- x` | 接收 `<-c` |
|---|---|---|
| 缓冲区有空位 | 立即返回 | — |
| 缓冲区满了 | **阻塞** | — |
| 缓冲区有数据 | — | 立即拿到 |
| 缓冲区空了 | — | **阻塞** |
| 已关闭 | panic | 立即返回零值 |

### `range` 和 `close`

```go
for next := range jobs { ... }
```

不断取值，**直到 channel 被关闭且里面的值全部取完**，然后循环自然结束。

**关闭是发送方的责任**——往已关闭的 channel 发送会 panic。代码里 `close(jobs)` 在主循环里，正是唯一的发送方。

### `select` 做非阻塞发送

```go
select {
case jobs <- job{message: message, from: from}:
default:
    printDebugMessage("Overloaded: dropped incoming datagram")
}
```

`select` 同时等多个 channel 操作，哪个先就绪走哪个。**加上 `default` 后含义变成：能立刻成功就发，否则立刻放弃——永不阻塞。**

去掉 `default` 的话，队列满时主循环卡住，没人去 `Receive` 读新数据报，整个服务退化成串行。

### 当信号量用

```go
inflight := make(chan struct{}, 4)

inflight <- struct{}{}   // 获取许可，满了就阻塞
<-inflight               // 释放许可
```

`struct{}` 占 **0 字节**，传的值不携带任何信息，**只有"占了一个位置"这件事有意义**。这就是计数信号量。

Go 标准库没有信号量类型，用带缓冲 channel 代替。比 `Mutex` 强的地方是能配合 `select` 做超时——`Mutex.Lock()` 一旦调用就只能死等。

> Don't communicate by sharing memory; share memory by communicating.

## 2.11 `defer`

```go
defer func() { <-inflight }()
```

`defer` 把一次调用推迟到当前函数返回时执行，**无论是正常返回还是中途出错返回**。

两种写法的区别很重要：

```go
defer fmt.Println(time.Now())                 // 参数现在就求值，打印此刻的时间
defer func() { fmt.Println(time.Now()) }()    // 整个函数延迟到最后执行
```

典型用途是释放资源：

```go
defer conn.Close()           // socket 是有限的系统资源
defer running.Done()         // WaitGroup 计数 -1
defer func() { <-inflight }() // 释放信号量许可
```

## 2.12 `sync.WaitGroup`

一个计数器，用来等所有 goroutine 干完：

```go
running.Add(1)        // 启动一个，+1
defer running.Done()  // 结束时 -1
running.Wait()        // 卡住，直到归零
```

配合 `close` 做优雅关闭：

```go
close(jobs)      // 不再接新任务，但已排队的还在
running.Wait()   // 等 worker 把手头的活干完
return
```

## 2.13 `fmt.Fprintf`：第一个参数决定去哪

```go
fmt.Fprintf(os.Stderr, "...")   // 写到屏幕（标准错误）
fmt.Fprintf(conn, "OPEN %v", filename)  // 写到网络连接 ← 发出一个 UDP 数据报
```

`Fprintf` 的第一个参数类型是 `io.Writer` 接口，只要求一个 `Write([]byte) (int, error)` 方法。`*net.UDPConn` 正好有，所以能当输出目标。

| 函数 | 输出到 | 格式化 |
|---|---|---|
| `Print` | stdout | 否 |
| `Printf` | stdout | 是 |
| `Sprintf` | 返回字符串 | 是 |
| `Fprintf` | **指定目标** | 是 |
| `Appendf` | **追加到 []byte** | 是 |

仓库里看第一个参数就能分辨：`os.Stderr` 是日志，`conn` 是网络消息。

`sendPack` 用 `fmt.Appendf` 而不是 `[]byte(fmt.Sprintf(...))`，是因为前者直接往字节切片里写，后者要先造字符串再拷贝一次。

## 2.14 socket 相关

```go
var conn *net.UDPConn
conn, err := net.DialUDP("udp", nil, target)
```

`*net.UDPConn` 是 Go 对 UDP socket 的封装，底层就是操作系统的文件描述符。

**UDP 的 "connected socket" 不是连接。**`DialUDP` 只是在本地记下"这个 socket 默认发给谁"，**没有任何数据包被发出，没有握手**。好处是之后可以 `conn.Write(data)` 而不用每次指定地址。

对比服务端用的是**未连接** socket，所以每次都要 `conn.WriteTo(message, to)` 指定发给谁。

| 概念 | 代码 |
|---|---|
| 创建 | `net.DialUDP(...)` |
| 发数据 | `conn.Write(...)` 或 `fmt.Fprintf(conn, ...)` |
| 收数据 | `conn.ReadFromUDP(...)` |
| 关闭 | `conn.Close()` |

**UDP 保留消息边界**：一次 `Write` 就是一个独立的数据报，对方一次 `Read` 正好读到这一条。所以可以放心用一次 `Fprintf` 发一条命令，不需要结束符。TCP 则是字节流，边界会糊在一起。

这也是为什么 `WriteTo` 的返回字节数能忽略——UDP 不存在"只发了一半"。

---

# 第三部分：代码精读

## 3.1 客户端：发 OPEN

### 顶部四个常量决定一切

```go
const (
	maxRetryRounds  = 5      // 补发最多来回 5 轮
	maxOpenAttempts = 5      // OPEN 最多试 5 次
	maxChunks       = 65536  // 一个文件最多 65536 块
)

var readTimeout = 2 * time.Second   // 等多久算"服务器不说话了"
```

$65536 \times 64 \text{ 字节} = 4 \text{ MiB}$ —— 这就是 4MB 上限的由来。

**最坏耗时**：5 次 OPEN + 5 轮重试 × 2 秒 ≈ **20 秒**（注释里也写了这个数字，并说明"well inside a load balancer's 60s idle timeout"）。

超过 4 MB 的文件，`parseDatagram` 会因为 `num_chunks > maxChunks` 把**每一个**数据报都判为非法，最后返回 `ErrNoData`——断崖式失败，不是优雅降级。

### OPEN 重试循环

```go
chunks := make(map[int]transferdata.TCP_Pack)
num_chunks := 0
for attempt := 0; attempt < maxOpenAttempts && num_chunks == 0; attempt++ {
    conn, err = redial(conn, address)
    if err != nil { return nil, err }

    _, err = fmt.Fprintf(conn, "OPEN %v", filename)
    if err != nil { return nil, fmt.Errorf("sending OPEN: %w", err) }

    num_chunks, err = readChunks(conn, chunks)
    if err != nil { return nil, err }
}
if num_chunks == 0 {
    return nil, ErrNoData
}
```

**`chunks` 是一个 map**，键是块编号，值是那一块的数据：

```
1 → 第1块    2 → 第2块    5 → 第5块
（缺 3 和 4，一查就知道）
```

**循环条件有两个，用 `&&` 连接：**

- `attempt < maxOpenAttempts` —— 还没试够 5 次
- `num_chunks == 0` —— **还没收到任何有效数据**

第二个是关键：只要收到一个有效包，`num_chunks` 就有值了，循环**立刻结束**，不会白发 4 次。

**每次重试都 `redial` 换新 socket**：新 socket = 新源端口 = 负载均衡器**可能把你分到另一台服务器**。上一台挂了或太忙，换一台可能就好了。

**"发 OPEN" 就是这一行**：

```go
fmt.Fprintf(conn, "OPEN %v", filename)
```

拼出 `OPEN a.txt` 这 10 个字符，作为一个 UDP 数据报发出去。`OPEN` 是协议规定的命令名，就像 HTTP 的 `GET`。

注意：**这里的 `err` 只在本地出错时非空**（如连接已关闭）。数据报在网上丢了，这里不会报错——这就是 UDP。

**一个协议缺陷**：空文件和"没收到"长得一模一样（协议对空文件什么都不发），所以请求一个空文件要白等 10 秒才报 `ErrNoData`。

## 3.2 客户端：点名找缺口

```go
func missingChunkIds(chunks map[int]transferdata.TCP_Pack, num_chunks int) []int {
	missing := make([]int, 0)
	for id := 1; id <= num_chunks; id++ {
		_, found := chunks[id]
		if !found {
			missing = append(missing, id)
		}
	}
	return missing
}
```

**从 1 数到 N，挨个查在不在篮子里，不在就记下来**，返回 `[3, 7]`。

能这么查是因为**每个数据包都带着总块数**。收到任意一个包就知道该有多少块。如果协议不带总数，客户端根本无法判断是"收完了"还是"丢了最后几个"。

## 3.3 客户端：补发循环（问题的源头）

```go
silent := false
for round := 0; round < maxRetryRounds; round++ {
    missing := missingChunkIds(chunks, num_chunks)
    if len(missing) == 0 {
        break                      // 收齐了，提前结束
    }
    if silent {
        conn, err = redial(conn, address)   // 上轮完全没回应 → 换台服务器
    }
    for _, id := range missing {
        fmt.Fprintf(conn, "RETY %v %v", filename, id)   // ← 齐发，没有任何间隔
    }
    before := len(chunks)
    _, err := readChunks(conn, chunks)
    silent = len(chunks) == before     // 这轮一个新块都没收到
}

missing := missingChunkIds(chunks, num_chunks)
if len(missing) > 0 {
    return nil, fmt.Errorf("%w: %v", ErrIncomplete, missing)
}
```

**整个系统最大的设计缺陷就在那个内层 for 循环**：缺 2 个发 2 条，**缺 3000 个就在几毫秒内发 3000 条**，没有任何限速、退避或批量。

`silent` 的作用是容错：上一轮完全没回应，可能是那台后端挂了或者 RETY 全被丢弃，换个新 socket 试试。

每轮最多等 2 秒，5 轮 10 秒。加上前面 OPEN 的 10 秒，**最坏 20 秒**。

失败返回 `ErrIncomplete`，并列出缺失的编号 → 网关翻译成 **504**。

## 3.4 后端第 ① 步：从 socket 收数据报

```go
for {
    message, from, err := transport.Receive()
    ...
}
```

`for {}` 无条件 = **无限循环**，服务器的典型形态。

`Receive()` 会**卡住**直到有数据报到达——这个 goroutine 睡过去了，不占 CPU，操作系统收到网络包时才唤醒它。

| 返回值 | 内容 | 例子 |
|---|---|---|
| `message` | 数据报的文本 | `"OPEN a.txt"` |
| `from` | 谁发来的 | `10.0.1.5:54321` |
| `err` | 出错了吗 | 通常 `nil` |

`from` 很重要——UDP 没有连接，服务端必须记住回复发给谁。

内部：

```go
buf := make([]byte, 1024)
n, from, err := transport.conn.ReadFromUDP(buf)
...
return strings.TrimSpace(string(buf[:n])), from, nil
```

`buf[:n]` **只取实际收到的前 n 个字节**，后面是垃圾。

**潜在问题**：超过 1024 字节的数据报会被**静默截断**，代码里没有任何检查。实际不会发生，因为命令很短、数据包也只有 64 字节加几个数字的头。

`buf` 在循环外创建被反复复用——安全，因为 `Receive` 只在单个读取 goroutine 里调用（接口的并发契约）。

**这一步不丢东西。**

## 3.5 后端第 ② 步：两道关卡

### 关卡 A：模拟丢包（`Receive` 内部）

```go
if loss.ShouldDrop(transport.recvLossPercent) {
    fmt.Fprintf(os.Stderr, "DEBUG: Simulated loss: dropped incoming datagram...")
    continue        // ← 关键
}
```

`continue` 让 `Receive` 内部的 for 循环**回到开头，重新读下一个数据报**。这个被丢弃的数据报**从未返回给主循环**——对 `Serve` 来说它根本不存在。

**所以 recv-loss 几乎不消耗服务端资源**，被丢的包连队列都没进。

### 关卡 B：队列满（`Serve` 主循环）

```go
select {
case jobs <- job{message: message, from: from}:
default:
    printDebugMessage("Overloaded: dropped incoming datagram")
}
```

**非阻塞发送**：能立刻放进去就放，放不进去直接走 default。

注释解释了为什么宁可丢也不能等：

```go
// A non-blocking send: if the queue is full we drop the message instead of
// stalling the reader, which would bring back one-request-at-a-time behavior.
```

阻塞的话主循环会卡住，不去 `Receive` 收新数据报，整个服务退化成串行。

### 两种丢弃的对比

|      | 关卡 A           | 关卡 B         |
| ---- | ---------------- | -------------- |
| 位置 | `Receive` 内部   | `Serve` 主循环 |
| 原因 | 人为模拟丢包     | 队列满了       |
| 概率 | 固定百分比       | 取决于负载     |
| 日志 | `Simulated loss` | `Overloaded`   |

**实验能靠这两条日志区分它们**——"失败是因为丢包"和"失败是因为过载"是完全不同的结论。

### 队列有多大

```go
jobs := make(chan job, workers*4)
```

`workers = 8` 时容量是 **32**。客户端发现缺 3000 块就一次性发 3000 个 RETY，几毫秒内涌到，队列接住 32 个，**剩下 2968 个全部被丢弃**。

这就是"重试风暴打爆后端"的具体机制。

### 第 ② 步全貌

```
数据报到达 socket
      ↓
  掷骰子（recv-loss）
      ├─ 命中 → 丢弃，记 "Simulated loss" → 读下一个
      ↓ 没命中
  返回给主循环
      ↓
  试着放进 32 格队列
      ├─ 队列满 → 丢弃，记 "Overloaded"
      ↓ 有空位
  成功入队，等 worker 来取
```

## 3.6 后端第 ③ 步：worker 取走，解析命令

### worker 池的启动

```go
var running sync.WaitGroup
for worker := 0; worker < workers; worker++ {
    running.Add(1)
    go func() {
        defer running.Done()
        for next := range jobs {
            handleCommand(transport, source, next.message, next.from)
        }
    }()
}
```

这个 for 循环**瞬间跑完**——启动 8 个 goroutine，然后立刻去跑主循环。8 个 worker 各自在 `range jobs` 上等，一个任务进来，Go 保证**恰好一个**拿到。

### 优雅关闭

```go
close(jobs)      // 不再接新任务
running.Wait()   // 等 worker 把队列里剩下的处理完
return
```

`close` 之后已排队的 job **不会丢**，worker 处理完 `range` 自然退出。

这对**缩容实验**很关键：后端实例被摘掉时，正在传的文件能不能传完。

### handleCommand

```go
fields := strings.Fields(message)     // ["OPEN", "a.txt"]
command := fields[0]

switch command {
case "OPEN":
    if len(fields) < 2 { sendError(transport, from, "missing-argument"); return }
    handleOpen(transport, source, from, fields[1])
case "RETY":
    if len(fields) < 3 { sendError(transport, from, "missing-argument"); return }
    handleRetry(transport, source, from, fields[1], fields[2])
default:
    printDebugMessage(...)   // 未知命令：只记日志，不回复
}
```

Go 的 `switch` **每个 case 自动 break**，不会像 C 那样往下穿透。

**两个值得注意的地方：**

1. **未知命令不回复**，客户端只能等到超时才知道出问题。
2. **这解释了文件名为什么不能有空格**：`OPEN my file.txt` 切成 `["OPEN", "my", "file.txt"]`，`fields[1]` 只拿到 `"my"`。所以网关的 `validateName` 要禁止空格——校验在入口做，后端信任传进来的东西。

### 为什么一把锁都没有

需要锁的条件是**两个都满足**：多个 goroutine 访问同一块内存，且至少一个在写。

一个 worker 处理 `OPEN` 时碰到的东西：

| 变量 | 哪来的 | 谁能碰 |
|---|---|---|
| `file_data` | 函数内创建 | **只有这个 worker** |
| `tcp_packs` | 函数内创建 | **只有这个 worker** |
| `pack` | 循环变量 | **只有这个 worker** |
| `filename`、`to` | 参数 | 这个 worker，只读 |
| `transport`、`source` | 参数 | **所有 worker 共享** |

前几个全是**局部变量**，每次调用创建一套新的，存在各自的栈上。worker A 的 `file_data` 和 worker B 的是**两块完全不同的内存**——哪怕处理同一个文件，各拉一份、各切一份。**代价是内存浪费，好处是零竞争。**

共享的 `transport` / `source` 全是**只读**使用：`sendLossPercent` 创建后从不修改，`conn.WriteTo` 和 `loss.IntN` 本身并发安全。

唯一真正可变的共享状态是 `stopped`，所以它用了 `atomic.Bool`。

**三种处理共享的方式，这个服务三种都用了：**

| 做法 | 用在哪 |
|---|---|
| **不共享**（局部变量） | 文件内容、分片、数据包 |
| **只读共享** | `transport`、`source` 的各字段 |
| **用并发安全的工具** | `jobs`（channel）、`stopped`（atomic） |

**没有一处需要显式加锁。不是作者忘了，是设计上就避开了。**

## 3.7 后端第 ④ 步：取文件、切块、发回（实验二的核心）

### handleOpen

```go
func handleOpen(transport Transport, source FileSource, to Peer, filename string) {
	file_data, err := source.Fetch(filename)        // ① 从 S3 取文件
	if err != nil {
		sendError(transport, to, "file-not-found")   // ② 取不到回 ERR
		return
	}
	tcp_packs := tcpdata.ChunkBytes(file_data)       // ③ 切成 64 字节块

	for _, pack := range tcpdata.ReformatToUDPPacket(tcp_packs) {
		err := sendPack(transport, to, pack)          // ④ 逐个发出
		if err != nil { ...; return }
	}
}
```

第 ④ 步是整个服务最费资源的地方——4MB 文件循环 **65536 次**，每次调一次 `Send`，每次掷一次丢包骰子。

而那个 `if err != nil` 检查**对丢包完全无效**，因为 `Send` 丢包时返回 `nil`（见 4.2）。

### handleRetry —— 65536 倍读放大

```go
func handleRetry(transport Transport, source FileSource, to Peer, filename string, idText string) {
	file_data, err := source.Fetch(filename)        // ← 又读了整个文件
	if err != nil { sendError(...); return }
	tcp_packs := tcpdata.ChunkBytes(file_data)       // ← 又切成 65536 块

	id, err := strconv.Atoi(idText)
	if err != nil || id < 1 || id > len(tcp_packs) {
		sendError(transport, to, "bad-chunk-id")
		return
	}

	err = sendPack(transport, to, tcpdata.ReformatToUDPPacket(tcp_packs)[id-1])
	//                            ^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^
	//                            把全部块都转换一遍，再取其中一个
}
```

**`handleOpen` 和 `handleRetry` 的前三步完全一样**，区别只在最后：一个发全部，一个只发第 `id-1` 个。

**所以为了发出 64 字节，后端重做了全部准备工作。**

$$\frac{4194304 \text{ 字节}}{64 \text{ 字节}} = 65536$$

放大倍数 = 块数 = 文件大小 ÷ 64。这个缺陷对小文件几乎无害，对大文件是毁灭性的。

### 为什么会这样写：无状态

后端是**无状态**的。每个 `RETY` 到达时可能被任何一个 worker 处理，甚至被另一台服务器处理（NLB 会分流）。后端**不记得**刚才给谁发过什么文件，所以每次只能从头来。

| | 好处 | 代价 |
|---|---|---|
| 后端无状态 | 任何一台能处理任何请求；`redial` 换服务器照样工作；扩缩容随意；**一把锁都没有** | **每个 RETY 重读整个文件** |

对比之下**网关是有状态的**——它用 `chunks` map 存着所有收到的块，知道还缺哪些，状态贯穿整次下载。

### sendPack

```go
func sendPack(transport Transport, to Peer, pack tcpdata.UDP_Pack) error {
	message := fmt.Appendf(nil, "%d %d %d ", pack.Id, pack.Num_Packs, pack.Data.Size)
	message = append(message, pack.Data.Data[:]...)
	return transport.Send(to, message)
}
```

**头部是文本，负载是二进制**，所以整体必须是 `[]byte`。

`pack.Num_Packs` 很关键——**每个包都带着总块数**，客户端才能点名。

## 3.8 Terraform：autoscaling.tf

### Terraform 基本语法

```hcl
resource "类型" "你起的名字" {
  配置项 = 值
}
```

- `"aws_appautoscaling_target"` 是 AWS 定好的**类型名**
- `"gateway"` 是你起的名字，用于在别处引用
- `${...}` 是插值，`var.xxx` 引用变量，`aws_xxx.yyy.zzz` 引用另一个资源的属性

Terraform 是**声明式**的：你描述要什么，它对比现状补差异；**四个 resource 没有先后顺序**，依赖关系从引用关系里自动推导。

### 每层两个 resource

| resource | 作用 |
|---|---|
| `aws_appautoscaling_target` | **能扩的范围**：2 到 4 |
| `aws_appautoscaling_policy` | **什么时候扩**：看什么指标、目标多少 |

### target 的四个字段

```hcl
service_namespace  = "ecs"                       // 扩的是 ECS（还可以是 dynamodb/lambda 等）
scalable_dimension = "ecs:service:DesiredCount"  // 扩的是任务数量
resource_id        = "service/${集群名}/${服务名}"  // 哪个服务
min_capacity       = 2                           // 最少 2 个（跨可用区，保可用性）
max_capacity       = 4                           // 最多 4 个（防失控烧钱）
```

`DesiredCount` 就是"期望运行几个任务"。**整套扩缩容机制，最终落到的动作就是修改这一个整数。**

**对实验三的意义**：扩容能改的**只有任务数**。而实验一证明的瓶颈是**单实例内部的队列深度**（`workers × 4`），那个数字由容器启动参数决定，写死在任务定义里——**自动扩缩容碰不到它**。

### policy：目标追踪

```hcl
policy_type = "TargetTrackingScaling"

target_tracking_scaling_policy_configuration {
    target_value       = 100     // 每任务每分钟 100 个请求
    scale_out_cooldown = 60      // 扩容后等 60 秒
    scale_in_cooldown  = 120     // 缩容后等 120 秒

    predefined_metric_specification {
      predefined_metric_type = "ALBRequestCountPerTarget"
      resource_label         = "${ALB}/${目标组}"
    }
}
```

**目标追踪**像空调恒温：你设目标值，AWS 自己算该加几个。

$$\text{需要的任务数} = \frac{\text{总请求数}}{100}$$

**两个冷却时间不对称是有原因的**：扩容不是瞬间生效的（拉镜像、启动、健康检查要 30–60 秒），没有冷却会来回震荡。而缩容比扩容更谨慎（120 > 60），因为犯错代价不同：

| | 错误扩容 | 错误缩容 |
|---|---|---|
| 后果 | 多花一点钱 | **用户请求失败** |
| 可逆性 | 容易 | 来不及 |

**对实验三的操作意义**：压力上来后至少 60 秒才可能看到任务数变化，撤掉后至少 120 秒才开始缩容，再加上 CloudWatch 上报延迟 1–2 分钟。所以**负载测试每个阶段至少要跑 5 分钟**。

### 后端：只能按 CPU

```hcl
# Backend: a network load balancer has no per-target request metric, so scale on CPU
predefined_metric_type = "ECSServiceAverageCPUUtilization"
target_value           = 60
```

这行注释是整个文件最重要的一句。后端那边**没有 `resource_label`**，因为 CPU 是 ECS 自己的指标，不涉及负载均衡器。

### 对比表

| | 网关 | 后端 |
|---|---|---|
| 负载均衡器 | ALB（七层）| NLB（四层）|
| 协议 | HTTP（标准）| FTP_6650（自定义）|
| 能数请求吗 | ✅ | ❌ |
| 扩容依据 | 每目标请求数 | **CPU 利用率**（退而求其次）|
| 并发控制 | `max_inflight = 4`（信号量）| `workers = 8`（工作池）|

NLB 看到的只是一堆 UDP 数据报在流动，它不知道一个数据报是 `OPEN` 还是 `RETY`，不知道哪些属于同一次"请求"，甚至不知道"请求"这个概念存在。它能提供的只有流量字节数、活跃流数、新建流数。

---

# 第四部分：丢包的完整生命周期

## 4.1 什么是丢包

**丢包是静默的。**没有人会通知发送方"你那个包丢了"。发送方调用 `send()` 成功返回，数据却永远不会到达；接收方也不知道有东西本该来但没来。

- **TCP** 自己处理丢包——编号、ACK、超时重传，对上层隐藏一切
- **UDP** 什么都不做，要可靠性应用层自己实现

这个服务选了 UDP，所以 `OPEN` / `RETY` 本质上就是**在应用层重新发明了一遍 TCP 的重传**。

## 4.2 `ShouldDrop` 制造它

```go
// loss/loss.go —— 整个包只有十几行
var IntN = rand.IntN

func ShouldDrop(percent int) bool {
	return IntN(100) < percent
}
```

`IntN(100)` 产生 0–99 的均匀随机整数（**不含 100**）：

| percent | 命中的数字 | 概率 |
|---|---|---|
| 0 | 无 | 0% |
| 5 | 0,1,2,3,4 | 5% |
| 100 | 0–99 | 100% |

两个边界都正好闭合，配套测试就在守这两个边界。

**精度只到整数百分比**，这是个真实的实验约束：测不了 0.5%。4MB 文件的理论临界点约 0.05%，这个粒度下根本测不出来——所以实验设计上要反过来，**固定一个能测的丢包率，通过改变文件大小来跨越临界点**。

`ParsePercent` 在入口校验（非数字、负数、>100 都报错），所以 `ShouldDrop` 内部不再检查——**校验只做一次，在边界上**，和网关的 `validateName` 思路一致。

## 4.3 `return nil` 隐藏它

```go
func (transport *UDPTransport) Send(to protocol.Peer, message []byte) error {
    if loss.ShouldDrop(transport.sendLossPercent) {
        fmt.Fprintf(os.Stderr, "DEBUG: Simulated loss: dropped outgoing datagram (%v bytes)\n", len(message))
        return nil        // ← 整个文件最关键的一行
    }
    _, err := transport.conn.WriteTo(message, to)
    return err
}
```

**丢弃时返回 `nil`，也就是"成功"。**注释写明了理由：

> a real sender cannot tell that a datagram was lost

这是对真实网络语义的忠实模拟——你调用 `sendto()`，内核把包交给网卡就返回成功了，包在三跳外被丢弃你永远不会知道。

**这一行决定了整个系统的失效模式。**`handleOpen` 里的错误检查永远不会因为丢包触发，服务端会心满意足地走完 65536 次循环，报告"全部发送成功"。

如果 `Send` 在丢包时返回错误，`handleOpen` 第一次丢包就 `return`，剩下的包全不发——那模拟的就不是"网络丢包"而是"连接断开"，实验结果会天差地别。**所以 `return nil` 不是偷懒，是正确性要求。**

顺带：被丢的不只是数据分片，**`ERR` 回复也走 `Send`**。所以 `ERR file-not-found` 也可能被丢掉，客户端只能等到超时，最后看到 **504 而不是 404**——丢包会让"文件不存在"伪装成"服务器超时"。

## 4.4 两个方向，后果完全不对称

| | 丢的是 | 随文件大小恶化？ | 10% + 4MB 的结果 |
|---|---|---|---|
| **send-loss** | 出站的**数据分片** | **是，线性** | $\mathbb{E}[\text{缺块}] = 0.1 \times 65536 = 6553$，大概率彻底失败 |
| **recv-loss** | 入站的**命令** | 否 | 失败率 $p^5 = 10^{-5}$，几乎总是成功 |

**为什么 recv-loss 这么温和**：它只影响入站命令，不产生任何缺块。如果 `OPEN` 侥幸通过（概率 $1-p$），服务端就会把整个文件**完整地**发出来。结果是二元的：要么一次成功，要么等 2 秒重发。5 次全失败的概率是 $p^5$，**而且与文件大小完全无关**。

**同样的 10%，两者的失败率相差十几个数量级。**

核心洞察：**丢包的影响不取决于丢包率，而取决于被丢的是什么。**丢一个控制消息（OPEN）代价是重来一次；丢一个数据分片代价本该很小，但在没有拥塞控制的重传机制下被放大了几个数量级。

**这个不对称只能从读代码得出**——纯跑实验看到数据后，你只会疑惑为什么两个看似对称的参数表现差这么多。

## 4.5 超时暴露它

服务端不知道也不告诉客户端，所以客户端只能**自己推断**：

1. 收到第一个包就知道总块数（头部带 `NUM_CHUNKS`）
2. 读取直到 2 秒没新包，判定"发完了"
3. **对照 1 到 N 点名，找出哪些 ID 没出现**
4. 对每个缺失 ID 发 `RETY`
5. 最多 5 轮，还缺就 `ErrIncomplete`

**超时是唯一的信号。**丢包静默，客户端无法区分"包还在路上"和"包丢了"，只能等够久就认定丢了。所以 `readTimeout = 2s` 很关键：太短会误判，太长会浪费时间。

副作用：**零丢包时每次下载也至少 2 秒**，因为 `readChunks` 要等够静默才返回，收齐了也不会提前结束。

## 4.6 完整链路

```
服务端                              客户端
  │
  │ handleOpen: 发 65536 个包
  │   ├─ 包 1    ──────────────────> 收到，存进 map
  │   ├─ 包 2    ──X 被 ShouldDrop 丢弃（Send 返回 nil）
  │   ├─ 包 3    ──────────────────> 收到
  │   └─ ...
  │                                     │
  │                                 等 2 秒没新包了
  │                                 点名：ID 2 没出现！
  │                                     │
  │ <────── "RETY a.txt 2" ─────────────┘
  │   ├─ 可能被 recvLoss 丢掉 → 服务端毫不知情
  │   ├─ 可能队列满被丢弃 → 记 "Overloaded"
  │   └─ 或者到达 → 重新拉整个 4MB → 只发出 64 字节
  │
  └─ 最多来回 5 轮，还缺 → ErrIncomplete → 网关 504
```

**一句话：`ShouldDrop` 制造它 → `return nil` 隐藏它 → 超时暴露它 → `RETY` 修补它 → 504 报告它。**

三个实验测的就是这条链路在不同参数下哪一环先断。

---

# 第五部分：实验

## 实验一：丢包率与文件大小如何共同决定成功率

### 研究问题

在应用层重传机制存在的前提下，**丢包率**和**文件大小**如何共同决定下载成功率？

### 两个互相矛盾的假设（来自代码分析）

**假设 A（纯概率模型）**：每个分片独立丢失。客户端有 1 次 OPEN + 5 轮 RETY，单个分片最终仍丢失的概率是 $p^6$，整个文件成功的概率是

$$P_A = (1-p^6)^N, \quad N = \lceil \text{文件大小} / 64 \rceil$$

按此公式，即使 $p = 5\%$、$N = 65536$，成功率仍有 99.9%。**重传在数学上是够的。**

**假设 B（考虑后端队列）**：客户端把一轮所有缺失分片的 RETY **一次性齐发**（`udp-client.go` 的重试循环），而后端只有 `workers × 4 = 32` 格队列 + 8 个 worker。队列满时 `Serve` 用非阻塞 `select` 直接丢弃（日志 `Overloaded: dropped incoming datagram`）。

- 每轮能被接收的 RETY ≈ 队列 + worker + 齐发期间 worker 顺手处理掉的 ≈ $C$（$C \geq 40$）
- 每轮结束要等 2 s 静默，队列会清空，所以每轮都能再收 ≈ $C$ 个
- 5 轮总共最多补回 ≈ $5C$ 个分片

临界条件：

$$p \cdot N \lesssim 5C \quad\Rightarrow\quad p_{\text{crit}} \approx \frac{5C}{N}$$

**临界丢包率与分片数成反比。**

### 第三个丢包来源：内核 socket 缓冲区

服务端处理 OPEN 时一口气发出全部分片，没有任何限速。客户端读得慢于这个速度时，内核 UDP 接收缓冲区（macOS 默认 `net.inet.udp.recvspace = 786896`）溢出，**服务端和客户端日志都看不到**。所以每次运行前后各读一次 `netstat -s -p udp` 的 `dropped due to full socket buffers`。

三类丢弃都要分开计数：**模拟丢包 / 队列满（Overloaded）/ 内核缓冲区满**。

### 方法

在本机跑后端（`-dir=` 本地目录模式，零 AWS 成本），客户端直连后端（不经过网关，排除信号量和排队超时的干扰），请求串行发出（并发 = 1）。

| 固定           | 值                                                  |
| -------------- | --------------------------------------------------- |
| recv-loss      | 0（只变出站丢包，隔离变量）                         |
| 客户端重试参数 | 默认：5 次 OPEN、5 轮 RETY、2 s 超时                |
| 文件内容       | `os.urandom` 随机字节（二进制，含空格也能正确解析） |

| 变化              | 值                                                           |
| ----------------- | ------------------------------------------------------------ |
| 文件大小          | 4 KB / 64 KB / 512 KB / 4 MB（N = 64 / 1024 / 8192 / 65536） |
| send-loss         | 0% / 1% / 5% / 10%                                           |
| workers（干预组） | 2 / 8 / 32（队列 = 4 × workers）                             |

主网格每格重复 10 次，干预组每格 5 次。不设随机种子：`loss.IntN` 用的是 `math/rand/v2` 的全局随机源（启动时随机播种），8 个 worker 并发本身也不确定，用重复次数代替。

**测量**（脚本 [experiment1/run_exp1.py](experiment1/run_exp1.py)，每次下载一行 CSV）：

- 成功与否（下载结果和源文件逐字节比对）、耗时、失败类型（ErrNoData / ErrIncomplete）
- **每轮 RETY 前的缺块数**：直接解析客户端 stderr 里的 `Missing chunks [...], retrying`，相邻两轮之差就是这一轮实际补回的分片数 → 直接测出有效容量 $C$，不用改服务代码
- 后端日志：模拟丢包数、Overloaded 丢弃数、处理的 OPEN / RETY 数
- 内核丢包数（netstat 差值）

**没有改服务的任何代码**，所有测量都来自现有日志和客户端输出。

### 预测（$C \approx 40$，即 $5C \approx 200$）

括号里是 OPEN 之后预计缺的块数 $pN$：

|                  | 0%  | 1%      | 5%      | 10%     |
| ---------------- | --- | ------- | ------- | ------- |
| 4 KB（N=64）     | ✓   | ✓ (0.6) | ✓ (3)   | ✓ (6)   |
| 64 KB（N=1024）  | ✓   | ✓ (10)  | ✓ (51)  | ✓ (102) |
| 512 KB（N=8192） | ✓   | ✓ (82)  | ✗ (410) | ✗ (819) |
| 4 MB（N=65536）  | ?   | ✗ (655) | ✗       | ✗       |

假设 A 预测全部 ✓（最差的 4 MB / 10% 也有 $(1-10^{-6})^{65536} \approx 94\%$）。

**干预（决定性检验）**：只改 `WORKERS`。假设 B 成立的话，拐点应该跟着队列容量移动——workers = 32 时容量约 ×4，512 KB / 5% 应该从失败变成功；workers = 2 时应该更早失败。**假设 A 预测 workers 对成功率没有影响**。

### 判定标准

- 结果接近假设 A（大面积成功）→ 队列不是瓶颈
- 出现沿 $pN \approx 5C$ 的对角线拐点，且失败时 Overloaded 计数大量出现 → 假设 B 成立
- 改 workers 后拐点移动 → 因果成立，不只是相关

### 试跑结果（512 KB / 5%，2 次）

| 次  | 每轮缺块数                 | 最终缺 | 发出 RETY | 处理 RETY | Overloaded | 内核丢包 |
| --- | -------------------------- | ------ | --------- | --------- | ---------- | -------- |
| 1   | 442 → 344 → 239 → 148 → 79 | 39     | 1252      | 422       | 830        | 0        |
| 2   | 380 → 253 → 153 → 83 → 41  | 1      | 910       | 399       | 511        | 0        |

- 两次都失败（ErrIncomplete），耗时约 12.3 s（OPEN 2 s + 5 轮 × 2 s）
- 账目完全对得上：**发出的 RETY = 处理的 + Overloaded 丢弃的**（1252 = 422 + 830），内核丢包为 0 → 失败完全来自后端应用队列溢出
- 每轮实际补回约 85–105 块，比 40 大：本机读文件很快，齐发期间 worker 已经处理掉不少。**这正是 $C$ 要实测、不能直接套 32 的原因**
- 第 2 次最后只差 1 块：512 KB / 5% 正好卡在临界线上

另外，**零丢包时每次下载也至少 2 s**（64 KB 实测 2.03 s）：`readChunks` 要等 2 s 静默才返回，收齐了也不会提前结束。

### 结果

共 250 次下载：主网格 16 格 × 10 次（workers = 8），干预组 18 格 × 5 次（workers = 2 / 32）。原始数据 [results/grid.csv](experiment1/results/grid.csv)、[results/workers.csv](experiment1/results/workers.csv)，逐格汇总 [results/summary.md](experiment1/results/summary.md)，图由 [analyze_exp1.py](experiment1/analyze_exp1.py) 生成。

#### 1. 主网格：拐点沿对角线分布（workers = 8）

![成功率热力图](experiment1/figures/fig1_success_heatmap.png)

|                  | 0%    | 1%       | 5%       | 10%      |
| ---------------- | ----- | -------- | -------- | -------- |
| 4 KB（N=64）     | 10/10 | 10/10    | 10/10    | 10/10    |
| 64 KB（N=1024）  | 10/10 | 10/10    | 10/10    | 10/10    |
| 512 KB（N=8192） | 10/10 | 10/10    | **1/10** | **0/10** |
| 4 MB（N=65536）  | 10/10 | **0/10** | **0/10** | **0/10** |

- **假设 A 被否定**：它对每一格的预测都 ≥ 93.7%（多数 > 99.9%），实测有 4 格是 0/10。
- **假设 B 成立**：成功与失败的分界落在 $pN$ ≈ 100–400 之间（82 全成功，410 只成功 1 次，655 全失败），与修正后的 $5C \approx 200$ 量级一致。
- 和预测表逐格对比：16 格全部符合，唯一的 "?"（4 MB / 0%）实测是 ✓。

#### 2. 干预：只改 workers，拐点跟着移动

![成功率 vs 预计缺块数](experiment1/figures/fig2_success_vs_pN.png)

| 格子         | $pN$ | workers = 2 | workers = 8 | workers = 32 |
| ------------ | ---- | ----------- | ----------- | ------------ |
| 64 KB / 5%   | 51   | 4/5         | 10/10       | 5/5          |
| 64 KB / 10%  | 102  | **0/5**     | 10/10       | 5/5          |
| 512 KB / 1%  | 82   | **0/5**     | 10/10       | 5/5          |
| 512 KB / 5%  | 410  | 0/5         | **1/10**    | **5/5**      |
| 512 KB / 10% | 819  | 0/5         | 0/10        | **5/5**      |
| 4 MB / 1%    | 655  | 0/5         | 0/10        | **5/5**      |
| 4 MB / 5%    | 3277 | 0/5         | 0/10        | 0/5          |

- 拐点位置：workers = 2 时约在 $pN$ 50–80，workers = 8 时约 100–400，workers = 32 时约 800–3300。**队列每扩大 4 倍，能扛住的缺块数也扩大约 4 倍**——剂量-反应关系。
- 丢包率、文件大小、客户端代码都没变，只改了后端队列深度，成功率就从 0/5 变成 5/5（或反过来）。假设 A 里根本没有 workers 这个变量，它解释不了这个结果。**这是因果证据，不只是相关。**

#### 3. 机制：每轮补回的是固定数量，不是固定比例

![每轮缺块数](experiment1/figures/fig3_missing_per_round.png)

- 假设 A 下每轮剩下 $p$ 比例的缺块，是**几何衰减**：400 → 20 → 1 → 0，一轮就基本补齐。
- 实测是**近似线性下降**：10 次平均 397 → 276 → 177 → 104 → 49 → 9，每轮只补回约 100 块，5 轮用完还差一点。这就是"每轮容量 $C$"的直接画像。
- **账目逐次对得上**（250 次全部核对，0 次不符）：每次下载，后端日志里"处理的 RETY + Overloaded 丢弃数" = 客户端发出的 RETY 总数。例如 4 MB / 1%（workers = 8）平均发出 2,714 个 RETY，其中 2,425 个（89%）在入队时就被丢掉。
- **内核缓冲区不是原因**：250 次里只有一格（512 KB / 5%）出现过内核丢包，10 次合计 16 个，相对于几百个 Overloaded 可以忽略。

#### 4. 意外发现：$C$ 不是常数

饱和轮次里每轮实际补回的块数（workers = 8）：

| 格子         | 一轮齐发的 RETY | 每轮补回 $C$ |
| ------------ | --------------- | ------------ |
| 4 MB / 1%    | ~650            | 57           |
| 512 KB / 5%  | ~400            | 107          |
| 512 KB / 10% | ~800            | 166          |
| 4 MB / 5%    | ~3,300          | 167          |
| 4 MB / 10%   | ~6,500          | 275          |

$C \approx$ 队列 + worker + 处理速率 × 齐发时长，所以：

- **文件越大，$C$ 越小**（同样约 650 个 RETY，4 MB 只补回 57，512 KB 能补回一百多）：后端处理每个 RETY 都要把**整个文件**重读、重切块，4 MB 文件每个 RETY 更慢，齐发期间 worker 顺手消化的就少。**这直接连到实验二的"重传放大"。**
- **齐发越多，$C$ 越大**：几千个 RETY 发出去要花更久，worker 有更多时间处理。但缺块数涨得更快，所以还是失败。

#### 5. 延迟

- 成功的下载耗时 ≈ 2 s ×（1 + 用掉的重试轮数）+ 传输时间：0% 时 2.0 s（4 MB 为 3.1 s），64 KB / 10% 为 8.1 s。
- 失败的下载耗时 12–20 s（1 轮 OPEN + 5 轮 RETY，每轮至少 2 s 静默）。经过网关时这些都会变成 504，但还在 ALB 60 s 空闲超时以内。

### 结论（一句话版）

> 服务实现了重传，按概率模型足以应对 10% 丢包；但实测 4 MB 文件在 1% 丢包下就 0/10。原因不是丢包本身，而是**重传没有流控**：客户端一次齐发数千个 RETY，后端 32 格队列每轮只能接住约 100 个，其余静默丢弃。把队列扩大 4 倍，同一格就从 0/10 变成 5/5。

### 局限

- 本机回环网络，没有真实 RTT，后端从本地磁盘读文件。AWS 上每个 RETY 都是一次完整的 S3 GET，处理更慢，$C$ 预计更小、拐点更早——下一步在 AWS 上通过网关复测对角线附近 4–5 格。
- 只变了 send-loss；recv-loss 丢的是 RETY 本身，作用和队列丢弃类似，未单独测。
- 干预组每格 5 次，主网格 10 次；结论依赖的是 0/5 ↔ 5/5 这种整格翻转，不是边缘差异。

---

## 实验二：RETY 的资源放大

### 研究问题

一次重传在后端引发多少工作量？

### 立论基础（代码层面）

`handleOpen` 和 `handleRetry` 的前三步完全一样：

```go
file_data, err := source.Fetch(filename)   // 从 S3 拉整个文件
tcp_packs := tcpdata.ChunkBytes(file_data) // 切成 N 块
tcpdata.ReformatToUDPPacket(tcp_packs)     // 全部转成数据报
```

区别只在最后：`handleOpen` 发全部，`handleRetry` 只发第 `id-1` 个。

**所以为了发出 64 字节，后端重做了全部准备工作。**对 4 MB 文件，读放大是 65536 倍。

### 测量方式：不改代码，复用实验一的数据

原计划包一层 `CountingSource` 统计 `Fetch` 调用次数。实际做法更省：`handleOpen` 和 `handleRetry` 开头**各调用一次** `source.Fetch`（[server.go:128](https://github.com/dnunez02/file-transfer-playservice/blob/eeeda847d5cb5fc2e9d7476f270ccae42194efc1/transfer-server/protocol/server.go#L128)、[:150](https://github.com/dnunez02/file-transfer-playservice/blob/eeeda847d5cb5fc2e9d7476f270ccae42194efc1/transfer-server/protocol/server.go#L150)），所以后端日志里 "Processing OPEN" + "Processing RETY" 的行数 = 读整个文件的次数，**一一对应，和包装器测的是同一个量**。

实验一的 CSV 已经按每次下载记下了这两个数，不用再跑，也不用改服务——交作业时少一份"服务修改说明"，评分者也更容易相信一个没动过的服务。

### 结果

脚本 [experiment2/analyze_exp2.py](experiment2/analyze_exp2.py)，全表 [experiment2/results/amplification.md](experiment2/results/amplification.md)。

> **口径说明**：这里统计的是**后端实际处理**的请求数。客户端发出、但在入队时就被丢弃的 RETY 从来没走到 `Fetch`，不在其中。所以"读文件次数"是后端真实付出的代价，**不是客户端需求的全貌**——如果队列不丢，代价只会更高。
>
> 这让两个实验的关系很清楚：**实验一测的是被丢掉的那部分，实验二测的是没被丢掉的那部分的代价。**两者加起来才是完整图景（例：4 MB / 1% / w8，客户端发出 2,714 个 RETY = 后端处理 289 个 + 队列丢弃 2,425 个）。

![有效交付率](experiment2/figures/fig4_goodput_ratio.png)

（空心点 = 整格失败、交付为 0，在对数坐标上画不出来，放在底部灰带里。）

| 格子                | 次数 n | 成功  | 客户端发出 RETY | 后端处理 RETY | 读文件次数 | 每次下载读取 | 每次下载交付 | 有效交付率 |
| ------------------- | ------ | ----- | --------------- | ------------- | ---------- | ------------ | ------------ | ---------- |
| 4 KB / 1% / w8      | 10     | 10/10 | 1               | 1             | 2          | 7 KB         | 4 KB         | 59%        |
| 64 KB / 1% / w8     | 10     | 10/10 | 11              | 11            | 12         | 786 KB       | 66 KB        | 8.3%       |
| 512 KB / 1% / w8    | 10     | 10/10 | 120             | 81            | 82         | 43 MB        | 524 KB       | 1.2%       |
| 4 MB / 1% / w8      | 10     | 0/10  | 2,714           | 289           | 290        | **1.2 GB**   | **0**        | **0**      |
| 4 MB / 1% / w32     | **5**  | 5/5   | 1,289           | 676           | 677        | **2.8 GB**   | 4.2 MB       | **0.15%**  |
| 4 MB / 10% / w32    | **5**  | 0/5   | 24,365          | 4,113         | 4,114      | 17 GB        | 0            | 0          |

（每次下载的读取/交付取该格平均；w32、w2 是实验一的干预组，按设计每格 5 次，主网格 10 次。）

**1. 一次 RETY 就让效率减半。** 4 KB / 1% 平均只重传 1 块，有效交付率就从 100% 掉到 59%——为了补 64 字节，又读了一遍 4 KB。之后每多一个 RETY 就多读一整个文件，所以有效交付率 ≈ 1 /（1 + 处理的 RETY 数），在图上是一条斜率 −1 的直线，从 59% 一路降到 0.1%。

**2. "加 worker 不是修复，只是付得起代价"。** 这是实验二的核心论点：

|      | 交付   | 读取   | 有效交付率 |
| ---- | ------ | ------ | ---------- |
| w8   | 0 MB   | 1.2 GB | 0          |
| w32  | 4 MB   | 2.8 GB | 0.15%      |

代价翻了一倍多，换来的是从"完全失败"变成"成功但极度浪费"。实验一里 w32 把 4 MB / 1% 从 0/10 救到 5/5，靠的是让后端处理更多 RETY，**而每处理一个都要再读 4 MB**。

**3. 失败也要付全价。** 4 MB / 10% / w32 每次下载读了 17 GB，什么也没交付。失败的下载比成功的更贵，因为它会把 5 轮重试全部用完。

**4. 对照：如果服务端缓存了切好的分片**，每个 RETY 只需要发 1 块（64 B），4 MB / 1% / w32 的读取量就是 4.19 MB + 676 × 64 B ≈ 4.24 MB，有效交付率约 **99%**，而不是 0.15%——**差了约 660 倍**。（这是按现有处理次数算的，不是实测；缓存还会让每个 RETY 更快、$C$ 更大，实验一的拐点也会右移。）

### 局限与 AWS 验证计划

- 本机从本地磁盘读，而且操作系统有页缓存，重读几乎不花时间，所以本地这些 GB 级的读取"感觉不到"。在 AWS 上每次 `Fetch` 都是一次完整的 S3 GET，会实打实地花时间、带宽和请求费。
- **可证伪的预测**：S3 读取更慢 → 每个 RETY 处理更慢 → 每轮补回的 $C$ 更小 → 实验一的拐点在 AWS 上**提前**（同一格成功率更低）。
- **两个独立来源互相印证**：AWS 上同样从 CloudWatch Logs 数 "Processing OPEN/RETY" 行；另外看 S3 的 CloudWatch 请求指标 `GetRequests`，两者应该吻合。注意 `GetRequests` 默认不开，要先给 bucket 配一个 request metrics 过滤器（约 15 分钟后才有数据），Learner Lab 是否允许配置要先试。

---

## 实验三：两层扩缩容的指标盲区

### 研究问题

后端按 CPU 扩容，能否感知到真实的过载？

### 立论基础：三条代码证据

**① 过载时是静默丢弃，不消耗 CPU**

```go
select {
case jobs <- job{...}:
default:
    printDebugMessage("Overloaded: dropped incoming datagram")
}
```

被丢弃的请求不进队列、不被处理、**不消耗 CPU**。所以存在一个反直觉的可能：**后端越过载，CPU 可能越低，扩容信号反而越弱。**

**② 后端只有 CPU 指标，而且原因是结构性的**

`autoscaling.tf` 的注释直接说明：NLB 没有按目标统计的请求指标，所以只能按 CPU 扩容。而根因是 FTP_6650 是自定义协议，**没有任何标准七层负载均衡器认识它**。

**③ 扩容调的不是瓶颈参数**

`scalable_dimension = "ecs:service:DesiredCount"` —— 扩容只能增加**任务数**。而实验一证明瓶颈是**单实例的队列深度**（`workers × 4`），加再多实例，每个实例还是 32 格。

另外注意 `min/max = 2/4`，**扩容空间只有 2 格**，很快就会撞到天花板。

### 测量计划

用 Locust 逐步加压，同时观察四条曲线：

- ALB 的 `RequestCountPerTarget`（网关扩容依据）
- 后端 ECS 的 CPU 利用率（后端扩容依据）
- 两层各自的任务数变化
- `Overloaded` 日志的频率（**真实过载程度**）

**关键看点**：`Overloaded` 日志飙升的时刻，后端 CPU 在做什么？如果 CPU 没有同步上升，就坐实了盲区。

**状态码分布佐证**：503 = 网关饱和，504 = 后端传输失败，两者比例随压力的变化能讲清楚瓶颈在哪一层。

**操作约束**：扩容冷却 60 s、缩容 120 s，加上 CloudWatch 上报延迟，**每个压力阶段至少跑 5 分钟**，否则什么都看不到。

### 降级方案

实验三是三个里唯一必须在 AWS 上跑的，也最贵、最容易出意外。如果跑不通，上面三条代码证据加实验一的数据已经构成完整论证，只是缺实测曲线——**两个实测加一个有依据的推理，比三个半成品好**。

### 预期结论

> 这个系统的真实瓶颈（单实例队列深度），恰好是它的自动扩缩容最看不见的那个：扩容调不到这个参数，而依据的 CPU 指标对"队列溢出"这种失效模式天然不敏感。**这不是配置失误，是协议选择带来的结构性后果。**

---

# 第六部分：修复方向

## 6.1 两处问题，不是一处

| | 问题 | 位置 | 导致 |
|---|---|---|---|
| **A** | 补发请求齐发，没有任何流控 | **客户端** | 队列被打爆，89% 的请求被丢 |
| **B** | 每个补发重读整个文件 | **后端** | 处理一个请求的成本放大 65536 倍 |

实验一测的是 A，实验二测的是 B。**A 是因，B 是果的放大器。**

## 6.2 为什么限流是主要修复

如果客户端限速发送——比如一次只发不超过队列容量的 RETY，等回来了再发下一批：

- 队列不会被打爆 → **A 问题直接消失**
- 后端能从容处理每一个请求 → 不需要客户端重复发同一个请求
- 总的 RETY 数量大幅下降 → **B 的总代价也跟着下降**

**一个修法同时缓解了两个问题。**

数据支持这个判断。4 MB / 1% 真正缺失的块只有约 **655** 个，但客户端发了 **2,714** 个请求——因为第一轮发的绝大部分被丢弃，第二轮又得重发，五轮累计下来**绝大多数是在重复请求同一批块**。如果第一轮就能被完整处理，655 个请求就够了。

## 6.3 四种修法对比

假设 4 MB / 1%，需要补 655 块：

| 方案 | 请求数 | 后端读取 | 说明 |
|---|---|---|---|
| 现状（w32） | 1,289 | 2.8 GB | — |
| **只加缓存** | 1,289 | **4 MB** | 请求数没变，但每个变便宜了 |
| **只加流控** | **~655** | 2.7 GB | 请求数减半，但每个还是很贵 |
| **两个都加** | ~655 | **4 MB** | — |

有意思的是：加缓存在"读取量"上效果立竿见影，加流控在"请求数"上效果更好且**治本**。

**但只加缓存是不够的**：即使每个 RETY 变得很便宜，齐发 655 个请求照样会打爆 32 格的队列，丢弃→重发→还是齐发，**拥塞依然存在**，只是每次拥塞的成本低了。

> **加缓存是让系统"撑得住"，加流控是让系统"不犯病"。**

## 6.4 推荐顺序

**1. RETY 限速 / 分批**（治本，最重要）

客户端每轮只发不超过队列容量的 RETY，或发完等一会再发下一批。这就是 TCP 的**滑动窗口**。

**2. 指数退避 + 抖动**

重试间隔 $2^k \times \text{base} \times \text{random}$。`random` 还能防止多个客户端同步重试撞在一起。AWS 自己的 SDK 全都这么做。

**3. 批量 RETY**（一招解决两个问题）

协议从 `RETY f 3` 改成 `RETY f 3,7,19,...`，一条消息带多个缺失 ID，一次 `Fetch` 发多块。

- 请求数从 655 降到几个（受数据报大小限制）
- 读取次数从 677 降到几次
- **后端依然无状态**，不需要锁，不需要额外内存

这个方案改动比加缓存小，却同时解决了限流和放大。

**4. 队满时回 `ERR busy`** 而不是静默丢弃，让客户端知道该退避。顺带也解决了实验三的可观测性问题——至少失败是可见的。

**5. 服务端缓存切好的分片**（有效，但有代价）

消除 65536 倍放大。但要注意三个新问题：

- **需要锁**：Go 的 map 不是并发安全的，8 个 worker 同时写会 panic。这是整个服务**第一个真正需要锁的地方**。
- **内存压力**：4 MB 文件切成 65536 个包，每个带包头，内存会膨胀。
- **缓存只在单机有效**：客户端的 `redial` 会换到另一台后端，那台没有缓存，照样要重读。而 NLB 换了源端口就会重新分配。

**知道一个方案的代价，比知道方案本身更能说明理解深度。**

## 6.5 一句话收尾

> 这个服务在应用层重新实现了 TCP 的重传，但**只实现了重传，没有实现拥塞控制**。1986 年 NSFNET 的拥塞崩溃（吞吐量从 32 kbps 跌到 40 bps）就是这么发生的，Van Jacobson 为此发明了 TCP 拥塞控制。这个服务完整地复现了那个失效模式——**它证明了为什么"重传"和"流控"必须成对出现**。

---

# 附录：术语表

| 术语 | 含义 |
|---|---|
| **Goodput / Throughput** | 有效吞吐 / 总吞吐。前者是最终对用户有用的字节，后者是链路上流动的全部字节。这个服务的比值在高丢包下低到 0.15% |
| **Retry amplification** | 重试放大。一次客户端重试在后端引发的工作量倍数，这里是 65536 倍 |
| **Head-of-line blocking** | 队头阻塞。文件必须全部凑齐才能交付，一个块缺失就拖住整个响应。这是 HTTP/2 转向 QUIC 的主要动机之一 |
| **Tail latency** | 尾延迟。这个系统的延迟分布是**双峰**的（成功快、失败固定 12–20 秒），平均值毫无意义，要报 p95/p99 或画直方图 |
| **Bufferbloat** | 缓冲膨胀。加大队列能减少丢包，但排队延迟可能超过客户端超时——包送到了，客户端已经走了。所以"调大队列"未必是解法 |
| **Congestion collapse** | 拥塞崩溃。重传填满链路 → 更多丢包 → 更多重传。1986 年 NSFNET 的经典事故 |
| **Draining** | 排空。实例收到 SIGTERM 后先让健康检查返回 503，等手头的活干完再退出 |
| **Dose-response** | 剂量-反应关系。队列扩大 4 倍，能扛住的缺块数也扩大约 4 倍——这是因果证据而非相关 |
