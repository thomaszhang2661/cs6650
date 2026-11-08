package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// With one slot, n concurrent verifications must take about n * delay: they
// queue instead of sleeping in parallel.
func TestPaymentProcessorSerializes(t *testing.T) {
	p := NewPaymentProcessor(1, 50*time.Millisecond)
	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); p.Verify() }()
	}
	wg.Wait()
	if got := time.Since(start); got < 200*time.Millisecond {
		t.Fatalf("4 verifications with 1 slot took %v, want >= 200ms", got)
	}
}

func TestPaymentProcessorSlotsRunInParallel(t *testing.T) {
	p := NewPaymentProcessor(4, 50*time.Millisecond)
	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); p.Verify() }()
	}
	wg.Wait()
	if got := time.Since(start); got > 150*time.Millisecond {
		t.Fatalf("4 verifications with 4 slots took %v, want about 50ms", got)
	}
}

func newTestReceiver() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	(&Receiver{payment: NewPaymentProcessor(1, 10*time.Millisecond)}).routes(r)
	return r
}

func post(r *gin.Engine, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func TestSyncOrder(t *testing.T) {
	w := post(newTestReceiver(), "/orders/sync",
		`{"customer_id": 7, "items": [{"product_id": "p1", "quantity": 2, "price": 9.5}]}`)
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte(`"status":"completed"`)) {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
}

func TestOrderValidation(t *testing.T) {
	r := newTestReceiver()
	for _, body := range []string{`{`, `{"customer_id": 0, "items": [{"product_id": "p", "quantity": 1}]}`,
		`{"customer_id": 1, "items": []}`, `{"customer_id": 1, "items": [{"product_id": "", "quantity": 1}]}`} {
		if w := post(r, "/orders/sync", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400", body, w.Code)
		}
	}
}

func TestAsyncWithoutSNS(t *testing.T) {
	w := post(newTestReceiver(), "/orders/async",
		`{"customer_id": 7, "items": [{"product_id": "p1", "quantity": 1, "price": 1}]}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503", w.Code)
	}
}
