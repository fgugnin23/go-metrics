package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/rs/zerolog"
)

type RouterConfig struct {
	PingDatabase func(context.Context) error
	Key          string
}

func NewRouter(service MetricsService, logger zerolog.Logger) *chi.Mux {
	return NewRouterWithConfig(service, logger, RouterConfig{})
}

func NewRouterWithDatabase(service MetricsService, logger zerolog.Logger, pingDatabase func(context.Context) error) *chi.Mux {
	return NewRouterWithConfig(service, logger, RouterConfig{PingDatabase: pingDatabase})
}

func NewRouterWithConfig(service MetricsService, logger zerolog.Logger, cfg RouterConfig) *chi.Mux {
	metrics := NewMetricsHandler(service, logger)

	router := chi.NewRouter()
	router.Use(requestLogger(logger))
	if cfg.Key != "" {
		router.Use(signatureMiddleware(cfg.Key))
	}
	router.Use(recoverer(logger), gzipMiddleware, middleware.StripSlashes)

	router.Get("/ping", databasePingHandler(cfg.PingDatabase))
	router.Post("/update", metrics.UpdateJSON)
	router.Post("/updates", metrics.UpdateBatchJSON)
	router.Post("/value", metrics.GetJSON)
	router.Post("/update/{metric_type}/{metric_name}/{metric_value}", metrics.Update)
	router.Get("/value/{metric_type}/{metric_name}", metrics.Get)
	router.Get("/", metrics.MainPage)

	return router
}

func databasePingHandler(pingDatabase func(context.Context) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if pingDatabase == nil {
			w.WriteHeader(http.StatusOK)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := pingDatabase(ctx); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}
