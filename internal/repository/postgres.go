package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	models "github.com/fgugnin23/go-metrics/internal/model"
)

type PostgresStorage struct {
	pool *pgxpool.Pool
}

func NewPostgresStorage(pool *pgxpool.Pool) *PostgresStorage {
	return &PostgresStorage{pool: pool}
}

func (storage *PostgresStorage) Update(ctx context.Context, metric models.Metrics) (models.Metrics, error) {
	const query = `INSERT INTO metrics (type, id, value, delta) VALUES ($1, $2, $3, $4)
		ON CONFLICT (type, id) DO UPDATE
		SET value = EXCLUDED.value, delta = metrics.delta + EXCLUDED.delta
		RETURNING value, delta`
	err := storage.pool.QueryRow(ctx, query, metric.MType, metric.ID, metric.Value, metric.Delta).Scan(&metric.Value, &metric.Delta)
	if err != nil {
		return models.Metrics{}, err
	}
	return metric, nil
}

func (storage *PostgresStorage) Get(ctx context.Context, metricType, name string) (models.Metrics, error) {
	const query = `SELECT value, delta FROM metrics WHERE type = $1 AND id = $2`
	metric := models.Metrics{MType: metricType, ID: name}
	err := storage.pool.QueryRow(ctx, query, metricType, name).Scan(&metric.Value, &metric.Delta)
	if errors.Is(err, pgx.ErrNoRows) {
		return models.Metrics{}, models.ErrMetricNotFound
	}
	if err != nil {
		return models.Metrics{}, err
	}
	return metric, nil
}

func (storage *PostgresStorage) List(ctx context.Context) ([]models.Metrics, error) {
	rows, err := storage.pool.Query(ctx, `SELECT type, id, value, delta FROM metrics`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (models.Metrics, error) {
		var metric models.Metrics
		err := row.Scan(&metric.MType, &metric.ID, &metric.Value, &metric.Delta)
		return metric, err
	})
}
