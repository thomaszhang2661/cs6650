package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/gin-gonic/gin"
)

// Processor drains the SQS queue with a fixed number of workers. Each worker
// verifies one payment at a time (3 s), so the processing rate is
// workers / 3 orders per second.
//
// The poller only asks SQS for as many messages as there are idle workers.
// Fetching more would leave messages waiting inside this process while their
// 30 s visibility timeout runs out, and SQS would hand them out again.
type Processor struct {
	sqs      *sqs.Client
	queueURL string
	workers  int
	delay    time.Duration

	busy      atomic.Int64 // workers currently verifying a payment
	completed atomic.Int64
	failed    atomic.Int64
}

func (p *Processor) routes(r *gin.Engine) {
	r.GET("/health", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	r.GET("/stats", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"workers": p.workers, "busy": p.busy.Load(),
			"completed": p.completed.Load(), "failed": p.failed.Load()})
	})
}

// Run polls until ctx is cancelled.
func (p *Processor) Run(ctx context.Context) {
	idle := make(chan struct{}, p.workers) // one token per idle worker
	for i := 0; i < p.workers; i++ {
		idle <- struct{}{}
	}
	go p.report(ctx)

	for ctx.Err() == nil {
		// Wait for at least one idle worker, then take up to 9 more without waiting.
		select {
		case <-idle:
		case <-ctx.Done():
			return
		}
		take := 1
		for take < 10 {
			select {
			case <-idle:
				take++
				continue
			default:
			}
			break
		}

		out, err := p.sqs.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
			QueueUrl:            aws.String(p.queueURL),
			MaxNumberOfMessages: int32(take),
			WaitTimeSeconds:     20, // long polling
		})
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("receive failed", "err", err)
				time.Sleep(time.Second)
			}
			out = &sqs.ReceiveMessageOutput{}
		}
		for _, msg := range out.Messages {
			go func(body, receipt string) {
				defer func() { idle <- struct{}{} }()
				p.process(ctx, body, receipt)
			}(aws.ToString(msg.Body), aws.ToString(msg.ReceiptHandle))
		}
		for i := len(out.Messages); i < take; i++ { // hand back tokens nobody used
			idle <- struct{}{}
		}
	}
}

func (p *Processor) process(ctx context.Context, body, receipt string) {
	p.busy.Add(1)
	defer p.busy.Add(-1)

	var order Order
	if err := json.Unmarshal([]byte(body), &order); err != nil {
		// Not an order: leave it in the queue so it can be inspected, and count it.
		p.failed.Add(1)
		slog.Error("bad message", "err", err)
		return
	}
	order.Status = StatusProcessing
	time.Sleep(p.delay) // this worker is the payment processor for this order
	order.Status = StatusCompleted

	if _, err := p.sqs.DeleteMessage(ctx, &sqs.DeleteMessageInput{
		QueueUrl: aws.String(p.queueURL), ReceiptHandle: aws.String(receipt),
	}); err != nil {
		// The message becomes visible again after the timeout and is processed twice.
		p.failed.Add(1)
		slog.Error("delete failed", "order_id", order.OrderID, "err", err)
		return
	}
	p.completed.Add(1)
	slog.Info("order completed", "mode", "async", "order_id", order.OrderID,
		"total_ms", time.Since(order.CreatedAt).Milliseconds())
}

// report logs throughput every 10 s, for reading the processing rate off the logs.
func (p *Processor) report(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	var last int64
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			done := p.completed.Load()
			slog.Info("processor stats", "workers", p.workers, "busy", p.busy.Load(),
				"completed", done, "per_second", float64(done-last)/10, "failed", p.failed.Load())
			last = done
		}
	}
}
