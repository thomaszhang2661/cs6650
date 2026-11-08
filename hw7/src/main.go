// order-service: HW7 Part II, synchronous vs asynchronous order processing.
//
// One binary, two roles (ROLE env var), deployed as two ECS services:
//
//	ROLE=receiver   HTTP API: POST /orders/sync, POST /orders/async, GET /health
//	ROLE=processor  polls SQS with WORKERS goroutines, GET /health and /stats
//
// `order-service healthcheck` calls GET /health on the local port and exits 0 or
// 1; the processor has no load balancer, so ECS runs this as its health check
// (the distroless image has no curl).
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/gin-gonic/gin"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	port := env("PORT", "8080")

	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck(port))
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	delay := time.Duration(envInt("PAYMENT_DELAY_MS", 3000)) * time.Millisecond
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.Use(gin.Recovery())

	role := env("ROLE", "receiver")
	switch role {
	case "receiver":
		rc := &Receiver{payment: NewPaymentProcessor(envInt("PAYMENT_SLOTS", 1), delay)}
		if arn := os.Getenv("SNS_TOPIC_ARN"); arn != "" {
			rc.sns, rc.topicARN = sns.NewFromConfig(awsConfig(ctx)), arn
		}
		rc.routes(router)
		slog.Info("receiver starting", "port", port, "payment_slots", cap(rc.payment.slots),
			"payment_delay", delay.String(), "async_enabled", rc.sns != nil)
	case "processor":
		queueURL := os.Getenv("SQS_QUEUE_URL")
		if queueURL == "" {
			fail("ROLE=processor needs SQS_QUEUE_URL")
		}
		p := &Processor{sqs: sqs.NewFromConfig(awsConfig(ctx)), queueURL: queueURL,
			workers: envInt("WORKERS", 1), delay: delay}
		p.routes(router)
		go p.Run(ctx)
		slog.Info("processor starting", "port", port, "workers", p.workers, "payment_delay", delay.String())
	default:
		fail("ROLE must be receiver or processor, got " + role)
	}

	// No write timeout: a sync order can legitimately wait a minute for a payment slot.
	srv := &http.Server{Addr: ":" + port, Handler: router, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fail(err.Error())
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
}

func awsConfig(ctx context.Context) aws.Config {
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		fail("loading AWS config: " + err.Error())
	}
	return cfg
}

func healthcheck(port string) int {
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/health")
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func envInt(name string, fallback int) int {
	v := os.Getenv(name)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		fail(fmt.Sprintf("%s must be a positive integer, got %q", name, v))
	}
	return n
}

func fail(msg string) {
	slog.Error(msg)
	os.Exit(1)
}
