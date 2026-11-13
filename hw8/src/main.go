// cart-service: HW8 shopping cart API with a pluggable store.
//
//	STORE=mysql     MYSQL_DSN (or MYSQL_HOST/MYSQL_USER/MYSQL_PASSWORD/MYSQL_DB),
//	                DB_MAX_OPEN, DB_MAX_IDLE, DB_MAX_LIFETIME_S, DB_MAX_IDLE_TIME_S
//	STORE=dynamodb  DYNAMO_TABLE, DYNAMO_CUSTOMER_INDEX, AWS_REGION, DDB_MAX_IDLE_CONNS
//	                (DYNAMO_ENDPOINT for DynamoDB Local)
//	STORE=memory    the Week 5 in-memory baseline (one task only: nothing is shared)
//
// `cart-service healthcheck` calls GET /health locally and exits 0 or 1, for
// the ECS container health check (the distroless image has no curl).
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	port := env("PORT", "8080")
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck(port))
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store, err := openStore(ctx)
	if err != nil {
		slog.Error("opening store", "err", err)
		os.Exit(1)
	}
	defer store.Close()

	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.Use(gin.Recovery(), requestLog())
	api := &API{store: store, maxProductID: envInt("MAX_PRODUCT_ID", 100000),
		timeout: time.Duration(envInt("REQUEST_TIMEOUT_MS", 5000)) * time.Millisecond, task: taskInfo()}
	api.routes(router)

	srv := &http.Server{Addr: ":" + port, Handler: router, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("server", "err", err)
			os.Exit(1)
		}
	}()
	slog.Info("cart-service started", "store", store.Name(), "port", port, "pool", store.Stats())
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
}

func openStore(ctx context.Context) (Store, error) {
	switch s := env("STORE", "memory"); s {
	case "memory":
		return NewMemoryStore(), nil
	case "mysql":
		dsn := os.Getenv("MYSQL_DSN")
		if dsn == "" {
			cfg := mysql.NewConfig()
			cfg.Net, cfg.Addr = "tcp", env("MYSQL_HOST", "127.0.0.1")+":"+env("MYSQL_PORT", "3306")
			cfg.User, cfg.Passwd, cfg.DBName = env("MYSQL_USER", "root"), os.Getenv("MYSQL_PASSWORD"), env("MYSQL_DB", "carts")
			cfg.ParseTime = true
			cfg.Loc = time.UTC
			cfg.Timeout, cfg.ReadTimeout, cfg.WriteTimeout = 5*time.Second, 5*time.Second, 5*time.Second
			dsn = cfg.FormatDSN()
		}
		return NewMySQLStore(ctx, dsn, PoolConfig{
			MaxOpen:     envInt("DB_MAX_OPEN", 20),
			MaxIdle:     envInt("DB_MAX_IDLE", 20),
			MaxLifetime: time.Duration(envInt("DB_MAX_LIFETIME_S", 300)) * time.Second,
			MaxIdleTime: time.Duration(envInt("DB_MAX_IDLE_TIME_S", 120)) * time.Second,
		})
	case "dynamodb":
		// The SDK keeps only 10 idle connections per host by default. With more
		// concurrent requests than that, every extra request opens a new TLS
		// connection to DynamoDB: the HTTP equivalent of a too-small DB pool.
		idle := envInt("DDB_MAX_IDLE_CONNS", awshttp.DefaultHTTPTransportMaxIdleConnsPerHost)
		httpClient := awshttp.NewBuildableClient().WithTransportOptions(func(t *http.Transport) {
			t.MaxIdleConns, t.MaxIdleConnsPerHost = idle, idle
		})
		cfg, err := config.LoadDefaultConfig(ctx, config.WithHTTPClient(httpClient))
		if err != nil {
			return nil, err
		}
		client := dynamodb.NewFromConfig(cfg, func(o *dynamodb.Options) {
			if ep := os.Getenv("DYNAMO_ENDPOINT"); ep != "" { // DynamoDB Local, for development
				o.BaseEndpoint = &ep
			}
		})
		return NewDynamoStore(client, env("DYNAMO_TABLE", "shopping-carts"),
			env("DYNAMO_CUSTOMER_INDEX", "customer-index")), nil
	default:
		return nil, fmt.Errorf("STORE must be memory, mysql or dynamodb, got %q", s)
	}
}

// requestLog writes one JSON line per request, with the store time, so slow
// queries show up in CloudWatch Logs Insights.
func requestLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		if c.FullPath() == "/health" {
			return
		}
		slog.Info("request", "method", c.Request.Method, "route", c.FullPath(), "status", c.Writer.Status(),
			"ms", float64(time.Since(start).Microseconds())/1000, "store_ms", c.Writer.Header().Get("X-Store-Ms"))
	}
}

func healthcheck(port string) int {
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/health")
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func envInt(name string, fallback int) int {
	v := os.Getenv(name)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		slog.Error("bad integer setting", "name", name, "value", v)
		os.Exit(1)
	}
	return n
}

// TaskInfo identifies this ECS task and its Availability Zone (from the task
// metadata endpoint), so /stats can show which AZ a pool's numbers come from.
type TaskInfo struct{ ID, AZ string }

func taskInfo() TaskInfo {
	uri := os.Getenv("ECS_CONTAINER_METADATA_URI_V4")
	if uri == "" {
		return TaskInfo{ID: "local"}
	}
	client := http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(uri + "/task")
	if err != nil {
		return TaskInfo{}
	}
	defer resp.Body.Close()
	var md struct{ TaskARN, AvailabilityZone string }
	if json.NewDecoder(resp.Body).Decode(&md) != nil {
		return TaskInfo{}
	}
	id := md.TaskARN
	if i := strings.LastIndex(id, "/"); i >= 0 {
		id = id[i+1:]
	}
	return TaskInfo{ID: id, AZ: md.AvailabilityZone}
}
