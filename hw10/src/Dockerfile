# ---- Build stage ----
FROM golang:1.25-alpine AS build
WORKDIR /app
COPY go.mod ./
COPY *.go ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /kvstore .

# ---- Runtime stage: static binary only, runs as non-root ----
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /kvstore /kvstore
ENV PORT=8080
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/kvstore"]
