package main

import (
	"context"
	"errors"
	"time"
)

// Cart is what GET /shopping-carts/{id} returns.
type Cart struct {
	ShoppingCartID int        `json:"shopping_cart_id"`
	CustomerID     int        `json:"customer_id"`
	Items          []CartItem `json:"items"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type CartItem struct {
	ProductID int `json:"product_id"`
	Quantity  int `json:"quantity"`
}

// CartSummary is one row of a customer's cart history.
type CartSummary struct {
	ShoppingCartID int       `json:"shopping_cart_id"`
	ItemCount      int       `json:"item_count"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

const maxItemsPerCart = 50 // distinct products; the assignment's largest cart

var (
	ErrNotFound = errors.New("shopping cart not found")
	ErrCartFull = errors.New("shopping cart already holds the maximum number of distinct products")
	ErrBusy     = errors.New("database is throttling requests")
)

// Store is the persistence layer. The HTTP handlers are identical for every
// implementation, so MySQL, DynamoDB and the in-memory baseline are compared
// on exactly the same code path above this interface.
type Store interface {
	Name() string
	CreateCart(ctx context.Context, customerID int) (int, error)
	// GetCart returns ErrNotFound for an unknown id. consistent asks for a
	// strongly consistent read where the store distinguishes (DynamoDB).
	GetCart(ctx context.Context, id int, consistent bool) (Cart, error)
	// AddItem adds quantity to the product's line, creating it if needed.
	AddItem(ctx context.Context, cartID, productID, quantity int) error
	CustomerCarts(ctx context.Context, customerID, limit int) ([]CartSummary, error)
	Stats() map[string]any
	Close() error
}
