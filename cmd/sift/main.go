// sift - a RAG (Retrieval-Augmented Generation) server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Arvintian/sift/internal/config"
	"github.com/Arvintian/sift/internal/llm"
	"github.com/Arvintian/sift/internal/object"
	"github.com/Arvintian/sift/internal/pipeline"
	"github.com/Arvintian/sift/internal/server"
	"github.com/Arvintian/sift/internal/service"
	"github.com/Arvintian/sift/internal/store"
	"github.com/Arvintian/sift/internal/vector"
)

func main() {
	configPath := flag.String("config", "config.yaml", "path to configuration file")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		fatal(err)
	}

	logger := newLogger(cfg.Log.Level, cfg.Server.Mode)
	slog.SetDefault(logger)

	if err := run(cfg, logger); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(cfg *config.Config, logger *slog.Logger) error {
	// --- infrastructure -----------------------------------------------------
	metaStore, err := openStore(cfg, logger)
	if err != nil {
		return err
	}
	vecStore, err := vector.New(vector.Options{
		Driver:     cfg.Vector.Driver,
		Endpoint:   cfg.Vector.Qdrant.Endpoint,
		APIKey:     cfg.Vector.Qdrant.APIKey,
		Collection: cfg.Vector.Qdrant.Collection,
		Dimension:  cfg.Vector.Qdrant.Dimension,
		PoolSize:   cfg.Vector.Qdrant.PoolSize,
	})
	if err != nil {
		return err
	}
	logger.Info("vector: "+cfg.Vector.Driver,
		"endpoint", cfg.Vector.Qdrant.Endpoint, "collection", cfg.Vector.Qdrant.Collection)
	objStore, err := openObjects(cfg)
	if err != nil {
		return err
	}
	factory := llm.NewFactory(metaStore)

	// --- pipeline -----------------------------------------------------------
	pipe := pipeline.New(metaStore, objStore, vecStore, factory, pipeline.Options{
		QueueSize:  cfg.Pipeline.QueueSize,
		NumWorkers: cfg.Pipeline.NumWorkers,
		BatchSize:  cfg.Embedding.BatchSize,
	}, logger)
	pipe.Start(context.Background())

	// --- services & HTTP -----------------------------------------------------
	services := service.New(service.Deps{
		Store:            metaStore,
		Vectors:          vecStore,
		Objects:          objStore,
		LLM:              factory,
		Pipeline:         pipe,
		Logger:           logger,
		MaxTopK:          cfg.Vector.MaxTopK,
		SearchMultiplier: cfg.Vector.SearchMultiplier,
		QA: service.QAServiceConfig{
			SystemPrompt:  cfg.QA.SystemPrompt,
			RewritePrompt: cfg.QA.RewritePrompt,
		},
	})
	srv := server.New(cfg, services, logger)

	// --- graceful shutdown ----------------------------------------------------
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() { errCh <- srv.Run() }()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		logger.Info("shutting down...")
	}

	_ = srv.Shutdown()
	pipe.Stop()
	_ = metaStore.Close()
	_ = vecStore.Close()
	return nil
}

// openStore opens the metadata store (GORM; sqlite or mysql).
func openStore(cfg *config.Config, logger *slog.Logger) (store.Store, error) {
	opts := store.GormOptions{
		Driver: cfg.Store.Driver,
		Debug:  cfg.Server.Mode == "debug",
	}
	switch cfg.Store.Driver {
	case store.DriverMySQL:
		opts.DSN = cfg.Store.MySQL.DSN
		if opts.DSN == "" {
			return nil, fmt.Errorf("store.mysql.dsn is required when driver is mysql")
		}
	default:
		opts.Driver = store.DriverSQLite
		dbPath := cfg.Store.SQLite.File
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("create sqlite dir: %w", err)
		}
		opts.DSN = dbPath
	}
	s, err := store.NewGormStore(opts)
	if err != nil {
		return nil, err
	}
	logger.Info("store: "+opts.Driver, "dsn", logDSN(cfg))
	return s, nil
}

// openObjects opens the raw-file object store (local filesystem or S3).
func openObjects(cfg *config.Config) (object.ObjectStore, error) {
	switch cfg.Object.Driver {
	case "s3":
		return object.NewS3Store(object.S3Options{
			Endpoint:  cfg.Object.S3.Endpoint,
			AccessKey: cfg.Object.S3.AccessKey,
			SecretKey: cfg.Object.S3.SecretKey,
			UseSSL:    cfg.Object.S3.UseSSL,
			Region:    cfg.Object.S3.Region,
			PathStyle: cfg.Object.S3.PathStyle,
			Bucket:    cfg.Object.S3.Bucket,
		})
	default:
		return object.NewLocalStore(cfg.Object.Local.Dir)
	}
}

// logDSN returns the store DSN with the mysql password masked.
func logDSN(cfg *config.Config) string {
	if cfg.Store.Driver != store.DriverMySQL {
		return cfg.Store.SQLite.File
	}
	dsn := cfg.Store.MySQL.DSN
	if at := strings.Index(dsn, "@"); at >= 0 {
		if colon := strings.LastIndex(dsn[:at], ":"); colon >= 0 {
			return dsn[:colon+1] + "****" + dsn[at:]
		}
	}
	return dsn
}

func newLogger(level, mode string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn", "error":
		lvl = slog.LevelWarn
	default:
		lvl = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lvl}
	if mode == "debug" {
		return slog.New(slog.NewTextHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, opts))
}

func fatal(err error) {
	slog.Error("fatal", "err", err)
	os.Exit(1)
}
