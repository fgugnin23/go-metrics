package repository

import (
	"context"
	"sync"

	models "github.com/fgugnin23/go-metrics/internal/model"
)

type MemStorage struct {
	mu             sync.RWMutex
	gaugeMetrics   map[string]float64
	counterMetrics map[string]int64
}

func NewMemStorage() *MemStorage {
	return &MemStorage{
		gaugeMetrics:   make(map[string]float64),
		counterMetrics: make(map[string]int64),
	}
}

func (storage *MemStorage) Update(_ context.Context, metric models.Metrics) (models.Metrics, error) {
	if err := metric.ValidateUpdate(); err != nil {
		return models.Metrics{}, err
	}
	storage.mu.Lock()
	defer storage.mu.Unlock()
	return storage.applyUpdate(metric), nil
}

func (storage *MemStorage) UpdateBatch(_ context.Context, metrics []models.Metrics) error {
	for _, metric := range metrics {
		if err := metric.ValidateUpdate(); err != nil {
			return err
		}
	}
	storage.mu.Lock()
	defer storage.mu.Unlock()
	for _, metric := range metrics {
		storage.applyUpdate(metric)
	}
	return nil
}

func (storage *MemStorage) applyUpdate(metric models.Metrics) models.Metrics {
	switch metric.MType {
	case models.Gauge:
		storage.gaugeMetrics[metric.ID] = *metric.Value
	case models.Counter:
		total := storage.counterMetrics[metric.ID] + *metric.Delta
		storage.counterMetrics[metric.ID] = total
		metric.Delta = &total
	}
	return metric
}

func (storage *MemStorage) Get(_ context.Context, metricType, name string) (models.Metrics, error) {
	storage.mu.RLock()
	defer storage.mu.RUnlock()
	metric := models.Metrics{MType: metricType, ID: name}
	switch metricType {
	case models.Gauge:
		value, ok := storage.gaugeMetrics[name]
		if !ok {
			return models.Metrics{}, models.ErrMetricNotFound
		}
		metric.Value = &value
	case models.Counter:
		value, ok := storage.counterMetrics[name]
		if !ok {
			return models.Metrics{}, models.ErrMetricNotFound
		}
		metric.Delta = &value
	default:
		return models.Metrics{}, models.ErrInvalidMetricType
	}
	return metric, nil
}

func (storage *MemStorage) List(_ context.Context) ([]models.Metrics, error) {
	storage.mu.RLock()
	defer storage.mu.RUnlock()
	metrics := make([]models.Metrics, 0, len(storage.gaugeMetrics)+len(storage.counterMetrics))
	for name, value := range storage.gaugeMetrics {
		metrics = append(metrics, models.Metrics{ID: name, MType: models.Gauge, Value: &value})
	}
	for name, delta := range storage.counterMetrics {
		metrics = append(metrics, models.Metrics{ID: name, MType: models.Counter, Delta: &delta})
	}
	return metrics, nil
}

func (storage *MemStorage) Restore(metrics []models.Metrics) error {
	if err := validateSnapshot(metrics); err != nil {
		return err
	}
	gauges := make(map[string]float64)
	counters := make(map[string]int64)
	for _, metric := range metrics {
		switch metric.MType {
		case models.Gauge:
			gauges[metric.ID] = *metric.Value
		case models.Counter:
			counters[metric.ID] = *metric.Delta
		}
	}
	storage.mu.Lock()
	defer storage.mu.Unlock()
	storage.gaugeMetrics = gauges
	storage.counterMetrics = counters
	return nil
}
