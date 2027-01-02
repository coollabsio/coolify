package sqltext

import (
	"context"
	"database/sql"
	"time"
)

type driver interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Queries runs statements on a connection that accepts any string.
type Queries struct{ on driver }

// On is for a connection of Laravel Go. Use New for a *sql.DB.
func On(connection driver) Queries { return Queries{connection} }

func (q Queries) ExecContext(ctx context.Context, query SQL, args ...any) (sql.Result, error) {
	return q.on.ExecContext(ctx, string(query), args...)
}

func (q Queries) QueryContext(ctx context.Context, query SQL, args ...any) (*sql.Rows, error) {
	return q.on.QueryContext(ctx, string(query), args...)
}

func (q Queries) QueryRowContext(ctx context.Context, query SQL, args ...any) *sql.Row {
	return q.on.QueryRowContext(ctx, string(query), args...)
}

// DB is a *sql.DB that accepts only SQL.
type DB struct {
	Queries
	raw *sql.DB
}

func New(db *sql.DB) *DB { return &DB{Queries{db}, db} }

// Raw is for the packages that open and migrate databases. internal/sqlcheck refuses it in the others.
func (db *DB) Raw() *sql.DB { return db.raw }

func (db *DB) BeginTx(ctx context.Context, options *sql.TxOptions) (*Tx, error) {
	tx, err := db.raw.BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}
	return &Tx{Queries{tx}, tx}, nil
}

// Exec and QueryRow have no context, for the tests.
func (db *DB) Exec(query SQL, args ...any) (sql.Result, error) {
	return db.ExecContext(context.Background(), query, args...)
}

func (db *DB) QueryRow(query SQL, args ...any) *sql.Row {
	return db.QueryRowContext(context.Background(), query, args...)
}

func (db *DB) Close() error                          { return db.raw.Close() }
func (db *DB) PingContext(ctx context.Context) error { return db.raw.PingContext(ctx) }
func (db *DB) SetMaxIdleConns(n int)                 { db.raw.SetMaxIdleConns(n) }
func (db *DB) SetMaxOpenConns(n int)                 { db.raw.SetMaxOpenConns(n) }
func (db *DB) SetConnMaxIdleTime(d time.Duration)    { db.raw.SetConnMaxIdleTime(d) }

// Tx is a *sql.Tx that accepts only SQL.
type Tx struct {
	Queries
	raw *sql.Tx
}

func (tx *Tx) Commit() error   { return tx.raw.Commit() }
func (tx *Tx) Rollback() error { return tx.raw.Rollback() }
