// Package schema brings the PostgreSQL database of any Coolify v4 release to the schema of this release. It replaces
// `php artisan migrate`: the migrations of database/migrations have the names, rows and batches of the PHP ones in the
// table "migrations", so PHP and Go can take over from each other. README.md tells how to add a migration.
package schema

import (
	"context"
	"database/sql"
	"net/url"
	"slices"
	"time"

	"app/database/migrations"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
)

// lockKey is the advisory lock of one migration run in a database.
const lockKey = 0x636f6f6c696679 // "coolify"

const deadlockAttempts = 3

// Open connects to the database that Migrator changes. PHP stores times in UTC and without parts of a second.
//
// db.Migrator takes its lock with a query in a transaction that stays idle for the whole run. With the extended protocol
// that query keeps its snapshot, and CREATE INDEX CONCURRENTLY waits for all older snapshots, so the run waits for
// itself. The simple protocol keeps no snapshot. It writes []byte as bytea, so a migration passes JSON as a string.
// Remove it when go.laravel.com takes the lock without a snapshot.
func Open(address string) (*db.DB, error) {
	parsed, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	query := parsed.Query()
	query.Set("default_query_exec_mode", "simple_protocol")
	parsed.RawQuery = query.Encode()
	return db.Open(db.Config{URL: parsed.String(), TimePrecision: time.Second, Init: []string{"SET TIME ZONE 'UTC'"}}, postgres.Driver)
}

// Migrator runs the migrations.
type Migrator struct {
	DB *db.DB
	migrations.Services
	// until leaves out the migrations after this name. Empty runs all of them.
	until string
}

// Run applies the pending migrations. It waits for another run in the same database.
func (m *Migrator) Run(ctx context.Context) error {
	unlock, err := m.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	list := migrations.All
	if m.until != "" {
		list = slices.DeleteFunc(slices.Clone(list), func(item db.Migration) bool { return item.Name > m.until })
	}
	migrator := db.Migrator{DB: m.DB, Migrations: list, Starting: func(name string) { m.Log("%s", name) }}
	total := 0
	err = m.retry(ctx, func() error {
		// The migrations before the one that failed keep their rows, so the next attempt goes on there.
		count, err := migrator.Migrate(migrations.With(ctx, m.Services))
		total += count
		return err
	})
	if err == nil && total == 0 {
		m.Log("Nothing to migrate.")
	}
	return err
}

// lock comes before the lock of db.Migrator, which waits inside a statement. CREATE INDEX CONCURRENTLY waits for every
// open statement, so the run that builds an index and the run that waits for that lock would wait for each other.
func (m *Migrator) lock(ctx context.Context) (unlock func(), err error) {
	conn, err := m.DB.Pool().Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			conn.Close()
		}
	}()
	for waiting := false; ; waiting = true {
		var locked bool
		if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", int64(lockKey)).Scan(&locked); err != nil {
			return nil, err
		}
		if locked {
			return func() {
				conn.ExecContext(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", int64(lockKey))
				conn.Close()
			}, nil
		}
		if !waiting {
			m.Log("Another container migrates this database. Waiting for it.")
		}
		if err := sleep(ctx, time.Second); err != nil {
			return nil, err
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// retry starts the run again that PostgreSQL ended because of a deadlock with another session, as start:migration does.
func (m *Migrator) retry(ctx context.Context, fn func() error) error {
	for attempt := 1; ; attempt++ {
		err := fn()
		if attempt == deadlockAttempts || db.FailureOf(err) != db.Deadlock {
			return err
		}
		m.Log("Migration deadlocked with another database session, retrying (%d/%d).", attempt, deadlockAttempts)
		if err := sleep(ctx, time.Duration(attempt)*5*time.Second); err != nil {
			return err
		}
	}
}

// Names returns all migrations in the order of Laravel.
func Names() []string {
	names := make([]string, len(migrations.All))
	for i, item := range migrations.All {
		names[i] = item.Name
	}
	return names
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Batches gives the batch of each migration that ran, or nil when the database has no table for them.
func Batches(ctx context.Context, db querier) (map[string]int, error) {
	var found bool
	if err := db.QueryRowContext(ctx, "SELECT to_regclass('migrations') IS NOT NULL").Scan(&found); err != nil || !found {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, "SELECT migration, batch FROM migrations")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ran := map[string]int{}
	for rows.Next() {
		var name string
		var batch int
		if err := rows.Scan(&name, &batch); err != nil {
			return nil, err
		}
		ran[name] = batch
	}
	return ran, rows.Err()
}
