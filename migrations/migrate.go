package migrations

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/fgugnin23/go-metrics/internal/retry"
)

//go:embed *.sql
var files embed.FS

func Up(ctx context.Context, pool *pgxpool.Pool) error {
	source, err := iofs.New(files, ".")
	if err != nil {
		return err
	}
	defer source.Close()

	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	var conn *sql.Conn
	err = retry.Do(ctx, retry.IsPostgresConnectionError, func() error {
		var err error
		conn, err = db.Conn(ctx)
		return err
	})
	if err != nil {
		return fmt.Errorf("connect to PostgreSQL for migrations: %w", err)
	}
	driver, err := postgres.WithConnection(ctx, conn, &postgres.Config{})
	if err != nil {
		conn.Close()
		return err
	}
	defer driver.Close()

	runner, err := migrate.NewWithInstance("iofs", source, "postgres", driver)
	if err != nil {
		return err
	}
	err = runner.Up()
	if errors.Is(err, migrate.ErrNoChange) {
		return nil
	}
	return err
}
