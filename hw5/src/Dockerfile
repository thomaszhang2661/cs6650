# ---- Build stage ----
FROM golang:1.23-alpine AS build
WORKDIR /app

# Download dependencies first so this layer is cached between code changes
COPY go.mod go.sum ./
RUN go mod download

COPY *.go ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /product-service .

# ---- Runtime stage: static binary only, no shell, runs as non-root ----
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /product-service /product-service
ENV PORT=8080
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/product-service"]
