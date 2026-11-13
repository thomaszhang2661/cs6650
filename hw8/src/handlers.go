package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

// API (HW5 OpenAPI spec, plus the GET the assignment adds):
//
//	POST /shopping-carts                    {customer_id}           -> 201 {shopping_cart_id}
//	GET  /shopping-carts/{id}[?consistent=true]                     -> 200 cart with items, 404
//	POST /shopping-carts/{id}/items         {product_id, quantity}  -> 204, 400, 404
//	GET  /customers/{id}/shopping-carts     newest first            -> 200 [summary]
//	GET  /health, GET /stats (connection pool counters)
//
// Every response carries X-Store-Ms: time spent inside the store call, so a
// client measurement can be split into database time and network time.
type API struct {
	store        Store
	maxProductID int
	timeout      time.Duration
	task         TaskInfo
}

type apiError struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Details string `json:"details,omitempty"`
}

func (a *API) routes(r *gin.Engine) {
	r.GET("/health", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok", "store": a.store.Name()}) })
	r.GET("/stats", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"store": a.store.Name(), "pool": a.store.Stats(), "task": a.task.ID, "az": a.task.AZ})
	})
	r.POST("/shopping-carts", a.createCart)
	r.GET("/shopping-carts/:id", a.getCart)
	r.POST("/shopping-carts/:id/items", a.addItem)
	r.GET("/customers/:id/shopping-carts", a.customerCarts)
	r.POST("/experiments/consistency", a.consistencyExperiment)
}

func bad(c *gin.Context, msg string) {
	c.JSON(http.StatusBadRequest, apiError{Error: "INVALID_INPUT", Message: msg})
}

// pathID parses a positive int32 path parameter.
func pathID(c *gin.Context) (int, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 32)
	if err != nil || id < 1 {
		bad(c, "id must be a positive 32-bit integer")
		return 0, false
	}
	return int(id), true
}

// storeErr maps store errors to the spec's status codes. Anything unexpected
// is a 500 with the details logged, not sent to the client.
func (a *API) storeErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		c.JSON(http.StatusNotFound, apiError{Error: "NOT_FOUND", Message: err.Error()})
	case errors.Is(err, ErrCartFull):
		bad(c, err.Error())
	case errors.Is(err, ErrBusy), isMySQLBusy(err), errors.Is(err, context.DeadlineExceeded):
		slog.Warn("store busy", "path", c.FullPath(), "err", err)
		c.Header("Retry-After", "1")
		c.JSON(http.StatusServiceUnavailable, apiError{Error: "UNAVAILABLE", Message: "the database is overloaded, retry shortly"})
	default:
		slog.Error("store error", "path", c.FullPath(), "err", err)
		c.JSON(http.StatusInternalServerError, apiError{Error: "INTERNAL_ERROR", Message: "unexpected database error"})
	}
}

// timed runs one store call under the request timeout and records X-Store-Ms.
func (a *API) timed(c *gin.Context, f func(ctx context.Context) error) error {
	ctx, cancel := context.WithTimeout(c.Request.Context(), a.timeout)
	defer cancel()
	start := time.Now()
	err := f(ctx)
	c.Header("X-Store-Ms", strconv.FormatFloat(float64(time.Since(start).Microseconds())/1000, 'f', 2, 64))
	return err
}

func (a *API) createCart(c *gin.Context) {
	var body struct {
		CustomerID *int64 `json:"customer_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.CustomerID == nil || *body.CustomerID < 1 || *body.CustomerID > 1<<31-1 {
		bad(c, "customer_id is required and must be a positive 32-bit integer")
		return
	}
	var id int
	if err := a.timed(c, func(ctx context.Context) (err error) {
		id, err = a.store.CreateCart(ctx, int(*body.CustomerID))
		return err
	}); err != nil {
		a.storeErr(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"shopping_cart_id": id})
}

func (a *API) getCart(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	consistent := c.Query("consistent") == "true"
	var cart Cart
	if err := a.timed(c, func(ctx context.Context) (err error) {
		cart, err = a.store.GetCart(ctx, id, consistent)
		return err
	}); err != nil {
		a.storeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, cart)
}

func (a *API) addItem(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var body struct {
		ProductID *int64 `json:"product_id"`
		Quantity  *int64 `json:"quantity"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.ProductID == nil || body.Quantity == nil {
		bad(c, "product_id and quantity are required")
		return
	}
	if *body.ProductID < 1 || *body.Quantity < 1 || *body.Quantity > 1000 {
		bad(c, "product_id must be positive and quantity between 1 and 1000")
		return
	}
	// The catalog is products 1..maxProductID (HW6's product service seeds
	// 100,000); an id outside it is a missing product, which the spec answers with 404.
	if *body.ProductID > int64(a.maxProductID) {
		c.JSON(http.StatusNotFound, apiError{Error: "NOT_FOUND", Message: "product not found"})
		return
	}
	if err := a.timed(c, func(ctx context.Context) error {
		return a.store.AddItem(ctx, id, int(*body.ProductID), int(*body.Quantity))
	}); err != nil {
		a.storeErr(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (a *API) customerCarts(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if err != nil || limit < 1 || limit > 100 {
		bad(c, "limit must be between 1 and 100")
		return
	}
	var carts []CartSummary
	if err := a.timed(c, func(ctx context.Context) (err error) {
		carts, err = a.store.CustomerCarts(ctx, id, limit)
		return err
	}); err != nil {
		a.storeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, carts)
}
