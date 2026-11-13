package main

import (
	"context"
	"sort"
	"sync"
	"time"
)

// MemoryStore is the Week 5 approach (data in the task's memory), kept as a
// baseline: fastest, but lost on every restart and not shared between tasks.
type MemoryStore struct {
	mu     sync.RWMutex
	nextID int
	carts  map[int]*Cart
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{nextID: 1, carts: map[int]*Cart{}} }

func (s *MemoryStore) Name() string { return "memory" }

func (s *MemoryStore) CreateCart(_ context.Context, customerID int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.nextID
	s.nextID++
	now := time.Now().UTC()
	s.carts[id] = &Cart{ShoppingCartID: id, CustomerID: customerID, Items: []CartItem{}, CreatedAt: now, UpdatedAt: now}
	return id, nil
}

func (s *MemoryStore) GetCart(_ context.Context, id int, _ bool) (Cart, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.carts[id]
	if !ok {
		return Cart{}, ErrNotFound
	}
	out := *c
	out.Items = append([]CartItem(nil), c.Items...)
	return out, nil
}

func (s *MemoryStore) AddItem(_ context.Context, cartID, productID, quantity int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.carts[cartID]
	if !ok {
		return ErrNotFound
	}
	c.UpdatedAt = time.Now().UTC()
	for i := range c.Items {
		if c.Items[i].ProductID == productID {
			c.Items[i].Quantity += quantity
			return nil
		}
	}
	if len(c.Items) >= maxItemsPerCart {
		return ErrCartFull
	}
	c.Items = append(c.Items, CartItem{ProductID: productID, Quantity: quantity})
	sort.Slice(c.Items, func(i, j int) bool { return c.Items[i].ProductID < c.Items[j].ProductID })
	return nil
}

func (s *MemoryStore) CustomerCarts(_ context.Context, customerID, limit int) ([]CartSummary, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []CartSummary{}
	for _, c := range s.carts {
		if c.CustomerID == customerID {
			out = append(out, CartSummary{ShoppingCartID: c.ShoppingCartID, ItemCount: len(c.Items),
				CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *MemoryStore) Stats() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return map[string]any{"carts": len(s.carts)}
}

func (s *MemoryStore) Close() error { return nil }
