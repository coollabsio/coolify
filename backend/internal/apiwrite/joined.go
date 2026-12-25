package apiwrite

import (
	"context"
	"database/sql"
)

// Joined is a unit of work on the transaction of the caller, for the database migrations. The caller commits, and then
// calls after for the side effects.
func (s *Service) Joined(ctx context.Context, tx *sql.Tx) (u *Unit, after func(context.Context) error) {
	u = s.unit(ctx)
	u.Tx = tx
	return u, func(ctx context.Context) error {
		for _, fn := range u.after {
			if err := fn(ctx); err != nil {
				return err
			}
		}
		return nil
	}
}
