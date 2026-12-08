package repository

import (
	"fmt"
	"math"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	models "github.com/fgugnin23/go-metrics/internal/model"
	"github.com/fgugnin23/go-metrics/migrations"
)

func TestPostgresPersistence(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_DSN to run the PostgreSQL integration test")
	}
	admin, err := pgxpool.New(t.Context(), dsn)
	require.NoError(t, err)
	defer admin.Close()

	schema := fmt.Sprintf("metrics_test_%d", time.Now().UnixNano())
	_, err = admin.Exec(t.Context(), "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	defer func() {
		_, err := admin.Exec(t.Context(), "DROP SCHEMA "+schema+" CASCADE")
		assert.NoError(t, err)
	}()
	cfg := admin.Config()
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	openStore := func(t *testing.T) *PostgresStorage {
		t.Helper()
		pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
		require.NoError(t, err)
		t.Cleanup(pool.Close)
		require.NoError(t, migrations.Up(t.Context(), pool))
		require.Zero(t, pool.Stat().AcquiredConns())
		return NewPostgresStorage(pool)
	}

	const updates = 64
	t.Run("first startup and concurrent writes", func(t *testing.T) {
		store := openStore(t)
		for _, value := range []float64{1.25, 0} {
			want := gauge("shared", value)
			got, err := store.Update(t.Context(), want)
			require.NoError(t, err)
			require.Equal(t, want, got)
		}

		var wg sync.WaitGroup
		totals := make([]int64, updates)
		for i := range totals {
			wg.Add(1)
			go func() {
				defer wg.Done()
				metric, err := store.Update(t.Context(), counter("shared", 1))
				if assert.NoError(t, err) && assert.NotNil(t, metric.Delta) {
					totals[i] = *metric.Delta
				}
			}()
		}
		wg.Wait()
		slices.Sort(totals)
		for i, total := range totals {
			require.Equal(t, int64(i+1), total)
		}
	})
	t.Run("reopen and reapply migrations", func(t *testing.T) {
		store := openStore(t)
		metric, err := store.Get(t.Context(), models.Counter, "shared")
		require.NoError(t, err)
		assert.Equal(t, counter("shared", updates), metric)
		all, err := store.List(t.Context())
		require.NoError(t, err)
		assert.ElementsMatch(t, []models.Metrics{gauge("shared", 0), counter("shared", updates)}, all)
		_, err = store.Get(t.Context(), models.Gauge, "missing")
		assert.ErrorIs(t, err, models.ErrMetricNotFound)
	})
	t.Run("concurrent batches and single updates", func(t *testing.T) {
		testConcurrentBatchUpdates(t, openStore(t))
	})
	t.Run("repeated keys in request order", func(t *testing.T) {
		store := openStore(t)
		err := store.UpdateBatch(t.Context(), []models.Metrics{
			gauge("ordered", 1.5), counter("ordered", 2), gauge("ordered", 0), counter("ordered", -1),
		})
		require.NoError(t, err)
		for _, want := range []models.Metrics{gauge("ordered", 0), counter("ordered", 1)} {
			got, err := store.Get(t.Context(), want.MType, want.ID)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		}
	})
	t.Run("SQL error rolls back the whole batch", func(t *testing.T) {
		store := openStore(t)
		full := counter("z-overflow", math.MaxInt64)
		_, err := store.Update(t.Context(), full)
		require.NoError(t, err)
		err = store.UpdateBatch(t.Context(), []models.Metrics{counter("a-rollback", 1), counter(full.ID, 1)})
		require.Error(t, err)
		_, err = store.Get(t.Context(), models.Counter, "a-rollback")
		assert.ErrorIs(t, err, models.ErrMetricNotFound)
		got, err := store.Get(t.Context(), full.MType, full.ID)
		require.NoError(t, err)
		assert.Equal(t, full, got)
	})
}
