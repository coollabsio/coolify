package apiwrite

import (
	"context"
	"database/sql"
	"errors"

	"app/internal/sqltext"
)

// Querier runs SQL: a *sqltext.DB, a *sqltext.Tx, or a connection of Laravel Go.
type Querier interface {
	ExecContext(ctx context.Context, query sqltext.SQL, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query sqltext.SQL, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query sqltext.SQL, args ...any) *sql.Row
}

// Tx is the transaction of a unit of work.
type Tx interface {
	Querier
	Commit() error
	Rollback() error
}

// joined is a transaction that somebody else ends.
type joined struct{ Querier }

var errJoined = errors.New("the caller ends this transaction")

func (joined) Commit() error   { return errJoined }
func (joined) Rollback() error { return errJoined }

// Joined is a unit of work on the transaction of the caller, for the database migrations. The caller commits, and then
// calls after for the side effects.
func (s *Service) Joined(ctx context.Context, tx Querier) (u *Unit, after func(context.Context) error) {
	u = s.unit(ctx)
	u.Tx = joined{tx}
	return u, func(ctx context.Context) error {
		for _, fn := range u.after {
			if err := fn(ctx); err != nil {
				return err
			}
		}
		return nil
	}
}
