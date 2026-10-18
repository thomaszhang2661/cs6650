# Product API — HW5

A Product service for a simple online store, implemented in Go with the Gin framework.
It implements the **Product** section of [`api.yaml`](./api.yaml) exactly as specified:

| Method | Path | Purpose | Response codes |
|---|---|---|---|
| `GET` | `/products/{productId}` | Retrieve a product | 200, 404, 500 |
| `POST` | `/products/{productId}/details` | Add or update a product's details | 204, 400, 404, 500 |

Products are stored in memory in a `map[int32]Product` guarded by a `sync.RWMutex`.

## Repository layout

```
.
├── README.md
├── api.yaml                  # OpenAPI contract
├── test-endpoints.sh         # curl script that triggers every response code
├── screenshots/              # test, Locust, and Grafana screenshots
├── src/
│   ├── product-service.go    # server code
│   ├── go.mod / go.sum       # Go dependencies
│   └── Dockerfile            # multi-stage image build
└── terraform/                # infrastructure as code (see "Deploying to AWS")
```

## Running locally

**Prerequisites:** Go 1.23+, Docker, curl.

### With `go run`

```bash
cd src
go mod tidy                                   # first time only: fetches deps, writes go.sum
ENABLE_FAULT_INJECTION=true go run product-service.go
```

### With Docker

```bash
cd src
docker build --platform linux/amd64 -t product-service .
docker run -p 8080:8080 -e ENABLE_FAULT_INJECTION=true product-service
```

`--platform linux/amd64` matches the architecture ECS Fargate runs by default. It is needed when building on Apple Silicon.

### Configuration

| Variable | Default | Description |
|---|---|---|
| `PORT` | `8080` | Port the server listens on. Must match `container_port` in `terraform/variables.tf`. |
| `SEED_PRODUCTS` | `100` | Number of products (IDs 1..N) preloaded at startup. |
| `ENABLE_FAULT_INJECTION` | `false` | When `true`, a request with header `X-Simulate-Error: 500` triggers a server panic, used to demonstrate the 500 response. Keep it off in deployed environments. |

A `GET /health` endpoint returns `{"status":"ok"}` for health checks.

## Examples: every response code

All examples assume the server runs on `localhost:8080` with fault injection enabled.
Error responses follow the spec's `Error` schema: `error` (machine-readable code), `message`, and optional `details`.

### `GET /products/{productId}`

**200 OK** — product exists

```bash
curl -i http://localhost:8080/products/1
```
```json
{"product_id":1,"sku":"SKU-000001","manufacturer":"Acme Corporation","category_id":2,"weight":101,"some_other_id":2}
```

**404 Not Found** — product does not exist

```bash
curl -i http://localhost:8080/products/999999
```
```json
{"error":"PRODUCT_NOT_FOUND","message":"Product not found","details":"no product with id 999999"}
```

**404 Not Found** — invalid ID (the spec defines no 400 for this GET, so an ID that can never exist is reported as not found)

```bash
curl -i http://localhost:8080/products/abc
```
```json
{"error":"PRODUCT_NOT_FOUND","message":"Product not found","details":"productId must be a 32-bit integer, got \"abc\""}
```

**500 Internal Server Error** — simulated via fault injection

```bash
curl -i -H "X-Simulate-Error: 500" http://localhost:8080/products/1
```
```json
{"error":"INTERNAL_ERROR","message":"Internal server error"}
```

### `POST /products/{productId}/details`

**204 No Content** — valid update to an existing product (no response body)

```bash
curl -i -X POST http://localhost:8080/products/1/details \
  -H "Content-Type: application/json" \
  -d '{"product_id":1,"sku":"ABC-123-XYZ","manufacturer":"Acme Corporation","category_id":456,"weight":1250,"some_other_id":789}'
```

Confirm the update with `curl http://localhost:8080/products/1`.

**400 Bad Request** — each schema rule is checked. A few examples:

| Case | Request | `details` in response |
|---|---|---|
| Path ID below minimum | `POST /products/0/details` | `productId must be at least 1, got 0` |
| Malformed JSON | body `{"product_id": 1,` | `malformed JSON or wrong field type: unexpected EOF` |
| Empty body | no body | `request body is required` |
| Missing fields | body `{"product_id":1,"sku":"X"}` | `manufacturer is required; category_id is required; weight is required; some_other_id is required` |
| Wrong type | `"weight":"heavy"` | `malformed JSON or wrong field type: json: cannot unmarshal string into ... of type int32` |
| Below minimum | `"weight":-5` | `weight must be at least 0, got -5` |
| String too long | `sku` with 101 characters | `sku length must be 1-100 characters, got 101` |
| Body/path mismatch | body `product_id: 2` sent to `/products/1/details` | `product_id in body (2) does not match productId in path (1)` |

Example:

```bash
curl -i -X POST http://localhost:8080/products/1/details \
  -H "Content-Type: application/json" \
  -d '{"product_id":1,"sku":"X"}'
```
```json
{"error":"INVALID_INPUT","message":"The provided input data is invalid","details":"manufacturer is required; category_id is required; weight is required; some_other_id is required"}
```

**404 Not Found** — valid body, but the product does not exist

```bash
curl -i -X POST http://localhost:8080/products/999999/details \
  -H "Content-Type: application/json" \
  -d '{"product_id":999999,"sku":"ABC-123-XYZ","manufacturer":"Acme Corporation","category_id":456,"weight":1250,"some_other_id":789}'
```
```json
{"error":"PRODUCT_NOT_FOUND","message":"Product not found","details":"no product with id 999999"}
```

**500 Internal Server Error** — simulated via fault injection

```bash
curl -i -X POST http://localhost:8080/products/1/details \
  -H "Content-Type: application/json" -H "X-Simulate-Error: 500" \
  -d '{"product_id":1,"sku":"ABC-123-XYZ","manufacturer":"Acme Corporation","category_id":456,"weight":1250,"some_other_id":789}'
```
```json
{"error":"INTERNAL_ERROR","message":"Internal server error"}
```

### Automated test script

`test-endpoints.sh` runs all of the cases above and prints PASS/FAIL with each response body:

```bash
./test-endpoints.sh                                   # against localhost:8080
BASE_URL=http://<host>:8080 ./test-endpoints.sh       # against any other server
```

Results against `go run`:

![Test results with go run](screenshots/test-go-run.png)

Results inside the Docker container:

![Test results in Docker](screenshots/test-docker.png)

## Design notes

- **Data structure.** A map gives O(1) lookup and update by ID, which matches both endpoints. A `sync.RWMutex` lets concurrent GETs proceed in parallel while POSTs take an exclusive lock. Without it, concurrent map access would crash the process with an unrecoverable fatal error. The store returns copies of `Product` values, so no caller reads shared data after the lock is released.
- **POST semantics.** The spec describes POST as "add or update" and also lists 404. This implementation treats it as adding details to a product already in the catalog: unknown IDs return 404. The catalog is seeded at startup (`SEED_PRODUCTS`).
- **Validation order.** Path ID, then JSON decoding, then schema rules, then the store lookup. An invalid request returns 400 without touching shared state. All schema violations are reported together in `details`.
- **Out of scope.** The spec declares API-key and JWT security but defines no 401 for these endpoints, and authentication is not part of this assignment, so it is not implemented. Routes are served at `/products/...` without the `/v1` base path from `servers`.

## Deploying to AWS (Part III)

The whole stack (network, ECR repository, image build and push, CloudWatch logs, ECS cluster, task definition, and service) is created by Terraform.

### Prerequisites

- [Terraform](https://developer.hashicorp.com/terraform/install) 1.x
- [AWS CLI v2](https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html)
- Docker, running (Terraform builds the image through the local Docker daemon)
- An AWS Academy Learner Lab session (the ECS tasks use the lab's existing `LabRole`)

On macOS with Docker Desktop, if `/var/run/docker.sock` does not exist, point Terraform's Docker provider at Docker Desktop's socket:

```bash
export DOCKER_HOST=unix://$HOME/.docker/run/docker.sock
```

### 1. Configure credentials

Start the Learner Lab, open **AWS Details**, and copy the temporary credentials:

```bash
aws configure                                   # access key, secret key, region us-west-2
aws configure set aws_session_token <SESSION-TOKEN>
aws sts get-caller-identity                     # verify the credentials work
```

The token expires when the lab session ends. Repeat this step for every new session.

### 2. Deploy

```bash
cd terraform
terraform init                                  # downloads the AWS and Docker providers
terraform apply -auto-approve
```

This builds the image from `src/`, pushes it to ECR, and starts one Fargate task. Settings such as region, names, port, and task count are in `terraform/variables.tf`.

### 3. Find the server's public IP

Fargate assigns the task a new public IP each time it starts, so it is looked up rather than output by Terraform. From the `terraform/` directory:

```bash
IP=$(aws ec2 describe-network-interfaces \
  --network-interface-ids $(
    aws ecs describe-tasks \
      --cluster $(terraform output -raw ecs_cluster_name) \
      --tasks $(
        aws ecs list-tasks \
          --cluster $(terraform output -raw ecs_cluster_name) \
          --service-name $(terraform output -raw ecs_service_name) \
          --query 'taskArns[0]' --output text
      ) \
      --query "tasks[0].attachments[0].details[?name=='networkInterfaceId'].value" \
      --output text
  ) \
  --query 'NetworkInterfaces[0].Association.PublicIp' --output text)
echo $IP
```

The task needs a minute or so to start. If the command prints `None` or an error, wait and run it again.

### 4. Send requests

```bash
curl http://$IP:8080/health
curl http://$IP:8080/products/1
BASE_URL=http://$IP:8080 ../test-endpoints.sh
```

Every case passes except the two 500 checks: fault injection is off in the deployed container, by design, so those requests succeed normally.

Server logs are in CloudWatch under the log group `/ecs/product-service`.

### 5. Redeploy after changing the code

The image is always tagged `latest`, so Terraform does not notice code changes on its own. Force a rebuild and push, then tell ECS to start a new task with the new image:

```bash
terraform apply -auto-approve \
  -replace=docker_image.app -replace=docker_registry_image.app
aws ecs update-service \
  --cluster $(terraform output -raw ecs_cluster_name) \
  --service $(terraform output -raw ecs_service_name) \
  --force-new-deployment > /dev/null
```

The new task gets a new public IP; repeat step 3.

### 6. Clean up

```bash
terraform destroy -auto-approve
```

### Deployment evidence

`terraform apply` creating all 8 resources:

![terraform apply](screenshots/terraform-apply.png)

The ECS task running:

![ECS task running](screenshots/ecs-running.png)

The test script against the deployed server (14 passed; the two 500 checks fail as expected because fault injection is off):

![Tests against the ECS deployment](screenshots/test-ecs.png)

### Changes from the starter repo

- `src/`: replaced the album server (`main.go`) with `product-service.go`, its `go.mod` and `go.sum`, and the Part II Dockerfile, which cross-compiles a static `linux/amd64` binary.
- `terraform/variables.tf`: renamed the service and ECR repository to `product-service`. The port stays 8080, matching the server.
- `terraform/main.tf`: added `depends_on = [docker_registry_image.app]` to the ECS module, so the service is created only after the image has been pushed. Without it, Terraform sees no reference between the image push and the ECS module, and may start the service before the image exists.
- `.gitignore`: added rules for Go build output, secrets, and editor files on top of the starter's Terraform rules. `terraform/.terraform.lock.hcl` stays committed to pin provider versions.