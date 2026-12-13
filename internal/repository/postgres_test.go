package repository

import (
	"fmt"
	"math"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	models "github.com/fgugnin23/go-metrics/internal/model"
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
		store, err := NewPostgresStorage(t.Context(), pool)
		require.NoError(t, err)
		require.Zero(t, pool.Stat().AcquiredConns())
		return store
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
		assert.ErrorIs(t, err, pgx.ErrNoRows)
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
	t.Run("transaction retries", func(t *testing.T) {
		testPostgresTransactionRetries(t, openStore(t))
	})
}

func testPostgresTransactionRetries(t *testing.T, store *PostgresStorage) {
	ctx := t.Context()
	_, err := store.pool.Exec(ctx, `
		CREATE SEQUENCE write_attempt;
		CREATE FUNCTION fail_first_write() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF nextval('write_attempt') = 1 THEN
				RAISE EXCEPTION 'injected failure' USING ERRCODE = TG_ARGV[0];
			END IF;
			RETURN NEW;
		END;
		$$;
		CREATE TRIGGER transient_failure BEFORE INSERT ON metrics
			FOR EACH ROW WHEN (NEW.id IN ('retry-single', 'retry-z'))
			EXECUTE FUNCTION fail_first_write('08006');
		CREATE TRIGGER unique_failure BEFORE INSERT ON metrics
			FOR EACH ROW WHEN (NEW.id = 'retry-conflict')
			EXECUTE FUNCTION fail_first_write('23505');
		CREATE TRIGGER deadlock_failure BEFORE INSERT ON metrics
			FOR EACH ROW WHEN (NEW.id = 'deadlock-z')
			EXECUTE FUNCTION fail_first_write('deadlock_detected');
		CREATE CONSTRAINT TRIGGER serialization_failure AFTER INSERT ON metrics DEFERRABLE INITIALLY DEFERRED
			FOR EACH ROW WHEN (NEW.id = 'serialization-z')
			EXECUTE FUNCTION fail_first_write('serialization_failure');
		CREATE CONSTRAINT TRIGGER lost_commit AFTER INSERT ON metrics DEFERRABLE INITIALLY DEFERRED
			FOR EACH ROW WHEN (NEW.id IN ('commit-single', 'commit-z'))
			EXECUTE FUNCTION fail_first_write('08007');`)
	require.NoError(t, err)

	for _, tt := range []struct {
		name     string
		updates  []models.Metrics
		wantCode string
		attempts int64
	}{
		{"retry single", []models.Metrics{counter("retry-single", 3)}, "", 2},
		{"retry whole batch", []models.Metrics{counter("retry-a", 2), counter("retry-z", 5)}, "", 2},
		{"deadlock during batch", []models.Metrics{counter("deadlock-a", 2), counter("deadlock-z", 5)}, "", 2},
		{"serialization failure at commit", []models.Metrics{counter("serialization-a", 2), counter("serialization-z", 5)}, "", 2},
		{"unique violation", []models.Metrics{counter("retry-conflict", 1)}, "23505", 1},
		{"unknown single commit", []models.Metrics{counter("commit-single", 1)}, "08007", 1},
		{"unknown batch commit", []models.Metrics{counter("commit-a", 3), counter("commit-z", 4)}, "08007", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			_, err := store.pool.Exec(ctx, "SELECT setval('write_attempt', 1, false)")
			require.NoError(t, err)
			if len(tt.updates) == 1 {
				var result models.Metrics
				result, err = store.Update(ctx, tt.updates[0])
				if tt.wantCode == "" {
					assert.Equal(t, tt.updates[0], result)
				}
			} else {
				err = store.UpdateBatch(ctx, tt.updates)
			}
			if tt.wantCode != "" {
				var pgErr *pgconn.PgError
				require.ErrorAs(t, err, &pgErr)
				assert.Equal(t, tt.wantCode, pgErr.SQLState())
			} else {
				require.NoError(t, err)
				for _, want := range tt.updates {
					got, err := store.Get(ctx, want.MType, want.ID)
					require.NoError(t, err)
					assert.Equal(t, want, got)
				}
			}
			var attempts int64
			require.NoError(t, store.pool.QueryRow(ctx, "SELECT last_value FROM write_attempt").Scan(&attempts))
			assert.Equal(t, tt.attempts, attempts)
		})
	}
}
