// order-lambda: HW7 Part III. Subscribed directly to the order-processing-events
// SNS topic, it does the same work as one processor worker in Part II: verify
// the payment (3 s) and log the order as completed. There is no queue: SNS
// invokes the function asynchronously, and Lambda scales by running more
// copies at once.
package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
)

// Order matches the receiver's Order (src/order.go).
type Order struct {
	OrderID    string    `json:"order_id"`
	CustomerID int       `json:"customer_id"`
	Status     string    `json:"status"`
	Items      []Item    `json:"items"`
	CreatedAt  time.Time `json:"created_at"`
}

type Item struct {
	ProductID string  `json:"product_id"`
	Quantity  int     `json:"quantity"`
	Price     float64 `json:"price"`
}

const paymentDelay = 3 * time.Second

// coldStart is true only for the first invocation in each execution
// environment, so the log shows which invocations paid the Init Duration.
var coldStart = true

func handle(ctx context.Context, event events.SNSEvent) error {
	first := coldStart
	coldStart = false
	for _, record := range event.Records {
		var order Order
		if err := json.Unmarshal([]byte(record.SNS.Message), &order); err != nil {
			// A malformed message cannot succeed on retry; log it and move on.
			slog.Error("bad message", "message_id", record.SNS.MessageID, "err", err)
			continue
		}
		order.Status = "processing"
		time.Sleep(paymentDelay)
		order.Status = "completed"
		slog.Info("order completed", "mode", "lambda", "order_id", order.OrderID, "cold_start", first,
			"queued_ms", record.SNS.Timestamp.Sub(order.CreatedAt).Milliseconds(),
			"total_ms", time.Since(order.CreatedAt).Milliseconds())
	}
	return nil
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	lambda.Start(handle)
}
