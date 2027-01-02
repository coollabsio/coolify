package schema

import (
	"context"
	"database/sql"
	_ "embed"
	"slices"
	"time"

	"app/database/migrations"
	"app/internal/database"
	"app/internal/sqltext"

	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
)

// baseline is the schema of a new SQLite database, with the names of the migrations that it contains. internal/schema/baseline
// writes it. Later migrations run on it as on PostgreSQL, so each one must work on both.
//
//go:embed sqlite.sql
var baseline sqltext.SQL

// CreateSQLite makes the schema when the file is new, and then runs the migrations that the baseline does not contain. pool is the
// database of the package database for the same address.
func CreateSQLite(ctx context.Context, address string, pool *sqltext.DB, services migrations.Services) error {
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The savepoint takes the lock, so a second container waits here.
	if _, err := tx.ExecContext(ctx, "SAVEPOINT baseline"); err != nil {
		return err
	}
	var found bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='migrations')").Scan(&found); err != nil {
		return err
	}
	if !found {
		services.Log("Creating the SQLite database.")
		if _, err := tx.ExecContext(ctx, baseline); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	ran, err := Batches(ctx, pool)
	if err != nil {
		return err
	}
	pending := slices.ContainsFunc(migrations.All, func(m db.Migration) bool { return ran[m.Name] == 0 })
	if !pending {
		services.Log("Nothing to migrate.")
		return nil
	}
	conn, err := db.Open(db.Config{URL: address, TimePrecision: time.Second}, translated{sqlite.Driver, pool.Raw()})
	if err != nil {
		return err
	}
	migrator := db.Migrator{DB: conn, Migrations: migrations.All, Starting: func(name string) { services.Log("%s", name) }}
	// A migration that also writes with services uses a second connection, so both belong to one unit.
	_, err = migrator.Migrate(migrations.With(database.WithUnit(ctx), services))
	return err
}

// translated gives the migrations the pool of the package database, which understands the PostgreSQL statements in them.
type translated struct {
	db.Driver
	pool *sql.DB
}

func (t translated) Open(db.Config) (*sql.DB, db.Dialect, error) { return t.pool, db.SQLite, nil }
