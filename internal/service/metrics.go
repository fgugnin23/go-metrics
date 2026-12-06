package service

import (
	"context"
	"sync"

	models "github.com/fgugnin23/go-metrics/internal/model"
)

type Storage interface {
	Update(ctx context.Context, metric models.Metrics) (models.Metrics, error)
	Get(ctx context.Context, metricType, name string) (models.Metrics, error)
	List(ctx context.Context) ([]models.Metrics, error)
}

type SnapshotWriter interface {
	Save([]models.Metrics) error
}

type MetricsService struct {
	storage      Storage
	writer       SnapshotWriter
	saveOnUpdate bool
	saveMu       sync.Mutex
}

func NewMetricsService(storage Storage) *MetricsService {
	return &MetricsService{storage: storage}
}

func NewPersistentMetricsService(storage Storage, writer SnapshotWriter, saveOnUpdate bool) *MetricsService {
	return &MetricsService{storage: storage, writer: writer, saveOnUpdate: saveOnUpdate}
}

func (service *MetricsService) Save(ctx context.Context) error {
	if service.writer == nil {
		return nil
	}
	service.saveMu.Lock()
	defer service.saveMu.Unlock()
	metrics, err := service.storage.List(ctx)
	if err != nil {
		return err
	}
	return service.writer.Save(metrics)
}

func (service *MetricsService) UpdateMetric(ctx context.Context, metric models.Metrics) (models.Metrics, error) {
	if err := validateMetric(metric.MType, metric.ID); err != nil {
		return models.Metrics{}, err
	}

	metric.Hash = ""
	switch metric.MType {
	case models.Gauge:
		if metric.Value == nil {
			return models.Metrics{}, models.ErrInvalidMetricValue
		}
		metric.Delta = nil
	case models.Counter:
		if metric.Delta == nil {
			return models.Metrics{}, models.ErrInvalidMetricValue
		}
		metric.Value = nil
	}

	updated, err := service.storage.Update(ctx, metric)
	if err != nil {
		return models.Metrics{}, err
	}
	if service.saveOnUpdate {
		if err := service.Save(ctx); err != nil {
			return models.Metrics{}, err
		}
	}
	return updated, nil
}

func (service *MetricsService) GetMetric(ctx context.Context, metricType, name string) (models.Metrics, error) {
	if err := validateMetric(metricType, name); err != nil {
		return models.Metrics{}, err
	}

	return service.storage.Get(ctx, metricType, name)
}

func (service *MetricsService) ListMetrics(ctx context.Context) ([]models.Metrics, error) {
	return service.storage.List(ctx)
}

func validateMetric(metricType, name string) error {
	if metricType != models.Gauge && metricType != models.Counter {
		return models.ErrInvalidMetricType
	}
	if name == "" {
		return models.ErrInvalidMetricName
	}

	return nil
}
