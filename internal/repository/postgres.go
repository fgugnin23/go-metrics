package repository

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	models "github.com/fgugnin23/go-metrics/internal/model"
	"github.com/fgugnin23/go-metrics/internal/retry"
	"github.com/fgugnin23/go-metrics/migrations"
)

type PostgresStorage struct {
	pool *pgxpool.Pool
}

func NewPostgresStorage(ctx context.Context, pool *pgxpool.Pool) (*PostgresStorage, error) {
	if err := migrations.Up(ctx, pool); err != nil {
		return nil, fmt.Errorf("apply PostgreSQL migrations: %w", err)
	}
	return &PostgresStorage{pool: pool}, nil
}

func (storage *PostgresStorage) Ping(ctx context.Context) error {
	err := retry.Do(ctx, retry.IsPostgresConnectionError, func() error { return storage.pool.Ping(ctx) })
	if err != nil {
		return fmt.Errorf("ping PostgreSQL: %w", err)
	}
	return nil
}

const upsertMetric = `INSERT INTO metrics (type, id, value, delta) VALUES ($1, $2, $3, $4)
		ON CONFLICT (type, id) DO UPDATE
		SET value = EXCLUDED.value, delta = metrics.delta + EXCLUDED.delta`

func (storage *PostgresStorage) Update(ctx context.Context, metric models.Metrics) (models.Metrics, error) {
	var value *float64
	var delta *int64
	err := storage.write(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, upsertMetric+" RETURNING value, delta",
			metric.MType, metric.ID, metric.Value, metric.Delta).Scan(&value, &delta)
	})
	if err != nil {
		return models.Metrics{}, fmt.Errorf("update metric %s/%s: %w", metric.MType, metric.ID, err)
	}
	metric.Value, metric.Delta = value, delta
	return metric, nil
}

func (storage *PostgresStorage) UpdateBatch(ctx context.Context, metrics []models.Metrics) error {
	if len(metrics) == 0 {
		return nil
	}

	ordered := slices.Clone(metrics)
	slices.SortStableFunc(ordered, func(a, b models.Metrics) int {
		if a.MType != b.MType {
			return strings.Compare(a.MType, b.MType)
		}
		return strings.Compare(a.ID, b.ID)
	})
	err := storage.write(ctx, func(tx pgx.Tx) error {
		var batch pgx.Batch
		for _, metric := range ordered {
			batch.Queue(upsertMetric, metric.MType, metric.ID, metric.Value, metric.Delta)
		}
		return tx.SendBatch(ctx, &batch).Close()
	})
	if err != nil {
		return fmt.Errorf("update metrics batch: %w", err)
	}
	return nil
}

func (storage *PostgresStorage) write(ctx context.Context, apply func(pgx.Tx) error) error {
	commitStarted := false
	retryable := func(err error) bool {
		if commitStarted {
			return retry.IsPostgresTransactionConflict(err)
		}
		return retry.IsTransientPostgresError(err)
	}
	return retry.Do(ctx, retryable, func() error {
		commitStarted = false
		tx, err := storage.pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin transaction: %w", err)
		}
		defer tx.Rollback(ctx)
		if err := apply(tx); err != nil {
			return err
		}

		commitStarted = true
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit transaction: %w", err)
		}
		return nil
	})
}

func (storage *PostgresStorage) Get(ctx context.Context, metricType, name string) (models.Metrics, error) {
	const query = `SELECT value, delta FROM metrics WHERE type = $1 AND id = $2`
	metric := models.Metrics{MType: metricType, ID: name}
	err := retry.Do(ctx, retry.IsTransientPostgresError, func() error {
		return storage.pool.QueryRow(ctx, query, metricType, name).Scan(&metric.Value, &metric.Delta)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		err = fmt.Errorf("%w: %w", models.ErrMetricNotFound, err)
	}
	if err != nil {
		return models.Metrics{}, fmt.Errorf("get metric %s/%s: %w", metricType, name, err)
	}
	return metric, nil
}

func (storage *PostgresStorage) List(ctx context.Context) ([]models.Metrics, error) {
	var metrics []models.Metrics
	err := retry.Do(ctx, retry.IsTransientPostgresError, func() error {
		rows, err := storage.pool.Query(ctx, `SELECT type, id, value, delta FROM metrics`)
		if err != nil {
			return err
		}
		metrics, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (models.Metrics, error) {
			var metric models.Metrics
			err := row.Scan(&metric.MType, &metric.ID, &metric.Value, &metric.Delta)
			return metric, err
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list metrics: %w", err)
	}
	return metrics, nil
}
