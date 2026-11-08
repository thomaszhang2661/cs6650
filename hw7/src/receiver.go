package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/gin-gonic/gin"
)

// Receiver serves the order API:
//
//	POST /orders/sync   verify payment inline (3 s, one at a time) -> 200
//	POST /orders/async  publish to SNS and return at once           -> 202
//	GET  /health                                                     -> 200
type Receiver struct {
	payment  *PaymentProcessor
	sns      *sns.Client // nil when SNS_TOPIC_ARN is unset (local runs)
	topicARN string
}

func (rc *Receiver) routes(r *gin.Engine) {
	r.GET("/health", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	r.POST("/orders/sync", rc.handleSync)
	r.POST("/orders/async", rc.handleAsync)
}

func bindOrder(c *gin.Context) (Order, bool) {
	var req orderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON: " + err.Error()})
		return Order{}, false
	}
	if err := req.validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return Order{}, false
	}
	return newOrder(req), true
}

// handleSync makes the customer wait for payment verification. With one
// payment slot, concurrent requests queue behind each other, 3 s apiece.
func (rc *Receiver) handleSync(c *gin.Context) {
	order, ok := bindOrder(c)
	if !ok {
		return
	}
	order.Status = StatusProcessing
	waited := rc.payment.Verify()
	order.Status = StatusCompleted
	slog.Info("order completed", "mode", "sync", "order_id", order.OrderID,
		"queued_ms", waited.Milliseconds(), "total_ms", time.Since(order.CreatedAt).Milliseconds())
	c.JSON(http.StatusOK, order)
}

// handleAsync acknowledges the order as soon as SNS has it; the processor
// verifies payment later, from SQS.
func (rc *Receiver) handleAsync(c *gin.Context) {
	if rc.sns == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "async orders need SNS_TOPIC_ARN"})
		return
	}
	order, ok := bindOrder(c)
	if !ok {
		return
	}
	body, _ := json.Marshal(order)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	if _, err := rc.sns.Publish(ctx, &sns.PublishInput{
		TopicArn: aws.String(rc.topicARN),
		Message:  aws.String(string(body)),
	}); err != nil {
		slog.Error("publish failed", "order_id", order.OrderID, "err", err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "could not queue the order"})
		return
	}
	c.JSON(http.StatusAccepted, order)
}
