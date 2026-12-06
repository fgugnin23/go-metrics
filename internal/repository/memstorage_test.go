package repository

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	models "github.com/fgugnin23/go-metrics/internal/model"
)

func gauge(name string, value float64) models.Metrics {
	return models.Metrics{ID: name, MType: models.Gauge, Value: &value}
}

func counter(name string, delta int64) models.Metrics {
	return models.Metrics{ID: name, MType: models.Counter, Delta: &delta}
}

func TestMemStorage_UpdateAndGet(t *testing.T) {
	storage := NewMemStorage()
	for _, tt := range []struct{ update, want models.Metrics }{
		{gauge("x", 1.5), gauge("x", 1.5)},
		{counter("x", 2), counter("x", 2)},
		{gauge("x", 2.25), gauge("x", 2.25)},
		{counter("x", 3), counter("x", 5)},
	} {
		updated, err := storage.Update(t.Context(), tt.update)
		require.NoError(t, err)
		assert.Equal(t, tt.want, updated)
		got, err := storage.Get(t.Context(), tt.want.MType, "x")
		require.NoError(t, err)
		assert.Equal(t, tt.want, got)
	}
	got, err := storage.List(t.Context())
	require.NoError(t, err)
	assert.ElementsMatch(t, []models.Metrics{gauge("x", 2.25), counter("x", 5)}, got)
	_, err = storage.Get(t.Context(), models.Gauge, "unknown")
	assert.ErrorIs(t, err, models.ErrMetricNotFound)
}
