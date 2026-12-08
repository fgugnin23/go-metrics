package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	config "github.com/fgugnin23/go-metrics/internal/config/server"
	"github.com/fgugnin23/go-metrics/internal/handler"
	"github.com/fgugnin23/go-metrics/internal/repository"
	"github.com/fgugnin23/go-metrics/internal/service"
	"github.com/fgugnin23/go-metrics/migrations"
)

func main() {
	logger := zerolog.New(os.Stderr).Level(zerolog.InfoLevel).With().Timestamp().Logger()

	cfg, err := config.Parse(os.Args[1:], os.LookupEnv)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		logger.Info().Err(err).Msg("invalid server configuration")
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err = run(ctx, cfg, logger)
	stop()
	if err != nil {
		logger.Info().Err(err).Msg("server stopped")
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config.Config, logger zerolog.Logger) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var pool *pgxpool.Pool
	if cfg.DatabaseDSN != "" {
		var err error
		pool, err = pgxpool.New(ctx, cfg.DatabaseDSN)
		if err != nil {
			return errors.New("invalid PostgreSQL connection settings (DATABASE_DSN or -d)")
		}
		defer pool.Close()
		if err := migrations.Up(ctx, pool); err != nil {
			return fmt.Errorf("apply PostgreSQL migrations: %w", err)
		}
	}

	server, err := newServer(ctx, cfg, logger, pool)
	if err != nil {
		return err
	}
	defer server.Close()

	logger.Info().Str("address", cfg.RunAddr).Msg("started server")
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.ListenAndServe() }()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	}
}

func newServer(ctx context.Context, cfg config.Config, logger zerolog.Logger, pool *pgxpool.Pool) (*http.Server, error) {
	var metricsService *service.MetricsService
	var pingDatabase func(context.Context) error
	switch {
	case pool != nil:
		storage := repository.NewPostgresStorage(pool)
		metricsService = service.NewMetricsService(storage)
		pingDatabase = storage.Ping
	case cfg.FileStoragePath != "":
		storage := repository.NewMemStorage()
		file := repository.NewFileStorage(cfg.FileStoragePath)
		if cfg.Restore {
			metrics, err := file.Load()
			if err != nil {
				return nil, fmt.Errorf("restore metrics: %w", err)
			}
			if err := storage.Restore(metrics); err != nil {
				return nil, fmt.Errorf("restore metrics: %w", err)
			}
		}
		metricsService = service.NewPersistentMetricsService(storage, file, cfg.StoreInterval == 0)
		if cfg.StoreInterval > 0 {
			go savePeriodically(ctx, cfg.StoreInterval, metricsService.Save, logger)
		}
	default:
		metricsService = service.NewMetricsService(repository.NewMemStorage())
	}
	return &http.Server{
		Addr:     cfg.RunAddr,
		Handler:  handler.NewRouterWithDatabase(metricsService, logger, pingDatabase),
		ErrorLog: log.New(infoLogWriter{logger: logger}, "", 0),
	}, nil
}

func savePeriodically(ctx context.Context, interval time.Duration, save func(context.Context) error, logger zerolog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := save(ctx); err != nil {
				logger.Info().Err(err).Msg("failed to save metrics; will retry after the interval")
			}
		}
	}
}

type infoLogWriter struct {
	logger zerolog.Logger
}

func (w infoLogWriter) Write(p []byte) (int, error) {
	w.logger.Info().Msg(strings.TrimSuffix(string(p), "\n"))
	return len(p), nil
}
