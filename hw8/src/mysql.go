package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/go-sql-driver/mysql"
)

// Schema: two tables, one row per cart and one row per (cart, product).
//
//   - carts.id is AUTO_INCREMENT, matching the spec's int32 shopping_cart_id.
//   - cart_items' primary key is (cart_id, product_id). InnoDB stores rows in
//     primary-key order, so all items of a cart sit together and GET is one
//     short range scan; the same key makes "add again" an upsert and forbids
//     duplicate lines.
//   - The foreign key with ON DELETE CASCADE means an item can never outlive
//     its cart (no orphaned rows).
//   - idx_customer_created serves the customer-history query without a scan.
var schema = []string{
	`CREATE TABLE IF NOT EXISTS carts (
		id          INT UNSIGNED NOT NULL AUTO_INCREMENT,
		customer_id INT UNSIGNED NOT NULL,
		created_at  DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		updated_at  DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		PRIMARY KEY (id),
		KEY idx_customer_created (customer_id, created_at)
	) ENGINE=InnoDB`,
	`CREATE TABLE IF NOT EXISTS cart_items (
		cart_id    INT UNSIGNED NOT NULL,
		product_id INT UNSIGNED NOT NULL,
		quantity   INT UNSIGNED NOT NULL,
		added_at   DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		updated_at DATETIME(3)  NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		PRIMARY KEY (cart_id, product_id),
		CONSTRAINT fk_items_cart FOREIGN KEY (cart_id) REFERENCES carts (id) ON DELETE CASCADE,
		CONSTRAINT chk_quantity CHECK (quantity > 0)
	) ENGINE=InnoDB`,
}

type MySQLStore struct {
	db             *sql.DB
	maxConnections int // the server's max_connections, shared by every task
}

type PoolConfig struct {
	MaxOpen     int
	MaxIdle     int
	MaxLifetime time.Duration
	MaxIdleTime time.Duration
}

func NewMySQLStore(ctx context.Context, dsn string, pool PoolConfig) (*MySQLStore, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	// Bound the pool: every open connection is a thread and memory on the
	// db.t3.micro, whose max_connections is only ~60-80, shared by all tasks.
	db.SetMaxOpenConns(pool.MaxOpen)
	db.SetMaxIdleConns(pool.MaxIdle)        // keep warm connections; reconnecting costs a TCP + auth round trip
	db.SetConnMaxLifetime(pool.MaxLifetime) // recycle before RDS or a NAT drops them
	db.SetConnMaxIdleTime(pool.MaxIdleTime)

	// RDS can still be starting when the task starts: retry for up to 2 minutes.
	deadline := time.Now().Add(2 * time.Minute)
	for {
		err = db.PingContext(ctx)
		if err == nil || time.Now().After(deadline) {
			break
		}
		slog.Warn("waiting for MySQL", "err", err)
		time.Sleep(3 * time.Second)
	}
	if err != nil {
		return nil, fmt.Errorf("connecting to MySQL: %w", err)
	}
	for _, stmt := range schema {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return nil, fmt.Errorf("creating schema: %w", err)
		}
	}
	var maxConns int
	_ = db.QueryRowContext(ctx, `SELECT @@max_connections`).Scan(&maxConns)
	return &MySQLStore{db: db, maxConnections: maxConns}, nil
}

func (s *MySQLStore) Name() string { return "mysql" }

func (s *MySQLStore) CreateCart(ctx context.Context, customerID int) (int, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO carts (customer_id) VALUES (?)`, customerID)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	return int(id), err
}

// GetCart reads the cart and its items in one round trip with a LEFT JOIN, so
// an empty cart still returns its row.
func (s *MySQLStore) GetCart(ctx context.Context, id int, _ bool) (Cart, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, c.customer_id, c.created_at, c.updated_at, i.product_id, i.quantity
		FROM carts c LEFT JOIN cart_items i ON i.cart_id = c.id
		WHERE c.id = ?
		ORDER BY i.product_id`, id)
	if err != nil {
		return Cart{}, err
	}
	defer rows.Close()
	cart := Cart{Items: []CartItem{}}
	found := false
	for rows.Next() {
		var product, quantity sql.NullInt64
		if err := rows.Scan(&cart.ShoppingCartID, &cart.CustomerID, &cart.CreatedAt, &cart.UpdatedAt,
			&product, &quantity); err != nil {
			return Cart{}, err
		}
		found = true
		if product.Valid {
			cart.Items = append(cart.Items, CartItem{ProductID: int(product.Int64), Quantity: int(quantity.Int64)})
		}
	}
	if err := rows.Err(); err != nil {
		return Cart{}, err
	}
	if !found {
		return Cart{}, ErrNotFound
	}
	return cart, nil
}

// AddItem runs in one transaction. SELECT ... FOR UPDATE locks only this
// cart's row, so concurrent changes to the same cart queue up (keeping the
// 50-item check correct) while different carts never wait for each other.
func (s *MySQLStore) AddItem(ctx context.Context, cartID, productID, quantity int) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var locked int
	if err = tx.QueryRowContext(ctx, `SELECT id FROM carts WHERE id = ? FOR UPDATE`, cartID).Scan(&locked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	var lines, already int
	if err = tx.QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(product_id = ?), 0) FROM cart_items WHERE cart_id = ?`,
		productID, cartID).Scan(&lines, &already); err != nil {
		return err
	}
	if already == 0 && lines >= maxItemsPerCart {
		return ErrCartFull
	}
	if _, err = tx.ExecContext(ctx, `
		INSERT INTO cart_items (cart_id, product_id, quantity) VALUES (?, ?, ?) AS new
		ON DUPLICATE KEY UPDATE quantity = cart_items.quantity + new.quantity, updated_at = CURRENT_TIMESTAMP(3)`,
		cartID, productID, quantity); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE carts SET updated_at = CURRENT_TIMESTAMP(3) WHERE id = ?`, cartID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *MySQLStore) CustomerCarts(ctx context.Context, customerID, limit int) ([]CartSummary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id, COUNT(i.product_id), c.created_at, c.updated_at
		FROM carts c LEFT JOIN cart_items i ON i.cart_id = c.id
		WHERE c.customer_id = ?
		GROUP BY c.id
		ORDER BY c.created_at DESC
		LIMIT ?`, customerID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CartSummary{}
	for rows.Next() {
		var cs CartSummary
		if err := rows.Scan(&cs.ShoppingCartID, &cs.ItemCount, &cs.CreatedAt, &cs.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, cs)
	}
	return out, rows.Err()
}

// Stats exposes the pool counters: WaitCount and WaitDuration show requests
// that had to wait for a free connection (pool too small for the load).
func (s *MySQLStore) Stats() map[string]any {
	st := s.db.Stats()
	return map[string]any{
		"max_open": st.MaxOpenConnections, "open": st.OpenConnections, "in_use": st.InUse,
		"idle": st.Idle, "wait_count": st.WaitCount, "wait_ms": st.WaitDuration.Milliseconds(),
		"max_idle_closed": st.MaxIdleClosed, "max_lifetime_closed": st.MaxLifetimeClosed,
		"server_max_connections": s.maxConnections,
	}
}

func (s *MySQLStore) Close() error { return s.db.Close() }

// isMySQLBusy reports errors that mean "the database is overloaded", which the
// API answers with 503 rather than 500: too many connections, lock wait timeout.
func isMySQLBusy(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && (me.Number == 1040 || me.Number == 1205 || me.Number == 1213)
}
