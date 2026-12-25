// Package schema brings the PostgreSQL database of any Coolify v4 release to the schema of this release. It replaces
// `php artisan migrate`: the same migrations with the same names, rows and batches in the table "migrations", so PHP and
// Go can take over from each other. README.md tells how to add a migration.
package schema

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"app/internal/apiwrite"
	"github.com/jackc/pgx/v5/pgconn"
)

//go:embed migrations/*.sql
var files embed.FS

// lockKey is the advisory lock of one migration run in a database.
const lockKey = 0x636f6f6c696679 // "coolify"

const deadlockAttempts = 3

// Migrator runs the migrations.
type Migrator struct {
	DB *sql.DB
	// Write has the key, the queue and the Redis cache for the migrations that change rows.
	Write *apiwrite.Service
	// Log gets one line for each migration and each problem that does not stop the run. The lines have no secrets.
	Log func(format string, args ...any)
	// until leaves out the migrations after this name. Empty runs all of them.
	until string
}

// Run applies the pending migrations. It waits for another run in the same database.
func (m *Migrator) Run(ctx context.Context) error {
	conn, err := m.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// The columns have no time zone, and PHP writes UTC.
	if _, err := conn.ExecContext(ctx, "SET TIME ZONE 'UTC'"); err != nil {
		return err
	}
	if err := m.lock(ctx, conn); err != nil {
		return err
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", int64(lockKey))

	pending, batch, err := m.pending(ctx, conn)
	if err != nil {
		return err
	}
	if len(pending) == 0 {
		m.Log("Nothing to migrate.")
		return nil
	}
	for _, name := range pending {
		start := time.Now()
		if err := m.retry(ctx, func() error { return m.migrate(ctx, conn, name, batch) }); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
		m.Log("%s (%s)", name, time.Since(start).Round(time.Millisecond))
	}
	return nil
}

// lock polls, because CREATE INDEX CONCURRENTLY waits for every open statement: a session that waits inside
// pg_advisory_lock() and the run that builds the index would wait for each other forever.
func (m *Migrator) lock(ctx context.Context, conn *sql.Conn) error {
	for waiting := false; ; waiting = true {
		var locked bool
		if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", int64(lockKey)).Scan(&locked); err != nil || locked {
			return err
		}
		if !waiting {
			m.Log("Another container migrates this database. Waiting for it.")
		}
		if err := sleep(ctx, time.Second); err != nil {
			return err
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

// retry starts a migration again that PostgreSQL ended because of a deadlock with another session, as start:migration does.
func (m *Migrator) retry(ctx context.Context, fn func() error) error {
	for attempt := 1; ; attempt++ {
		err := fn()
		var failure *pgconn.PgError
		if attempt == deadlockAttempts || !errors.As(err, &failure) || failure.Code != "40P01" {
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
	entries, err := files.ReadDir("migrations")
	if err != nil {
		panic(err)
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = strings.TrimSuffix(entry.Name(), ".sql")
	}
	return names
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

func (m *Migrator) pending(ctx context.Context, conn *sql.Conn) (names []string, batch int, err error) {
	// The table of DatabaseMigrationRepository::createRepository().
	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS "migrations" ("id" serial not null primary key, "migration" varchar(255) not null, "batch" integer not null)`); err != nil {
		return nil, 0, err
	}
	if err := conn.QueryRowContext(ctx, "SELECT coalesce(max(batch), 0) + 1 FROM migrations").Scan(&batch); err != nil {
		return nil, 0, err
	}
	ran, err := Batches(ctx, conn)
	if err != nil {
		return nil, 0, err
	}
	for _, name := range Names() {
		if m.until != "" && name > m.until {
			break
		}
		if ran[name] == 0 {
			names = append(names, name)
		}
	}
	return names, batch, nil
}

func (m *Migrator) migrate(ctx context.Context, conn *sql.Conn, name string, batch int) error {
	f, err := load(name)
	if err != nil {
		return err
	}
	record := func(db querier) error {
		_, err := db.ExecContext(ctx, "INSERT INTO migrations (migration, batch) VALUES ($1, $2)", name, batch)
		return err
	}
	r := &run{Migrator: m, ctx: ctx, name: name, db: conn, tolerant: f.tolerant}
	if !f.transaction {
		if err := r.steps(f.steps); err != nil {
			return err
		}
		return record(conn)
	}
	r.tx, err = conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer r.tx.Rollback()
	r.db = r.tx
	if err := r.steps(f.steps); err != nil {
		if !r.tolerate(err) {
			return err
		}
		r.tx.Rollback()
		return record(conn)
	}
	// Laravel records it after the commit. In one transaction, a crash between the two cannot run it twice.
	if err := record(r.tx); err != nil {
		return err
	}
	if err := r.tx.Commit(); err != nil {
		return err
	}
	for _, after := range r.after {
		if err := after(ctx); err != nil {
			m.Log("%s: a task after the migration failed: %v", name, err)
		}
	}
	return nil
}
