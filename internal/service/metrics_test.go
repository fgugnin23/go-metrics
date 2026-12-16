package service

import (
	"os"
	"path/filepath"
	"testing"

	models "github.com/fgugnin23/go-metrics/internal/model"
	"github.com/fgugnin23/go-metrics/internal/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMetricsService_UpdateAndGet(t *testing.T) {
	t.Parallel()

	service := NewMetricsService(repository.NewMemStorage())
	for _, tt := range []struct{ update, want models.Metrics }{
		{gauge("metric", 1.5), gauge("metric", 1.5)},
		{gauge("metric", 0), gauge("metric", 0)},
		{counter("metric", 2), counter("metric", 2)},
		{counter("metric", 3), counter("metric", 5)},
		{counter("metric", 0), counter("metric", 5)},
	} {
		updated, err := service.UpdateMetric(t.Context(), tt.update)
		require.NoError(t, err)
		assert.Equal(t, tt.want, updated)
	}

	gaugeMetric, err := service.GetMetric(t.Context(), models.Gauge, "metric")
	require.NoError(t, err)
	assert.Equal(t, gauge("metric", 0), gaugeMetric, "gauge перезаписывается, ноль является допустимым значением")

	counterMetric, err := service.GetMetric(t.Context(), models.Counter, "metric")
	require.NoError(t, err)
	assert.Equal(t, counter("metric", 5), counterMetric, "counter накапливается независимо от gauge с тем же именем")
}

func TestMetricsService_UpdateRejectsInvalidMetrics(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		metric models.Metrics
		err    error
	}{
		{name: "unknown type", metric: models.Metrics{ID: "metric", MType: "unknown"}, err: models.ErrInvalidMetricType},
		{name: "empty gauge name", metric: gauge("", 1), err: models.ErrInvalidMetricName},
		{name: "empty counter name", metric: counter("", 1), err: models.ErrInvalidMetricName},
		{name: "missing gauge value", metric: models.Metrics{ID: "metric", MType: models.Gauge}, err: models.ErrInvalidMetricValue},
		{name: "missing counter delta", metric: models.Metrics{ID: "metric", MType: models.Counter}, err: models.ErrInvalidMetricValue},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			storage := repository.NewMemStorage()
			want := []models.Metrics{gauge("metric", 10), counter("metric", 20)}
			require.NoError(t, storage.Restore(want))
			service := NewMetricsService(storage)

			_, err := service.UpdateMetric(t.Context(), test.metric)
			assert.ErrorIs(t, err, test.err)
			got, err := storage.List(t.Context())
			require.NoError(t, err)
			assert.ElementsMatch(t, want, got)
		})
	}
}

func TestMetricsService_GetErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		metricType string
		metricName string
		err        error
	}{
		{name: "unknown type", metricType: "unknown", metricName: "metric", err: models.ErrInvalidMetricType},
		{name: "empty gauge name", metricType: models.Gauge, err: models.ErrInvalidMetricName},
		{name: "empty counter name", metricType: models.Counter, err: models.ErrInvalidMetricName},
		{name: "missing gauge", metricType: models.Gauge, metricName: "missing", err: models.ErrMetricNotFound},
		{name: "missing counter", metricType: models.Counter, metricName: "missing", err: models.ErrMetricNotFound},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			service := NewMetricsService(repository.NewMemStorage())
			metric, err := service.GetMetric(t.Context(), test.metricType, test.metricName)

			assert.ErrorIs(t, err, test.err)
			assert.Empty(t, metric)
		})
	}
}

func TestMetricsService_ListMetrics(t *testing.T) {
	t.Parallel()

	storage := repository.NewMemStorage()
	service := NewMetricsService(storage)
	metrics, err := service.ListMetrics(t.Context())
	require.NoError(t, err)
	assert.Empty(t, metrics)

	want := []models.Metrics{
		gauge("Alloc", 1.5),
		gauge("Sys", 10),
		counter("PollCount", 3),
		counter("Errors", 0),
	}
	for _, metric := range want {
		_, err := service.UpdateMetric(t.Context(), metric)
		require.NoError(t, err)
	}

	metrics, err = service.ListMetrics(t.Context())
	require.NoError(t, err)
	assert.ElementsMatch(t, want, metrics)

	for _, metric := range metrics {
		if metric.Value != nil {
			*metric.Value = -1
		}
		if metric.Delta != nil {
			*metric.Delta = -1
		}
	}
	metrics, err = service.ListMetrics(t.Context())
	require.NoError(t, err)
	assert.ElementsMatch(t, want, metrics, "возвращённые значения не должны давать доступ к изменению хранилища")
}

func gauge(name string, value float64) models.Metrics {
	return models.Metrics{ID: name, MType: models.Gauge, Value: &value}
}

func counter(name string, value int64) models.Metrics {
	return models.Metrics{ID: name, MType: models.Counter, Delta: &value}
}

func TestPeriodicModeDefersSaving(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.json")
	file := repository.NewFileStorage(path)
	service := NewPersistentMetricsService(repository.NewMemStorage(), file, false)
	_, err := service.UpdateMetric(t.Context(), counter("count", 42))
	require.NoError(t, err)
	_, err = os.Stat(path)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.NoError(t, service.Save(t.Context()))
	saved, err := file.Load()
	require.NoError(t, err)
	assert.Equal(t, []models.Metrics{counter("count", 42)}, saved)
}
