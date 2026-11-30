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
	var pingDatabase func(context.Context) error

	if cfg.DatabaseDSN != "" {
		pool, err := pgxpool.New(ctx, cfg.DatabaseDSN)
		if err != nil {
			return errors.New("invalid PostgreSQL connection settings (DATABASE_DSN or -d)")
		}
		defer pool.Close()
		pingDatabase = pool.Ping
	}

	server, err := newServer(cfg, logger, pingDatabase)
	if err != nil {
		return fmt.Errorf("failed to restore metrics: %w", err)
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

func newServer(cfg config.Config, logger zerolog.Logger, pingDatabase func(context.Context) error) (*http.Server, error) {
	storage := repository.NewMemStorage()
	file := repository.NewFileStorage(cfg.FileStoragePath)
	if cfg.Restore {
		metrics, err := file.Load()
		if err != nil {
			return nil, err
		}
		if err := storage.Restore(metrics); err != nil {
			return nil, err
		}
	}
	metricsService := service.NewPersistentMetricsService(storage, file, cfg.StoreInterval == 0)
	server := &http.Server{
		Addr:     cfg.RunAddr,
		Handler:  handler.NewRouterWithDatabase(metricsService, logger, pingDatabase),
		ErrorLog: log.New(infoLogWriter{logger: logger}, "", 0),
	}
	if cfg.StoreInterval > 0 {
		go savePeriodically(cfg.StoreInterval, metricsService.Save, logger)
	}
	return server, nil
}

func savePeriodically(interval time.Duration, save func() error, logger zerolog.Logger) {
	for {
		time.Sleep(interval)
		if err := save(); err != nil {
			logger.Info().Err(err).Msg("failed to save metrics; will retry after the interval")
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
