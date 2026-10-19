怎么跑
bash
go mod tidy # 生成 go.sum，并补全间接依赖
ENABLE_FAULT_INJECTION=true go run product-service.go
./test-endpoints.sh # 另开一个终端运行

Docker 版本：

bash
docker build --platform linux/amd64 -t product-service .
docker run -p 8080:8080 -e ENABLE_FAULT_INJECTION=true product-service
./test-endpoints.sh

## 一、主讲稿（2–3 分钟）

讲的时候打开 Swagger Editor，一边讲一边指。顺序是**先全局、再接口、再数据结构、最后点评规范本身**。

**1. 开场：先给全局框架**

> Product 部分是商品服务的契约，包含两个接口和两个数据结构。接口是 `GET /products/{productId}`，用来查询商品；以及 `POST /products/{productId}/details`，用来添加或更新商品详情。数据结构是 `Product`，即商品的数据模型；以及 `Error`，即所有错误响应的统一格式。这就是 contract-first 开发：规范规定了客户端能发什么、会收到什么，服务端必须严格遵守。

先给框架的好处是，面试官一开始就知道你要讲什么，后面不容易被打断。

**2. GET 接口**

> GET 接口有一个路径参数 `productId`，规范要求它必填、是 int32 整数、最小值为 1，所以合法范围是 1 到大约 21 亿。
>
> 它定义了三个响应。**200** 表示找到了商品，响应体是 `Product` 对象。**404** 表示这个 ID 对应的商品不存在，响应体是 `Error`。**500** 表示服务器内部出错，响应体也是 `Error`。
>
> 值得注意的是 GET 没有定义 400。所以当有人请求 `/products/abc` 或 `/products/0` 时，我返回的是 404 而不是 400。理由是：一个永远不可能合法的 ID 不可能对应任何商品，同时这样也不会返回契约之外的状态码。

**3. POST 接口**

> POST 接口有同样的路径参数，另外有一个必填的 JSON 请求体，结构同样是 `Product`。
>
> 它定义了四个响应。**204 No Content** 表示成功，详情已保存，没有响应体。**400** 表示输入不合法，包括路径 ID 不合法、JSON 格式错误、缺少字段、类型不对、数值或长度超出范围。**404** 表示商品不存在。**500** 表示服务器错误。
>
> 这里有个需要解读的地方：描述写的是 "add or update"，但同时又列了 404。如果 POST 遇到不存在的商品就直接创建，404 就永远不会出现。所以我的理解是，这个接口针对的是**已经在商品目录中的商品**，给它添加或更新详情。商品不存在就返回 404。为了让目录里有数据，服务启动时会预置一批商品。

**4. Product schema**

> Product 有 6 个字段，全部是 required：
>
> - `product_id`：int32，≥ 1，商品唯一标识
> - `sku`：字符串，长度 1–100，库存单位编码
> - `manufacturer`：字符串，长度 1–200，制造商名称
> - `category_id`：int32，≥ 1，商品类别
> - `weight`：int32，≥ 0，单位是克
> - `some_other_id`：int32，≥ 1，额外的标识符
>
> 有两个细节。第一，`weight` 是唯一允许为 0 的字段，所以实现时必须区分"字段没传"和"传了 0"，我用指针字段来做这个区分。第二，每个字段下面的 `example` 只是示例值，用来生成文档，不是校验规则。

**5. Error schema**

> Error 有三个字段：`error` 是给程序读的错误码，比如 `INVALID_INPUT`；`message` 是给人读的说明；这两个是必填的。`details` 是可选的补充信息，比如具体哪个字段出了什么问题。所有 4xx 和 5xx 响应都用这个格式，客户端只需要写一套错误处理逻辑。

**6. 收尾：点评规范本身**

这部分是加分项，体现你不只是照着做，还会思考：

> 我也注意到规范里有几处不太完整的地方。第一，规范声明了 API Key 和 JWT 认证，但没有任何接口定义 401，这次作业也不要求认证，所以我没实现。第二，`sku` 的描述说它是唯一的，但没有定义冲突时返回什么，比如 409。第三，路径 ID 和请求体里的 `product_id` 是重复的，规范没说两者不一致怎么办，我选择返回 400。真实工作中，这些问题我会去和写规范的人确认，而不是自己猜。

最后一句很重要，它告诉面试官你知道"契约有歧义时该怎么办"。

## 二、可能的追问和参考答案

**Q1：200 和 204 有什么区别？POST 为什么不用 201？**

200 表示成功并且有响应体；204 表示成功但没有响应体，客户端不需要解析任何内容。201 Created 用于在一个**新的 URI** 上创建了资源，通常还会带一个 `Location` 头指向新资源。而这个 POST 是在已有商品上添加或更新详情，没有产生新的资源地址，所以 204 更合适。

**Q2：400 和 404 的边界在哪？比如 POST 一个不存在的 ID，同时 body 也不合法，返回哪个？**

我的处理顺序是先校验输入，再查存储。也就是说先返回 400。理由是：请求本身不合法时，服务器没有必要去查数据；而且校验不涉及共享状态，不用加锁，成本更低。顺序不同的实现也都说得通，关键是要固定下来、写进文档。

**Q3：4xx 和 5xx 的本质区别？**

4xx 是**客户端的错**，请求本身有问题，原样重试也不会成功，客户端应该修改请求。5xx 是**服务端的错**，请求可能是对的，稍后重试也许能成功。这个区别对监控很重要：Part V 统计错误率时，5xx 升高说明服务出了问题，4xx 升高可能只是某个客户端在乱发请求。

**Q4：GET 传 `abc` 为什么不返回 400？这不是更准确吗？**

从语义上说 400 确实更准确，我承认这是个取舍。但契约里没有为 GET 定义 400，客户端就不会去处理它。返回契约外的状态码等于破坏了契约。在规范不改的前提下，404 是最合理的选择。如果能改规范，我会建议给 GET 加上 400。

**Q5：`int32` 和 `minimum` 在你代码里是怎么体现的？**

路径参数用 `strconv.ParseInt(raw, 10, 32)` 解析，超出 int32 范围会直接报错；然后检查 `id < 1`。请求体里的字段在 Go 结构体中定义为 `*int32`，JSON 解码时如果值是小数、字符串或超出 int32 范围，解码直接失败，返回 400。

**Q6：如果请求体里多了一个规范没定义的字段，比如 `"color": "red"`，你怎么处理？**

我选择忽略它。OpenAPI 的 `additionalProperties` 默认为 true，也就是说规范没有禁止额外字段。忽略未知字段也有利于向前兼容：客户端升级后多发了字段，旧版服务端不会因此报错。如果需要严格模式，可以用 `Decoder.DisallowUnknownFields()`。

**Q7：如果 body 里某个字段传了 `null` 呢？**

当作缺失处理，返回 400。规范没有把任何字段标为 `nullable`，而且所有字段都是 required。

**Q8：这个 POST 是幂等的吗？更适合用 PUT 吗？**

是幂等的：同样的请求发多次，结果都一样，都是那个商品的详情被设为同样的值。按 REST 语义，幂等的整体替换通常用 PUT。不过规范定的是 POST，我按契约实现。如果客户端因为网络超时重试，这个接口因为幂等所以是安全的，这是个好性质。

**Q9：500 你是怎么触发的？**

正常逻辑下几乎不会出 500。我加了一个故障注入开关：环境变量打开后，请求带上特定 header 会主动 panic，被 recovery 中间件捕获后按 Error 格式返回 500。这个开关默认关闭。这样做的好处是，测试的是真实的错误处理路径，而不是为了测试专门写一段假代码。

**Q10：这份规范还缺什么？**

可以说这几点：没有列出商品的接口，也就没有分页；没有真正的创建接口；没有删除；认证声明了但没有 401 和 403；`sku` 唯一性没有对应的 409；没有限流相关的 429；也没有 503 来表示服务暂时不可用。

## 三、加分点和注意事项

1. **把规范和代码对上**：讲到每条规则时，能说出代码里哪个函数在执行它。比如 `minimum: 1` 对应 `parseProductID`，`required` 和长度限制对应 `validateProduct`，Error schema 对应 `ErrorResponse` 结构体。这会让人觉得你真的理解自己的代码，而不是照抄。

2. **主动说出你的解读和取舍**：POST 的 404、GET 的非法 ID、ID 不一致这三处，规范都没有写清楚。主动讲出来，比等面试官问到再解释要好得多。

3. **用测试脚本收尾**：讲完可以直接跑一遍 `test-endpoints.sh`，每个响应码都 PASS，正好衔接面试的下一个问题"show how you triggered each response code"。

4. **控制时间**：主讲稿控制在 3 分钟以内，细节留给追问。不要一开始就把所有字段的所有规则都念一遍。

要不要我把主讲稿和追问答案转成英文口语版，方便你练习？
下面是英文口语版。句子刻意写得短一些，方便说出口；括号里的中文是讲的时候的提示，不用念。

## Part 1: Main Walkthrough (2–3 minutes)

**1. Opening（先给全局框架）**

> The Product section is the contract for our product service. It has two endpoints and two schemas.
>
> The endpoints are `GET /products/{productId}`, which retrieves a product, and `POST /products/{productId}/details`, which adds or updates a product's details.
>
> The schemas are `Product`, which is the data model, and `Error`, which is the format for every error response.
>
> This is contract-first development. The spec defines exactly what clients can send and what they get back, and my server has to match it precisely.

**2. GET endpoint**

> The GET endpoint takes one path parameter, `productId`. It's required, it's an int32, and the minimum is 1. So valid IDs go from 1 up to about 2.1 billion.
>
> It defines three responses.
> **200** means the product was found. The body is a `Product` object.
> **404** means there's no product with that ID. The body is an `Error` object.
> **500** means something went wrong on the server. That's also an `Error` body.
>
> One thing worth pointing out: GET has no 400. So if someone requests `/products/abc` or `/products/0`, I return 404, not 400. My reasoning is that an ID that can never be valid can never match a product. And this way I don't return a status code that isn't in the contract.

**3. POST endpoint**

> The POST endpoint has the same path parameter, plus a required JSON request body. The body is also a `Product` object.
>
> It defines four responses.
> **204 No Content** means success. The details were saved, and there's no response body.
> **400** means the input is invalid. That covers a bad path ID, malformed JSON, a missing field, a wrong type, or a value that's out of range.
> **404** means the product doesn't exist.
> **500** means a server error.
>
> There's one thing here I had to interpret. The description says "add or update," but the spec also lists 404. If POST just created any product that didn't exist, 404 could never happen. So my reading is that this endpoint adds details to a product that's **already in the catalog**. If the product isn't there, it returns 404. To make sure the catalog has data, the server seeds a set of products at startup.

**4. Product schema**

> The Product schema has six fields, and all of them are required.
>
> - `product_id`: int32, at least 1. The unique ID.
> - `sku`: a string, 1 to 100 characters. The stock keeping unit code.
> - `manufacturer`: a string, 1 to 200 characters.
> - `category_id`: int32, at least 1.
> - `weight`: int32, at least 0. It's in grams.
> - `some_other_id`: int32, at least 1.
>
> Two details here. First, `weight` is the only field that can be zero. So my code has to tell the difference between "the field is missing" and "the field is zero." I use pointer fields for that. Second, the `example` values in the spec are just for documentation. They're not validation rules.

**5. Error schema**

> The Error schema has three fields. `error` is a machine-readable code, like `INVALID_INPUT`. `message` is a human-readable explanation. Those two are required. `details` is optional, and it says exactly what went wrong, like which field failed.
>
> Every 4xx and 5xx response uses this format. So a client only needs one piece of error-handling code.

**6. Closing（点评规范，加分项）**

> I also noticed a few gaps in the spec.
>
> First, it declares API key and JWT authentication, but no endpoint lists a 401. Auth isn't part of this assignment, so I didn't implement it.
>
> Second, the description says `sku` is unique, but there's no response for a conflict, like a 409.
>
> Third, the product ID appears in both the path and the body, and the spec doesn't say what to do if they don't match. I return 400 in that case.
>
> In a real job, I'd check these with whoever owns the spec, instead of guessing.

## Part 2: Follow-up Questions

**Q1: What's the difference between 200 and 204? Why not 201 for the POST?**

> 200 means success with a response body. 204 means success with no body, so the client doesn't need to parse anything.
>
> 201 Created is for when you create a resource at a **new URI**, and you usually send a `Location` header pointing to it. This POST adds details to an existing product. There's no new resource address. So 204 fits better.

**Q2: If a POST has a nonexistent ID and an invalid body, which code do you return?**

> I validate the input first, then check the store. So that request gets a 400.
>
> The reasoning is that if the request itself is invalid, there's no point looking anything up. Also, validation doesn't touch shared state, so it doesn't need a lock. It's cheaper.
>
> The other order would also be defensible. The important thing is to pick one and document it.

**Q3: What's the core difference between 4xx and 5xx?**

> 4xx means the **client** made a mistake. Retrying the same request won't help; the client needs to fix it.
>
> 5xx means the **server** had a problem. The request might be fine, and a retry later could work.
>
> This matters a lot for monitoring. In Part V, when I track error rate, a spike in 5xx means my service is broken. A spike in 4xx might just mean one client is sending bad requests.

**Q4: Why not return 400 for `/products/abc`? Isn't that more accurate?**

> Honestly, yes. Semantically, 400 is more accurate. It's a trade-off.
>
> But the contract doesn't define 400 for GET, so clients won't be written to handle it. Returning a code outside the contract breaks the contract. Without changing the spec, 404 is the most reasonable choice. If I could change the spec, I'd suggest adding 400 to GET.

**Q5: How do `int32` and `minimum` show up in your code?**

> For the path parameter, I use `strconv.ParseInt` with a bit size of 32. Anything outside the int32 range fails right there. Then I check that the ID is at least 1.
>
> For the request body, the fields are `*int32` in my Go struct. If the JSON has a decimal, a string, or a number that's too big for int32, decoding fails, and I return 400.

**Q6: What if the body has an extra field the spec doesn't define, like `"color": "red"`?**

> I ignore it. In OpenAPI, `additionalProperties` defaults to true, so the spec doesn't forbid extra fields.
>
> Ignoring unknown fields also helps with forward compatibility. If a newer client sends an extra field, an older server won't break.
>
> If we wanted to be strict, Go's JSON decoder has `DisallowUnknownFields()`.

**Q7: What if a field is `null`?**

> I treat it as missing and return 400. The spec doesn't mark any field as `nullable`, and all of them are required.

**Q8: Is this POST idempotent? Should it be a PUT?**

> Yes, it's idempotent. Sending the same request ten times gives the same result as sending it once.
>
> In REST conventions, an idempotent full replacement is usually a PUT. But the spec says POST, so I follow the contract.
>
> The idempotency is actually a nice property. If a client times out and retries, nothing bad happens.

**Q9: How did you trigger a 500?**

> In normal operation, it's really hard to get a 500. So I added a fault injection switch. When an environment variable is on, a request with a special header makes the handler panic. The recovery middleware catches it and returns a 500 in the Error format.
>
> It's off by default. The nice thing is that I'm testing the real error-handling path, not some fake code written just for the test.

**Q10: What's missing from this spec?**

> A few things. There's no endpoint to list products, so no pagination. There's no real create endpoint, and no delete. Auth is declared but there's no 401 or 403. `sku` uniqueness has no 409. There's no 429 for rate limiting, and no 503 for "temporarily unavailable."

## Part 3: 练习建议

1. **先大声读几遍，再脱稿**：用自己的话说出来比背稿自然得多。脱稿时只记住骨架：两个接口、两个 schema、每个响应码的含义、三处解读。

2. **几个容易卡壳的词提前练熟**：idempotent（/ˌaɪdəmˈpoʊtənt/）、schema（/ˈskiːmə/）、semantically、forward compatibility、fault injection。

3. **被追问时可以先争取几秒**：比如 "That's a good question. Let me think about it for a second." 或者 "There's a trade-off here." 后者还能自然地引出你的取舍分析。

4. **计时练习**：主讲稿控制在 3 分钟以内，超时就删掉 Product 字段的逐个介绍，只说 "all six fields are required, and weight is the only one that can be zero."

下一个面试题是 "walk through `product-service.go`"，要不要接着准备？

好，逐条讲。

## 本地直接运行

**`go mod tidy`**

整理项目的依赖。它会扫描代码里的 `import`，对照 `go.mod` 做两件事：一是下载缺的依赖（比如 Gin 和 Gin 自己依赖的几十个包），并把这些间接依赖补写进 `go.mod`；二是生成 `go.sum`，里面记录每个依赖包的校验和，保证以后谁下载到的都是同一份代码，没被篡改。

我给你的 `go.mod` 只写了 Gin 一个依赖，所以必须先跑这一步。`go.sum` 要和 `go.mod` 一起提交到仓库，Dockerfile 里的 `COPY go.mod go.sum ./` 也依赖它。

**`ENABLE_FAULT_INJECTION=true go run product-service.go`**

分两部分看：

- `ENABLE_FAULT_INJECTION=true` 放在命令前面，是**只对这一条命令**设置环境变量。代码里的 `getEnv("ENABLE_FAULT_INJECTION", ...)` 读到 `true`，就会打开故障注入开关，这样测试脚本才能触发 500。
- `go run product-service.go` 是编译并立即运行，不会在目录里留下可执行文件，适合开发调试。

运行后终端会一直占着，显示 `listening on :8080`，这是正常的，说明服务器在等请求。按 `Ctrl+C` 停止。

**`./test-endpoints.sh`**

因为第一个终端被服务器占着，所以要**另开一个终端**运行测试脚本。`./` 表示执行当前目录下的这个文件。它会用 curl 依次发十几个请求，每个响应码都触发一遍，打印 PASS 或 FAIL。

如果提示 `permission denied`，先运行 `chmod +x test-endpoints.sh` 给它加上执行权限。

## Docker 运行

**`docker build --platform linux/amd64 -t product-service .`**

按照 Dockerfile 构建镜像：

- `build`：构建镜像。
- `--platform linux/amd64`：指定构建 x86 架构的镜像。ECS Fargate 默认跑 x86，如果你用的是 Apple Silicon 的 Mac（M 系列芯片），不加这个参数默认会构建 arm64 镜像，部署到 AWS 后会报 `exec format error` 起不来。你的电脑如果本身是 Intel 或 AMD 芯片，加不加都一样。
- `-t product-service`：给镜像起个名字（t 是 tag），后面运行时用这个名字引用它。
- 最后的 `.`：构建上下文是当前目录，Docker 会从这里找 Dockerfile 和要 COPY 进去的文件。很容易漏掉。

构建过程就是 Dockerfile 里写的两个阶段：先在 Go 镜像里编译出二进制文件，再把它复制进一个很小的运行时镜像。

**`docker run -p 8080:8080 -e ENABLE_FAULT_INJECTION=true product-service`**

用刚才的镜像启动一个容器：

- `-p 8080:8080`：端口映射，格式是 `主机端口:容器端口`。容器有自己独立的网络，不映射的话，你在电脑上访问 `localhost:8080` 是连不到容器里的服务的。
- `-e ENABLE_FAULT_INJECTION=true`：给容器设置环境变量，作用和前面放在 `go run` 前面的写法一样，只是换成了 Docker 的语法。
- `product-service`：要运行的镜像名，就是 build 时 `-t` 起的名字。

同样会占住终端，`Ctrl+C` 停止。

**`./test-endpoints.sh`**

和之前一模一样的测试脚本。因为端口映射后容器里的服务也在 `localhost:8080` 上，所以脚本不用改。两种方式跑出相同的结果，就说明 Docker 打包没有问题。

## 一个小提醒

如果你用的是 Apple Silicon 的 Mac，本地 `docker run` 一个 amd64 镜像会通过模拟器运行，启动和响应都会慢一些，但功能测试没问题。后面做压测时，本地的性能数据不要当真，以 ECS 上的结果为准。
