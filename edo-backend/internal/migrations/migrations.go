// Package migrations applies the versioned SQL schema. The files are compiled into the binary.
//
// Add a file sql/NNNNN_description.sql with "-- +goose Up" / "-- +goose Down" sections.
// A released migration is never edited; a fix is always a new file. Don't qualify table
// names: the pool's search_path (datasource.schema) decides the schema.
package migrations

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
	"github.com/pressly/goose/v3/lock"

	"edo-backend/internal/db"
)

//go:embed sql/*.sql
var files embed.FS

// Runner applies, rolls back and reports migrations in one schema.
type Runner struct {
	provider *goose.Provider
	sqlDB    *sql.DB
}

// New prepares a runner; history is kept in <schema>.goose_db_version. A PostgreSQL
// advisory lock is held while migrating, so two instances starting together do not collide.
func New(ctx context.Context, pool *pgxpool.Pool, schema string) (*Runner, error) {
	if schema == "" {
		schema = "public"
	}
	sqlFS, err := fs.Sub(files, "sql")
	if err != nil {
		return nil, err
	}
	// goose creates its history table before migration 1, so a non-default schema must exist first.
	if schema != "public" {
		if _, err := pool.Exec(ctx, "create schema if not exists "+pgx.Identifier{schema}.Sanitize()); err != nil {
			return nil, fmt.Errorf("create schema %s: %w", schema, err)
		}
	}
	store, err := database.NewStore(database.DialectPostgres, schema+".goose_db_version")
	if err != nil {
		return nil, err
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, err
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	provider, err := goose.NewProvider("", sqlDB, sqlFS, goose.WithStore(store), goose.WithSessionLocker(locker))
	if err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("goose provider: %w", err)
	}
	return &Runner{provider: provider, sqlDB: sqlDB}, nil
}

func (r *Runner) Close() { r.sqlDB.Close() }

// Up applies all pending migrations.
// Afterwards every table a migration added gets the data_change triggers.
func (r *Runner) Up(ctx context.Context) error {
	ctx = db.WithActor(ctx, db.Actor{Source: db.SourceSystem, Request: "migration"})
	results, err := r.provider.Up(ctx)
	for _, res := range results {
		slog.Info("migration applied", "version", res.Source.Version, "file", res.Source.Path, "duration", res.Duration)
	}
	if err != nil {
		return fmt.Errorf("migrations: %w", err)
	}
	return r.attachChangeLog(ctx)
}

// attachChangeLog puts the data_change triggers on tables that lack them (migration 20).
func (r *Runner) attachChangeLog(ctx context.Context) error {
	var exists bool
	if err := r.sqlDB.QueryRowContext(ctx,
		`select to_regprocedure('edo_data_change_attach()') is not null`).Scan(&exists); err != nil || !exists {
		return err
	}
	var n int
	if err := r.sqlDB.QueryRowContext(ctx, `select edo_data_change_attach()`).Scan(&n); err != nil {
		return fmt.Errorf("migrations: attach data_change triggers: %w", err)
	}
	if n > 0 {
		slog.Info("data_change log switched on", "tables", n)
	}
	return nil
}

// UpTo applies the pending migrations up to and including version; tests use it to load
// data in an older shape before a data migration runs.
func (r *Runner) UpTo(ctx context.Context, version int64) error {
	if _, err := r.provider.UpTo(ctx, version); err != nil {
		return fmt.Errorf("migrations: %w", err)
	}
	return nil
}

// Down rolls back the latest applied migration.
func (r *Runner) Down(ctx context.Context) error {
	res, err := r.provider.Down(ctx)
	if err != nil {
		return fmt.Errorf("migrations: %w", err)
	}
	slog.Info("migration rolled back", "version", res.Source.Version, "file", res.Source.Path)
	return nil
}

// Pending reports how many migrations are not applied yet.
func (r *Runner) Pending(ctx context.Context) (int, error) {
	statuses, err := r.provider.Status(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, s := range statuses {
		if s.State == goose.StatePending {
			n++
		}
	}
	return n, nil
}

// Status lists every migration with its state.
func (r *Runner) Status(ctx context.Context) ([]*goose.MigrationStatus, error) {
	return r.provider.Status(ctx)
}
