package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func newTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	(&API{store: NewMemoryStore(), maxProductID: 1000, timeout: time.Second}).routes(r)
	return r
}

func do(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func createCart(t *testing.T, r *gin.Engine) int {
	t.Helper()
	w := do(r, http.MethodPost, "/shopping-carts", `{"customer_id": 42}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var resp struct {
		ID int `json:"shopping_cart_id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return resp.ID
}

func TestCartLifecycle(t *testing.T) {
	r := newTestRouter()
	id := createCart(t, r)
	path := "/shopping-carts/" + strconv.Itoa(id)
	for _, body := range []string{`{"product_id": 7, "quantity": 2}`, `{"product_id": 7, "quantity": 3}`, `{"product_id": 1, "quantity": 1}`} {
		if w := do(r, http.MethodPost, path+"/items", body); w.Code != http.StatusNoContent {
			t.Fatalf("add %s: %d %s", body, w.Code, w.Body)
		}
	}
	w := do(r, http.MethodGet, path, "")
	var cart Cart
	_ = json.Unmarshal(w.Body.Bytes(), &cart)
	if w.Code != http.StatusOK || len(cart.Items) != 2 || cart.Items[0] != (CartItem{1, 1}) || cart.Items[1] != (CartItem{7, 5}) {
		t.Fatalf("get: %d %+v", w.Code, cart)
	}
}

func TestStatusCodes(t *testing.T) {
	r := newTestRouter()
	id := strconv.Itoa(createCart(t, r))
	cases := []struct {
		method, path, body string
		want               int
	}{
		{"POST", "/shopping-carts", `{}`, 400},
		{"POST", "/shopping-carts", `{"customer_id": -1}`, 400},
		{"GET", "/shopping-carts/0", ``, 400},
		{"GET", "/shopping-carts/x", ``, 400},
		{"GET", "/shopping-carts/999", ``, 404},
		{"POST", "/shopping-carts/999/items", `{"product_id": 1, "quantity": 1}`, 404},
		{"POST", "/shopping-carts/" + id + "/items", `{"product_id": 1}`, 400},
		{"POST", "/shopping-carts/" + id + "/items", `{"product_id": 1, "quantity": 0}`, 400},
		{"POST", "/shopping-carts/" + id + "/items", `{"product_id": 5000, "quantity": 1}`, 404}, // outside the catalog
	}
	for _, tc := range cases {
		if w := do(r, tc.method, tc.path, tc.body); w.Code != tc.want {
			t.Errorf("%s %s %s: got %d, want %d", tc.method, tc.path, tc.body, w.Code, tc.want)
		}
	}
}

func TestCartLimit(t *testing.T) {
	r := newTestRouter()
	path := "/shopping-carts/" + strconv.Itoa(createCart(t, r)) + "/items"
	for p := 1; p <= maxItemsPerCart; p++ {
		if w := do(r, "POST", path, `{"product_id": `+strconv.Itoa(p)+`, "quantity": 1}`); w.Code != 204 {
			t.Fatalf("product %d: %d", p, w.Code)
		}
	}
	if w := do(r, "POST", path, `{"product_id": 999, "quantity": 1}`); w.Code != 400 {
		t.Fatalf("51st product: got %d, want 400", w.Code)
	}
	if w := do(r, "POST", path, `{"product_id": 3, "quantity": 1}`); w.Code != 204 {
		t.Fatalf("existing product in a full cart: got %d, want 204", w.Code)
	}
}

func TestConcurrentAddsDoNotLoseUpdates(t *testing.T) {
	r := newTestRouter()
	path := "/shopping-carts/" + strconv.Itoa(createCart(t, r))
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); do(r, "POST", path+"/items", `{"product_id": 9, "quantity": 1}`) }()
	}
	wg.Wait()
	var cart Cart
	_ = json.Unmarshal(do(r, "GET", path, "").Body.Bytes(), &cart)
	if len(cart.Items) != 1 || cart.Items[0].Quantity != 50 {
		t.Fatalf("got %+v, want quantity 50", cart.Items)
	}
}
