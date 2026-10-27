// product-service.go
//
// Product API for the e-commerce system, implementing product-search.yaml:
//
//	GET  /products/{productId}          -> 200, 404, 500
//	POST /products/{productId}/details  -> 204, 400, 404, 500
//	GET  /products/search?q={query}     -> 200, 400, 500
//
// Products live in memory in a sync.Map, seeded at startup (100,000 by default).
//
// Search does a fixed amount of work per request: it checks exactly 100 products
// (bounded iteration), matches the query case-insensitively against the product
// name and category name, and returns at most 20 matches plus the match count.
// This simulates a workload with a fixed computation cost per request, which can
// only be sped up with more CPU, not better code.
//
// Observability (carried over from HW5 Part V): every request is recorded as
// Prometheus metrics (exposed at /metrics) and as one structured JSON log line on
// stdout. Both carry the RED signals: Rate, Errors, and Duration.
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
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const (
	maxBodyBytes      = 1 << 20 // 1 MiB cap on request bodies
	searchCheckLimit  = 100     // products examined per search, matched or not
	searchResultLimit = 20      // products returned per search
)

// Sample pools for generated products. The pool sizes differ (12 brands,
// 10 categories) so brand and category are not locked together.
var (
	brands = []string{
		"Alpha", "Beta", "Gamma", "Delta", "Epsilon", "Zeta",
		"Eta", "Theta", "Iota", "Kappa", "Lambda", "Omega",
	}
	// categoryNames maps category_id to a name: category_id N is categoryNames[N-1].
	categoryNames = []string{
		"Electronics", "Books", "Home", "Garden", "Toys",
		"Sports", "Clothing", "Beauty", "Automotive", "Grocery",
	}
)

// ---------- Schemas (components/schemas in product-search.yaml) ----------

// Product matches components/schemas/Product, plus the generated name that
// search matches against.
type Product struct {
	ProductID    int32  `json:"product_id"`
	SKU          string `json:"sku"`
	Manufacturer string `json:"manufacturer"`
	CategoryID   int32  `json:"category_id"`
	Weight       int32  `json:"weight"`
	SomeOtherID  int32  `json:"some_other_id"`
	Name         string `json:"name"`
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

// SearchResponse is the 200 body of GET /products/search.
type SearchResponse struct {
	Products   []Product `json:"products"`    // at most searchResultLimit
	TotalCount int       `json:"total_count"` // matches among the products checked
	SearchTime string    `json:"search_time"` // time spent in the search loop only
}

// ErrorResponse matches components/schemas/Error.
type ErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Details string `json:"details,omitempty"`
}

// categoryName returns the name for a category_id, or "" if it is unknown.
func categoryName(id int32) string {
	if id < 1 || int(id) > len(categoryNames) {
		return ""
	}
	return categoryNames[id-1]
}

// ---------- In-memory store ----------

// ProductStore keeps products in a sync.Map keyed by product ID. The catalog is
// written once at startup and read on almost every request afterwards, the
// access pattern sync.Map is built for: reads take no lock at all.
type ProductStore struct {
	products sync.Map // int32 -> Product
}

func NewProductStore() *ProductStore {
	return &ProductStore{}
}

func (s *ProductStore) Get(id int32) (Product, bool) {
	v, ok := s.products.Load(id)
	if !ok {
		return Product{}, false
	}
	return v.(Product), true
}

// UpdateExisting replaces the details of a product already in the catalog,
// keeping its generated name. It returns false if the product does not exist
// (-> 404). Products are never deleted, so the existence check cannot go stale.
func (s *ProductStore) UpdateExisting(p Product) bool {
	old, ok := s.Get(p.ProductID)
	if !ok {
		return false
	}
	p.Name = old.Name
	s.products.Store(p.ProductID, p)
	return true
}

// Put inserts or replaces a product; used for seeding the catalog at startup.
func (s *ProductStore) Put(p Product) {
	s.products.Store(p.ProductID, p)
}

// Search checks up to maxChecks products, whether they match or not, and
// returns the first maxResults matches, the number of matches, and the number
// of products checked. A product matches if the query is contained in its name
// or its category name, ignoring case.
//
// The bound on products checked, not on matches found, is what fixes the cost
// of a search: stopping after maxChecks *matches* would scan the whole catalog
// for a rare query. sync.Map.Range has no defined order, so which products are
// checked is unspecified, but always exactly maxChecks of them.
func (s *ProductStore) Search(query string, maxChecks, maxResults int) (results []Product, total, checked int) {
	q := strings.ToLower(query)
	results = make([]Product, 0, maxResults) // [] rather than null in the JSON when nothing matches
	s.products.Range(func(_, v any) bool {
		p := v.(Product)
		checked++
		if strings.Contains(strings.ToLower(p.Name), q) ||
			strings.Contains(strings.ToLower(categoryName(p.CategoryID)), q) {
			total++
			if len(results) < maxResults {
				results = append(results, p)
			}
		}
		return checked < maxChecks
	})
	return results, total, checked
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
	store   *ProductStore
	healthy *atomic.Bool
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

// GET /products/search?q={query}
func (h *Handler) searchProducts(c *gin.Context) {
	q := c.Query("q")
	if strings.TrimSpace(q) == "" {
		c.JSON(http.StatusBadRequest, ErrorResponse{
			Error: "INVALID_INPUT", Message: "The provided input data is invalid",
			Details: "query parameter q is required and must not be blank",
		})
		return
	}

	start := time.Now()
	results, total, checked := h.store.Search(q, searchCheckLimit, searchResultLimit)
	elapsed := time.Since(start)

	searchDuration.Observe(elapsed.Seconds())
	searchProductsChecked.Add(float64(checked))

	c.JSON(http.StatusOK, SearchResponse{
		Products:   results,
		TotalCount: total,
		SearchTime: fmt.Sprintf("%.3fms", float64(elapsed.Nanoseconds())/1e6),
	})
}

// GET /health: 200 while healthy, 503 after POST /admin/health?healthy=false.
// The server only starts listening once the catalog is seeded, so a task never
// reports healthy before it can serve searches.
func (h *Handler) health(c *gin.Context) {
	if !h.healthy.Load() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unhealthy"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// POST /admin/health?healthy=true|false flips this instance's /health answer,
// to watch how the load balancer reacts to failing health checks.
func (h *Handler) setHealth(c *gin.Context) {
	healthy, err := strconv.ParseBool(c.Query("healthy"))
	if err != nil {
		c.JSON(http.StatusBadRequest, ErrorResponse{
			Error: "INVALID_INPUT", Message: "The provided input data is invalid",
			Details: "query parameter healthy must be true or false",
		})
		return
	}
	h.healthy.Store(healthy)
	slog.Warn("health check answer changed", "healthy", healthy)
	c.JSON(http.StatusOK, gin.H{"healthy": healthy})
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

	// Requests being handled right now. It counts only requests Go has already
	// read: requests waiting in the kernel socket buffer, or while the task's
	// CPU quota is throttled, are invisible to it. In the HW6 load tests it
	// stayed near 0 (Little's Law: ~1,000 req/s x 0.25 ms ≈ 0.25) even as
	// client latency doubled, so it is not a usable queuing or scaling signal
	// here; queuing has to be measured outside the process (ALB or client).
	httpInFlight = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "http_requests_in_flight",
		Help: "HTTP requests currently being handled.",
	})

	// Time in the search loop alone (the search_time field), without HTTP,
	// JSON, or logging. It stays flat under load while total latency grows,
	// which shows the extra time is queuing for CPU, not slower code.
	searchDuration = promauto.NewHistogram(prometheus.HistogramOpts{
		Name: "search_duration_seconds",
		Help: "Time spent in the search loop of GET /products/search.",
		Buckets: []float64{
			0.000005, 0.00001, 0.000025, 0.00005, 0.0001, 0.00025,
			0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05,
		},
	})

	// Products examined by searches. Divided by the number of searches it must
	// come out at exactly 100: the bounded-iteration check.
	searchProductsChecked = promauto.NewCounter(prometheus.CounterOpts{
		Name: "search_products_checked_total",
		Help: "Products examined by GET /products/search, matched or not.",
	})
)

// initMetrics creates the error series for the API routes at zero, so the
// error-rate panel shows 0% instead of "no data" before the first error.
func initMetrics() {
	httpErrors.WithLabelValues(http.MethodGet, "/products/:productId")
	httpErrors.WithLabelValues(http.MethodPost, "/products/:productId/details")
	httpErrors.WithLabelValues(http.MethodGet, "/products/search")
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

		httpInFlight.Inc()
		start := time.Now()
		c.Next()
		elapsed := time.Since(start)
		httpInFlight.Dec()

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
			"query", c.Request.URL.RawQuery,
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

func newRouter(store *ProductStore, faults, admin bool) *gin.Engine {
	r := gin.New()
	r.Use(observe(), gin.CustomRecovery(recoveryHandler), faultInjection(faults))

	healthy := &atomic.Bool{}
	healthy.Store(true)
	h := &Handler{store: store, healthy: healthy}

	// Gin gives the static /products/search priority over /products/:productId.
	r.GET("/products/search", h.searchProducts)
	r.GET("/products/:productId", h.getProduct)
	r.POST("/products/:productId/details", h.addProductDetails)
	r.GET("/health", h.health)
	r.GET("/metrics", gin.WrapH(promhttp.Handler()))
	if admin {
		r.POST("/admin/health", h.setHealth)
	}

	r.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, ErrorResponse{Error: "NOT_FOUND", Message: "Route not found"})
	})
	return r
}

// seedProducts preloads products 1..n named "Product <Brand> <ID>", with
// categories assigned round-robin over categoryNames.
func seedProducts(store *ProductStore, n int) {
	for i := 1; i <= n; i++ {
		brand := brands[i%len(brands)]
		store.Put(Product{
			ProductID:    int32(i),
			SKU:          fmt.Sprintf("SKU-%06d", i),
			Manufacturer: brand,
			CategoryID:   int32(i%len(categoryNames) + 1),
			Weight:       int32(100 + i%5000),
			SomeOtherID:  int32(i%1000 + 1),
			Name:         fmt.Sprintf("Product %s %d", brand, i),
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
	seedCount, err := strconv.Atoi(getEnv("SEED_PRODUCTS", "100000"))
	if err != nil || seedCount < 0 {
		slog.Error("SEED_PRODUCTS must be a non-negative integer")
		os.Exit(1)
	}
	faults := getEnv("ENABLE_FAULT_INJECTION", "false") == "true"
	admin := getEnv("ENABLE_ADMIN", "false") == "true"

	gin.SetMode(gin.ReleaseMode)
	store := NewProductStore()
	seedStart := time.Now()
	seedProducts(store, seedCount)
	initMetrics()

	slog.Info("product-service starting",
		"port", port, "seeded_products", seedCount,
		"seed_ms", time.Since(seedStart).Milliseconds(),
		"fault_injection", faults, "admin", admin)
	if err := newRouter(store, faults, admin).Run(":" + port); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}
