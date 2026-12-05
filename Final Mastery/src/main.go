// Command albumstore is the CS6650 ChaosArena v1-album-store service.
//
// Configuration is by environment variable (see loadConfig). BACKEND=aws uses
// DynamoDB + S3; BACKEND=local (the default) uses memory + a local directory,
// so the whole contract can be exercised on a laptop without AWS.
package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"syscall"
	"time"

	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type Config struct {
	Port          string
	Backend       string // "aws" or "local"
	Region        string
	AlbumsTable   string
	CountersTable string
	PhotosTable   string
	Bucket        string
	DirectURLs    bool   // photo URL = public S3 URL (else this service's /files route)
	PublicBaseURL string // base for /files URLs, e.g. the load balancer's address
	SpoolDir      string
	DataDir       string // local backend only
	Workers       int
	QueueSize     int
	MaxUpload     int64
	LogAll        bool
	LogPhases     bool // per-upload timing breakdown (body/seq/put, wait/s3/finish)
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return def
}

func loadConfig() Config {
	port := env("PORT", "8080")
	return Config{
		Port:          port,
		Backend:       env("BACKEND", "local"),
		Region:        env("AWS_REGION", "us-west-2"),
		AlbumsTable:   env("ALBUMS_TABLE", "album-store-albums"),
		CountersTable: env("COUNTERS_TABLE", "album-store-counters"),
		PhotosTable:   env("PHOTOS_TABLE", "album-store-photos"),
		Bucket:        env("BUCKET", ""),
		DirectURLs:    env("DIRECT_URLS", "false") == "true",
		PublicBaseURL: env("PUBLIC_BASE_URL", "http://localhost:"+port),
		SpoolDir:      env("SPOOL_DIR", os.TempDir()+"/albumstore-spool"),
		DataDir:       env("DATA_DIR", os.TempDir()+"/albumstore-data"),
		Workers:       envInt("WORKERS", 16*runtime.NumCPU()),
		QueueSize:     envInt("QUEUE_SIZE", 100000),
		MaxUpload:     int64(envInt("MAX_UPLOAD_MB", 256)) << 20,
		LogAll:        env("LOG_ALL", "false") == "true",
		LogPhases:     env("LOG_PHASES", "true") == "true",
	}
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg := loadConfig()
	if err := os.MkdirAll(cfg.SpoolDir, 0o755); err != nil {
		log.Error("spool dir", "err", err)
		os.Exit(1)
	}

	ctx := context.Background()
	var (
		st Store
		bl Blob
	)
	switch cfg.Backend {
	case "aws":
		// One pooled HTTP client for DynamoDB and S3; the SDK default of 10 idle
		// connections per host forces new TLS handshakes under concurrency.
		hc := awshttp.NewBuildableClient().WithTransportOptions(func(t *http.Transport) {
			t.MaxIdleConns = 2048
			t.MaxIdleConnsPerHost = 1024
			t.IdleConnTimeout = 90 * time.Second
		}).WithDialerOptions(func(d *net.Dialer) { d.KeepAlive = 30 * time.Second })
		awsCfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(cfg.Region), config.WithHTTPClient(hc))
		if err != nil {
			log.Error("aws config", "err", err)
			os.Exit(1)
		}
		st = NewDynamoStore(dynamodb.NewFromConfig(awsCfg), cfg.AlbumsTable, cfg.CountersTable, cfg.PhotosTable)
		bl = NewS3Blob(s3.NewFromConfig(awsCfg), cfg.Bucket, cfg.Region, cfg.DirectURLs, cfg.PublicBaseURL)
	default:
		st = NewMemStore()
		bl = NewDiskBlob(cfg.DataDir, cfg.PublicBaseURL)
	}

	srv := NewServer(st, bl, cfg, log)
	srv.StartWorkers(cfg.Workers)
	srv.Recover(ctx)

	hs := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second, // longer than the ALB's idle timeout
	}
	go func() {
		log.Info("listening", "port", cfg.Port, "backend", cfg.Backend, "workers", cfg.Workers)
		if err := hs.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("listen", "err", err)
			os.Exit(1)
		}
	}()

	// On SIGTERM stop taking requests and give queued photos time to finish;
	// anything left stays in the spool directory and is recovered on restart.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	<-sig
	shCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = hs.Shutdown(shCtx)
	for srv.pending.Load() > 0 && shCtx.Err() == nil {
		time.Sleep(100 * time.Millisecond)
	}
	log.Info("stopped", "pending", srv.pending.Load())
}
