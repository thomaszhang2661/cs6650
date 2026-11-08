package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"
)

// Order is the message that flows through the system: the HTTP body the
// receiver answers with, and the SNS/SQS payload the processor consumes.
type Order struct {
	OrderID    string    `json:"order_id"`
	CustomerID int       `json:"customer_id"`
	Status     string    `json:"status"` // pending, processing, completed
	Items      []Item    `json:"items"`
	CreatedAt  time.Time `json:"created_at"`
}

// Item is one line of an order.
type Item struct {
	ProductID string  `json:"product_id"`
	Quantity  int     `json:"quantity"`
	Price     float64 `json:"price"`
}

const (
	StatusPending    = "pending"
	StatusProcessing = "processing"
	StatusCompleted  = "completed"
)

// orderRequest is what a client posts. The server assigns the ID, status and
// timestamp, so a client cannot choose them.
type orderRequest struct {
	CustomerID int    `json:"customer_id"`
	Items      []Item `json:"items"`
}

func (r orderRequest) validate() error {
	if r.CustomerID <= 0 {
		return errors.New("customer_id must be a positive integer")
	}
	if len(r.Items) == 0 {
		return errors.New("items must not be empty")
	}
	for _, it := range r.Items {
		if it.ProductID == "" || it.Quantity <= 0 || it.Price < 0 {
			return errors.New("each item needs a product_id, a positive quantity and a non-negative price")
		}
	}
	return nil
}

func newOrder(r orderRequest) Order {
	return Order{
		OrderID:    newID(),
		CustomerID: r.CustomerID,
		Status:     StatusPending,
		Items:      r.Items,
		CreatedAt:  time.Now().UTC(),
	}
}

// newID returns 16 random bytes as hex; good enough as an order ID here and
// avoids pulling in a UUID library.
func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// PaymentProcessor simulates a payment provider that can verify only `slots`
// payments at a time, each taking `delay`.
//
// time.Sleep alone would not do it: a sleeping goroutine does not block a
// thread, so every request would sleep in parallel and the server would scale
// without limit. The buffered channel is a semaphore that caps how many
// verifications run at once; everyone else waits for a free slot.
type PaymentProcessor struct {
	slots chan struct{}
	delay time.Duration
}

func NewPaymentProcessor(slots int, delay time.Duration) *PaymentProcessor {
	return &PaymentProcessor{slots: make(chan struct{}, slots), delay: delay}
}

// Verify blocks until a slot is free, then holds it for the full delay.
// It returns how long the caller waited for the slot.
func (p *PaymentProcessor) Verify() (waited time.Duration) {
	start := time.Now()
	p.slots <- struct{}{}
	waited = time.Since(start)
	time.Sleep(p.delay)
	<-p.slots
	return waited
}
