package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	models "github.com/fgugnin23/go-metrics/internal/model"
)

func (handler MetricsHandler) UpdateJSON(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	var metric models.Metrics
	if err := decodeJSON(r.Body, &metric); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if err := metric.ValidateUpdate(); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	metric, err := handler.service.UpdateMetric(r.Context(), metric)
	if err != nil {
		handler.writeServiceError(w, err)
		return
	}

	handler.writeMetricJSON(w, metric)
}

func (handler MetricsHandler) UpdateBatchJSON(w http.ResponseWriter, r *http.Request) {
	var metrics []models.Metrics
	if err := decodeJSON(r.Body, &metrics); err != nil || metrics == nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	for _, metric := range metrics {
		if err := metric.ValidateUpdate(); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	if err := handler.service.UpdateMetrics(r.Context(), metrics); err != nil {
		handler.writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (handler MetricsHandler) GetJSON(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	var metric models.Metrics
	if err := decodeJSON(r.Body, &metric); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	metric, err := handler.service.GetMetric(r.Context(), metric.MType, metric.ID)
	if err != nil {
		handler.writeServiceError(w, err)
		return
	}

	handler.writeMetricJSON(w, metric)
}

func decodeJSON(body io.Reader, target any) error {
	decoder := json.NewDecoder(body)
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("request body must contain a single JSON value")
	}
	return nil
}

func (handler MetricsHandler) writeMetricJSON(w http.ResponseWriter, metric models.Metrics) {
	body, err := json.Marshal(metric)
	if err != nil {
		handler.logger.Info().Err(err).Msg("error when encoding metric")
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
