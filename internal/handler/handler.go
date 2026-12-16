package handler

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog"

	models "github.com/fgugnin23/go-metrics/internal/model"
)

type MetricsService interface {
	UpdateMetric(ctx context.Context, metric models.Metrics) (models.Metrics, error)
	UpdateMetrics(ctx context.Context, metrics []models.Metrics) error
	GetMetric(ctx context.Context, metricType, name string) (models.Metrics, error)
	ListMetrics(ctx context.Context) ([]models.Metrics, error)
}

type MetricsHandler struct {
	service MetricsService
	logger  zerolog.Logger
}

func NewMetricsHandler(service MetricsService, logger zerolog.Logger) MetricsHandler {
	return MetricsHandler{service: service, logger: logger}
}

func (handler MetricsHandler) MainPage(w http.ResponseWriter, r *http.Request) {
	metrics, err := handler.service.ListMetrics(r.Context())
	if err != nil {
		handler.writeServiceError(w, err)
		return
	}

	var page bytes.Buffer
	if err := renderMetricsPage(&page, newMetricsPageData(metrics)); err != nil {
		handler.logger.Info().Err(err).Msg("error when rendering main page")
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(page.Bytes())
}

func (handler MetricsHandler) Update(w http.ResponseWriter, r *http.Request) {
	metricType := chi.URLParam(r, "metric_type")
	metricName := chi.URLParam(r, "metric_name")
	rawMetricValue := chi.URLParam(r, "metric_value")

	metric := models.Metrics{ID: metricName, MType: metricType}
	switch metricType {
	case models.Gauge:
		value, err := strconv.ParseFloat(rawMetricValue, 64)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		metric.Value = &value
	case models.Counter:
		value, err := strconv.ParseInt(rawMetricValue, 10, 64)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		metric.Delta = &value
	}

	if _, err := handler.service.UpdateMetric(r.Context(), metric); err != nil {
		handler.writeServiceError(w, err)
	}
}

func (handler MetricsHandler) Get(w http.ResponseWriter, r *http.Request) {
	metricType := chi.URLParam(r, "metric_type")
	metricName := chi.URLParam(r, "metric_name")

	metric, err := handler.service.GetMetric(r.Context(), metricType, metricName)
	if err != nil {
		handler.writeServiceError(w, err)
		return
	}

	var body string

	switch metric.MType {
	case models.Gauge:
		body = strconv.FormatFloat(*metric.Value, 'f', -1, 64)
	case models.Counter:
		body = strconv.FormatInt(*metric.Delta, 10)
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

func (handler MetricsHandler) writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, models.ErrInvalidMetricType), errors.Is(err, models.ErrInvalidMetricValue):
		w.WriteHeader(http.StatusBadRequest)
	case errors.Is(err, models.ErrInvalidMetricName), errors.Is(err, models.ErrMetricNotFound):
		w.WriteHeader(http.StatusNotFound)
	default:
		handler.logger.Info().Err(err).Msg("unexpected service error")
		w.WriteHeader(http.StatusInternalServerError)
	}
}
