// product-service.go
//
// Product API for the e-commerce system, implementing the Product section of api.yaml:
//
//	GET  /products/{productId}          -> 200, 404, 500
//	POST /products/{productId}/details  -> 204, 400, 404, 500
//
// Products live in memory in a map guarded by a sync.RWMutex.
//
// Observability: every request is recorded twice, as Prometheus metrics
// (exposed at /metrics) and as one structured JSON log line on stdout.
// Both carry the RED signals: Rate, Errors, and Duration.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const maxBodyBytes = 1 << 20 // 1 MiB cap on request bodies

// ---------- Schemas (components/schemas in api.yaml) ----------

// Product matches components/schemas/Product.
type Product struct {
	ProductID    int32  `json:"product_id"`
	SKU          string `json:"sku"`
	Manufacturer string `json:"manufacturer"`
	CategoryID   int32  `json:"category_id"`
	Weight       int32  `json:"weight"`
	SomeOtherID  int32  `json:"some_other_id"`
}

// productInput mirrors Product with pointer fields, so a missing field (nil)
// can be told apart from a legitimate zero value (weight is allowed to be 0).
type productInput struct {
	ProductID    *int32  `json:"product_id"`
	SKU          *string `json:"sku"`
	Manufacturer *string `json:"manufacturer"`
	CategoryID   *int32  `json:"category_id"`
	Weight       *int32  `json:"weight"`
	SomeOtherID  *int32  `json:"some_other_id"`
}

// ErrorResponse matches components/schemas/Error.
type ErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Details string `json:"details,omitempty"`
}

// ---------- In-memory store ----------

// ProductStore is a map protected by a read-write lock. Reads (GET) can run in
// parallel; writes (POST) take the exclusive lock. Without the lock, a concurrent
// read and write on a Go map triggers a fatal runtime error that crashes the process.
type ProductStore struct {
	mu       sync.RWMutex
	products map[int32]Product
}

func NewProductStore() *ProductStore {
	return &ProductStore{products: make(map[int32]Product)}
}

func (s *ProductStore) Get(id int32) (Product, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.products[id]
	return p, ok
}

// UpdateExisting replaces the details of a product already in the catalog.
// It returns false if the product does not exist (-> 404).
func (s *ProductStore) UpdateExisting(p Product) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.products[p.ProductID]; !ok {
		return false
	}
	s.products[p.ProductID] = p
	return true
}

// Put inserts or replaces a product; used for seeding the catalog at startup.
func (s *ProductStore) Put(p Product) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.products[p.ProductID] = p
}

// ---------- Validation helpers ----------

// parseProductID enforces the path parameter schema: integer, int32, minimum 1.
func parseProductID(raw string) (int32, error) {
	id, err := strconv.ParseInt(raw, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("productId must be a 32-bit integer, got %q", raw)
	}
	if id < 1 {
		return 0, fmt.Errorf("productId must be at least 1, got %d", id)
	}
	return int32(id), nil
}

// decodeProduct reads exactly one JSON object from the request body.
// Wrong types (e.g. a string or 1.5 for an integer) and int32 overflow fail here.
func decodeProduct(c *gin.Context) (productInput, error) {
	var in productInput
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)
	dec := json.NewDecoder(c.Request.Body)
	if err := dec.Decode(&in); err != nil {
		if errors.Is(err, io.EOF) {
			return in, errors.New("request body is required")
		}
		return in, fmt.Errorf("malformed JSON or wrong field type: %v", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return in, errors.New("request body must contain a single JSON object")
	}
	return in, nil
}

// validateProduct checks every rule in the Product schema and collects all
// violations, so the client sees every problem in one 400 response.
func validateProduct(in productInput, pathID int32) (Product, []string) {
	var errs []string

	checkInt := func(name string, v *int32, min int32) {
		if v == nil {
			errs = append(errs, name+" is required")
			return
		}
		if *v < min {
			errs = append(errs, fmt.Sprintf("%s must be at least %d, got %d", name, min, *v))
		}
	}
	checkStr := func(name string, v *string, minLen, maxLen int) {
		if v == nil {
			errs = append(errs, name+" is required")
			return
		}
		if n := utf8.RuneCountInString(*v); n < minLen || n > maxLen {
			errs = append(errs, fmt.Sprintf("%s length must be %d-%d characters, got %d", name, minLen, maxLen, n))
		}
	}

	checkInt("product_id", in.ProductID, 1)
	checkStr("sku", in.SKU, 1, 100)
	checkStr("manufacturer", in.Manufacturer, 1, 200)
	checkInt("category_id", in.CategoryID, 1)
	checkInt("weight", in.Weight, 0)
	checkInt("some_other_id", in.SomeOtherID, 1)

	if in.ProductID != nil && *in.ProductID >= 1 && *in.ProductID != pathID {
		errs = append(errs, fmt.Sprintf(
			"product_id in body (%d) does not match productId in path (%d)", *in.ProductID, pathID))
	}

	if len(errs) > 0 {
		return Product{}, errs
	}
	return Product{
		ProductID:    *in.ProductID,
		SKU:          *in.SKU,
		Manufacturer: *in.Manufacturer,
		CategoryID:   *in.CategoryID,
		Weight:       *in.Weight,
		SomeOtherID:  *in.SomeOtherID,
	}, nil
}

// ---------- Handlers ----------

type Handler struct {
	store *ProductStore
}

// GET /products/{productId}
func (h *Handler) getProduct(c *gin.Context) {
	id, err := parseProductID(c.Param("productId"))
	if err != nil {
		// The spec lists no 400 for this GET: an ID that can never be valid
		// identifies no product, so it is reported as 404.
		c.JSON(http.StatusNotFound, ErrorResponse{
			Error: "PRODUCT_NOT_FOUND", Message: "Product not found", Details: err.Error(),
		})
		return
	}

	p, ok := h.store.Get(id)
	if !ok {
		c.JSON(http.StatusNotFound, ErrorResponse{
			Error: "PRODUCT_NOT_FOUND", Message: "Product not found",
			Details: fmt.Sprintf("no product with id %d", id),
		})
		return
	}
	c.JSON(http.StatusOK, p)
}

// POST /products/{productId}/details
func (h *Handler) addProductDetails(c *gin.Context) {
	id, err := parseProductID(c.Param("productId"))
	if err != nil {
		c.JSON(http.StatusBadRequest, ErrorResponse{
			Error: "INVALID_INPUT", Message: "The provided input data is invalid", Details: err.Error(),
		})
		return
	}

	in, err := decodeProduct(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, ErrorResponse{
			Error: "INVALID_INPUT", Message: "The provided input data is invalid", Details: err.Error(),
		})
		return
	}

	product, errs := validateProduct(in, id)
	if len(errs) > 0 {
		c.JSON(http.StatusBadRequest, ErrorResponse{
			Error: "INVALID_INPUT", Message: "The provided input data is invalid",
			Details: strings.Join(errs, "; "),
		})
		return
	}

	if !h.store.UpdateExisting(product) {
		c.JSON(http.StatusNotFound, ErrorResponse{
			Error: "PRODUCT_NOT_FOUND", Message: "Product not found",
			Details: fmt.Sprintf("no product with id %d", id),
		})
		return
	}
	c.Status(http.StatusNoContent) // 204: success, no body
}

// ---------- Observability: RED metrics and request logs ----------

var (
	// Rate: every request, labeled with its status so the breakdown is visible.
	httpRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "http_requests_total",
		Help: "HTTP requests handled, by method, route template, and status code.",
	}, []string{"method", "route", "status"})

	// Errors: requests that returned anything other than 2xx.
	httpErrors = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "http_request_errors_total",
		Help: "HTTP requests that returned a non-2xx status, by method and route template.",
	}, []string{"method", "route"})

	// Duration: time spent inside the server. The default Prometheus buckets
	// start at 5 ms, far above this service's sub-millisecond handlers, so the
	// buckets start at 100 µs to keep p50/p95 meaningful.
	httpDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name: "http_request_duration_seconds",
		Help: "Time to handle an HTTP request inside the server, by method and route template.",
		Buckets: []float64{
			0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005,
			0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1,
		},
	}, []string{"method", "route"})
)

// initMetrics creates the error series for the API routes at zero, so the
// error-rate panel shows 0% instead of "no data" before the first error.
func initMetrics() {
	httpErrors.WithLabelValues(http.MethodGet, "/products/:productId")
	httpErrors.WithLabelValues(http.MethodPost, "/products/:productId/details")
}

// observe records the RED signals for every request, as metrics and as one
// JSON log line. It is the outermost middleware, so it also sees the 500s
// written by the recovery middleware after a panic.
func observe() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.URL.Path == "/metrics" {
			c.Next() // don't measure Prometheus scraping itself
			return
		}

		start := time.Now()
		c.Next()
		elapsed := time.Since(start)

		// Label by route template (/products/:productId), never the raw path
		// (/products/42): one time series per product ID would explode
		// Prometheus's memory (the "high cardinality" problem).
		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		method := c.Request.Method
		status := c.Writer.Status()

		httpRequests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
		if status < 200 || status > 299 {
			httpErrors.WithLabelValues(method, route).Inc()
		}
		httpDuration.WithLabelValues(method, route).Observe(elapsed.Seconds())

		slog.Info("request",
			"method", method,
			"route", route,
			"path", c.Request.URL.Path,
			"status", status,
			"duration_ms", float64(elapsed.Microseconds())/1000,
		)
	}
}

// ---------- Other middleware ----------

// recoveryHandler turns any panic into a 500 with the spec's Error body.
func recoveryHandler(c *gin.Context, recovered any) {
	slog.Error("panic recovered", "error", fmt.Sprint(recovered), "path", c.Request.URL.Path)
	c.AbortWithStatusJSON(http.StatusInternalServerError, ErrorResponse{
		Error: "INTERNAL_ERROR", Message: "Internal server error",
	})
}

// faultInjection lets a test trigger a real 500 on demand by sending the header
// "X-Simulate-Error: 500". It is off unless ENABLE_FAULT_INJECTION=true.
func faultInjection(enabled bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if enabled && c.GetHeader("X-Simulate-Error") == "500" {
			panic("simulated internal error (fault injection)")
		}
		c.Next()
	}
}

// ---------- Setup ----------

func newRouter(store *ProductStore, faults bool) *gin.Engine {
	r := gin.New()
	r.Use(observe(), gin.CustomRecovery(recoveryHandler), faultInjection(faults))

	h := &Handler{store: store}
	r.GET("/products/:productId", h.getProduct)
	r.POST("/products/:productId/details", h.addProductDetails)
	r.GET("/health", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	r.GET("/metrics", gin.WrapH(promhttp.Handler()))

	r.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, ErrorResponse{Error: "NOT_FOUND", Message: "Route not found"})
	})
	return r
}

// seedProducts preloads products 1..n so the catalog has items to read and update.
func seedProducts(store *ProductStore, n int) {
	for i := 1; i <= n; i++ {
		store.Put(Product{
			ProductID:    int32(i),
			SKU:          fmt.Sprintf("SKU-%06d", i),
			Manufacturer: "Acme Corporation",
			CategoryID:   int32(i%50 + 1),
			Weight:       int32(100 + i%5000),
			SomeOtherID:  int32(i%1000 + 1),
		})
	}
}

func getEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	// One JSON object per line on stdout: easy to grep locally and parsed
	// automatically by log tools such as CloudWatch Logs Insights.
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	port := getEnv("PORT", "8080")
	seedCount, err := strconv.Atoi(getEnv("SEED_PRODUCTS", "100"))
	if err != nil || seedCount < 0 {
		slog.Error("SEED_PRODUCTS must be a non-negative integer")
		os.Exit(1)
	}
	faults := getEnv("ENABLE_FAULT_INJECTION", "false") == "true"

	gin.SetMode(gin.ReleaseMode)
	store := NewProductStore()
	seedProducts(store, seedCount)
	initMetrics()

	slog.Info("product-service starting",
		"port", port, "seeded_products", seedCount, "fault_injection", faults)
	if err := newRouter(store, faults).Run(":" + port); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}
