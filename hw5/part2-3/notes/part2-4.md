这道题最适合**现场演示**，所以准备分两部分：一张对照表帮你理清每个响应码怎么触发，再加上演示时的英文讲稿。

## 一、每个响应码的触发方式

| 接口 | 响应码 | 触发请求 | 原因 |
|---|---|---|---|
| GET | 200 | `GET /products/1` | 1 号商品是预置的 |
| GET | 404 | `GET /products/999999` | 商品不存在 |
| GET | 404 | `GET /products/abc` | ID 不合法，按设计也返回 404 |
| GET | 500 | `GET /products/1` 加 `X-Simulate-Error: 500` | 故障注入 |
| POST | 204 | 合法 body 发到 `/products/1/details` | 商品存在且输入合法 |
| POST | 400 | 路径 ID 为 0 | 违反 `minimum: 1` |
| POST | 400 | JSON 格式错误 | 无法解码 |
| POST | 400 | 空 body | `requestBody.required: true` |
| POST | 400 | 缺字段 | 违反 `required` |
| POST | 400 | `weight` 传字符串 | 类型错误 |
| POST | 400 | `weight` 为 -5 | 违反 `minimum: 0` |
| POST | 400 | `sku` 101 个字符 | 违反 `maxLength: 100` |
| POST | 400 | body ID 和路径 ID 不一致 | 自定义规则 |
| POST | 404 | 合法 body 发到 `/products/999999/details` | 商品不存在 |
| POST | 500 | 加 `X-Simulate-Error: 500` | 故障注入 |

几个要点：

- **400 不止测一种情况**。规范里每类校验规则（required、type、minimum、maxLength）至少各测一个，这样能证明校验是完整的，而不是只挡住了一种情况。
- **204 之后紧跟一个 GET**，确认数据真的写进去了。204 没有响应体，光看状态码证明不了写入成功。
- **POST 的 404 用的是合法 body**。因为代码先校验再查存储，body 不合法的话会先返回 400，就触发不到 404 了。

## 二、演示讲稿

**准备工作**：面试前先把服务器启动好（`ENABLE_FAULT_INJECTION=true`），终端字体调大，`test-endpoints.sh` 在编辑器里打开备用。

**1. 开场**

> I wrote a test script that triggers every response code defined for the Product endpoints. Each check sends one request with curl, compares the status code to what I expect, and prints PASS or FAIL along with the response body.
>
> I ran it both against `go run` and inside the Docker container, and got the same results. Let me run it now.

然后运行 `./test-endpoints.sh`。

**2. 讲 GET 部分**

> For GET, there are three codes.
> **200**: product 1 is seeded at startup, so it's found.
> **404**: product 999999 doesn't exist. And `abc` also returns 404, because the spec has no 400 for GET.
> **500**: I'll come back to that one.

**3. 讲 POST 部分**

> For POST, the success case is **204**. Right after it, I do a GET on the same product to confirm the update actually happened, because 204 has no body to check.
>
> **400** has the most test cases. I wanted at least one for each kind of rule in the schema: a path ID of zero, malformed JSON, an empty body, missing fields, a wrong type, a negative weight, a SKU that's too long, and a body ID that doesn't match the path.
>
> You can see the response body includes `details`, which says exactly which rule failed. For missing fields, it lists all of them at once.
>
> **404** sends a valid body to a product that doesn't exist. The body has to be valid, because my handler validates first. With a bad body, it would return 400 before it ever checks the store.

**4. 重点讲 500**

> The 500 is the tricky one. In normal operation, my server doesn't really have a way to fail. It's all in memory.
>
> So I added fault injection. When the server starts with `ENABLE_FAULT_INJECTION=true`, a request with the header `X-Simulate-Error: 500` makes the middleware panic. The Recovery middleware catches it and returns a 500 in the spec's Error format.
>
> The point is that this tests the **real** error path. A real panic, like a nil pointer bug, would go through exactly the same Recovery code. The switch is off by default, so it can't be triggered in production.

**5. 收尾**

> So that's every code: 200, 404, and 500 for GET, and 204, 400, 404, and 500 for POST. All passing.

## 三、可能的追问

**Q1: Isn't fault injection kind of cheating?**

> I'd say no. The panic is fake, but everything after it is real: the stack unwinding, the Recovery middleware, the Error response. That's exactly the path a real bug would take. Companies like Netflix use the same idea at a much bigger scale with chaos engineering. They deliberately break things to make sure the failure handling works.

**Q2: What could cause a real 500 in your code?**

> Right now, mostly bugs, like a nil pointer dereference or an index out of range. Once we add a real database, there are many more: the database is down, a query times out, a connection pool is exhausted. Those are the cases where 500 really matters, and the same Recovery and error format would handle them.

**Q3: Why not just return 500 from a special product ID, like 666?**

> That would mix test logic into the business logic, and it would be active in production. Anyone who found that ID could make the server return errors. A header behind an environment variable keeps it separate and off by default.

**Q4: Why a shell script instead of unit tests?**

> The script tests the whole system end to end: the real server, real HTTP, and the Docker container. That's what the assignment asked for.
>
> But I'd add unit tests too. Go's `httptest` package lets you call the router directly without starting a server, so the tests are fast and can run in CI on every commit. The validation function would be especially good to unit test, since it has a lot of edge cases.

**Q5: Did you test on ECS too?**

> Yes, with the same script, just pointing `BASE_URL` at the ECS public IP. Everything except 500 works there, because fault injection is off in the deployed version. That's on purpose.

最后一题回答前，记得部署后真的用 `BASE_URL=http://<ECS-IP>:8080 ./test-endpoints.sh` 跑一次。

## 四、演示的保险措施

1. **提前截图放进 README**：本地 `go run` 和 Docker 各跑一次截图。这也是作业的交付要求，而且万一面试时现场环境出问题，可以直接展示截图。
2. **准备好单条 curl 命令**：面试官可能会说 "show me just the missing field case"。打开脚本，复制对应那一行直接跑就行，所以要熟悉脚本里每一行在测什么。
3. **可以考虑做一个 Postman collection**：作业推荐了，视觉效果比终端好，而且导出的 JSON 也能作为交付物。不过不是必须的，脚本已经够用了。

Part II 的四道题到这里都准备好了。接下来要进入 Part III 的 Terraform 吗？