// Package database opens the database of Coolify: PostgreSQL, or a SQLite file for a small installation. The callers write
// PostgreSQL. For SQLite, this package translates each statement (translate.go), adds the functions that SQLite does not have
// (functions.go), and lets transactions wait for each other as rarely as possible (sqlite.go).
package database

import (
	"context"
	"database/sql/driver"
	"errors"
	"maps"
	"strings"
	"sync/atomic"
	"time"

	"app/internal/latetx"
	"app/internal/sqltext"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"modernc.org/sqlite"
)

// Options are the settings of one pool.
type Options struct {
	// Connections is the limit of open connections to PostgreSQL. SQLite needs no limit.
	Connections int
	ReadOnly    bool
	// Settings are those of a PostgreSQL session, for example statement_timeout.
	Settings map[string]string
}

// IsSQLite tells if the address is sqlite:/path/to/file.
func IsSQLite(address string) bool { return strings.HasPrefix(address, "sqlite:") }

// Open returns a pool of connections to the database of the address.
func Open(address string, o Options) (*sqltext.DB, error) {
	if IsSQLite(address) {
		db, err := openSQLite(address, o.ReadOnly)
		if err != nil {
			return nil, err
		}
		return sqltext.New(db), nil
	}
	cfg, err := pgx.ParseConfig(address)
	if err != nil || address == "" {
		return nil, errors.New("DATABASE_URL is not valid")
	}
	cfg.ConnectTimeout = 3 * time.Second
	cfg.RuntimeParams["timezone"] = "UTC" // As in PHP: the times in the queries have no zone.
	maps.Copy(cfg.RuntimeParams, o.Settings)
	if o.ReadOnly {
		cfg.RuntimeParams["default_transaction_read_only"] = "on"
	}
	plans := &plans{}
	cfg.Tracer = plans
	db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(plans.connected), stdlib.OptionResetSession(plans.current))
	db.SetMaxOpenConns(o.Connections)
	// The default of two idle connections opens a new one for almost each query of parallel requests.
	db.SetMaxIdleConns(o.Connections)
	db.SetConnMaxIdleTime(time.Minute)
	return sqltext.New(db), nil
}

// plans replaces the connections of a pool after a migration changed the columns of a table. Each connection keeps its prepared
// statements, and PostgreSQL refuses the next use of each `SELECT *` of that table ("cached plan must not change result type"). The
// first refusal replaces all older connections, so it costs one query and not one for each connection and statement.
type plans struct{ changes atomic.Int64 }

const plansAt = "coolify.plans"

func (p *plans) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return ctx
}

func (p *plans) TraceQueryEnd(_ context.Context, conn *pgx.Conn, data pgx.TraceQueryEndData) {
	if data.Err == nil {
		return
	}
	if failure, ok := errors.AsType[*pgconn.PgError](data.Err); ok && failure.Routine == "RevalidateCachedQuery" {
		if at, ok := conn.PgConn().CustomData()[plansAt].(int64); ok {
			p.changes.CompareAndSwap(at, at+1) // Another connection can have reported the same change.
		}
	}
}

func (p *plans) connected(_ context.Context, conn *pgx.Conn) error {
	conn.PgConn().CustomData()[plansAt] = p.changes.Load()
	return nil
}

// current runs before the pool gives out a connection that was in use before.
func (p *plans) current(_ context.Context, conn *pgx.Conn) error {
	if conn.PgConn().CustomData()[plansAt] != p.changes.Load() {
		return driver.ErrBadConn
	}
	return nil
}

// Late joins two pools of the same address into one whose transactions take a connection at their first statement. See latetx.
// Transactions of SQLite are late already.
func Late(address string, transactions, queries *sqltext.DB) *sqltext.DB {
	if IsSQLite(address) {
		return transactions
	}
	return sqltext.New(latetx.Open(transactions.Raw(), queries.Raw()))
}

// WithUnit marks ctx as the context of one unit of work. In SQLite, only one transaction can write. A write with this context that
// does not use the transaction of the unit runs in it all the same, because it would wait for it forever.
func WithUnit(ctx context.Context) context.Context {
	return context.WithValue(ctx, unitKey{}, &unit{outer: unitOf(ctx)})
}

// Writing tells if the transaction of a unit of work around ctx is open and has changes. A nested unit is a part of it then: its
// commit saves nothing until the outer one. PostgreSQL has no such units.
func Writing(ctx context.Context) bool { return writerOf(ctx) != nil }

// Code is the SQLSTATE of an error of the database, or "" for any other error.
func Code(err error) string {
	if refused, ok := errors.AsType[*pgconn.PgError](err); ok {
		return refused.Code
	}
	if refused, ok := errors.AsType[*sqlite.Error](err); ok {
		switch refused.Code() {
		case 2067, 1555: // SQLITE_CONSTRAINT_UNIQUE, SQLITE_CONSTRAINT_PRIMARYKEY
			return "23505"
		case 787: // SQLITE_CONSTRAINT_FOREIGNKEY
			return "23503"
		case 1299: // SQLITE_CONSTRAINT_NOTNULL
			return "23502"
		case 275: // SQLITE_CONSTRAINT_CHECK
			return "23514"
		case 5, 6, 261, 517: // SQLITE_BUSY, SQLITE_LOCKED and their extended codes
			return "55P03"
		}
		if strings.Contains(refused.Error(), "no such table") {
			return "42P01"
		}
		return "XX000"
	}
	return ""
}

// Constraint is the name of the constraint that refused a change. SQLite gives the table and the columns, which make the
// same name: environments_name_project_id_unique.
func Constraint(err error) string {
	if refused, ok := errors.AsType[*pgconn.PgError](err); ok {
		return refused.ConstraintName
	}
	columns := sqliteColumns(err)
	if len(columns) == 0 {
		return ""
	}
	name := columns[0][0]
	for _, column := range columns {
		name += "_" + column[1]
	}
	return name + "_unique"
}

// Table is the table of the refused change, when the database gives it.
func Table(err error) string {
	if refused, ok := errors.AsType[*pgconn.PgError](err); ok {
		return refused.TableName
	}
	if columns := sqliteColumns(err); len(columns) > 0 {
		return columns[0][0]
	}
	return ""
}

// Column is the column of the refused change, when the database gives it.
func Column(err error) string {
	if refused, ok := errors.AsType[*pgconn.PgError](err); ok {
		return refused.ColumnName
	}
	if columns := sqliteColumns(err); len(columns) == 1 {
		return columns[0][1]
	}
	return ""
}

// Message is the text of an error of the database.
func Message(err error) string {
	if refused, ok := errors.AsType[*pgconn.PgError](err); ok {
		return refused.Message
	}
	return err.Error()
}

// sqliteColumns reads "UNIQUE constraint failed: environments.name, environments.project_id (2067)".
func sqliteColumns(err error) (columns [][2]string) {
	refused, ok := errors.AsType[*sqlite.Error](err)
	if !ok {
		return nil
	}
	_, list, _ := strings.Cut(refused.Error(), "constraint failed: ")
	if _, after, twice := strings.Cut(list, "constraint failed: "); twice {
		list = after
	}
	list, _, _ = strings.Cut(list, " (")
	for one := range strings.SplitSeq(list, ", ") {
		if table, column, ok := strings.Cut(one, "."); ok {
			columns = append(columns, [2]string{table, column})
		}
	}
	return columns
}
