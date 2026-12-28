package apiwrite

import (
	"context"

	"app/internal/websession"
)

// EndSessions signs users out everywhere. The query selects their ids. Sessions in Redis end after the commit.
func (u *Unit) EndSessions(query string, args ...any) error {
	users, err := Column[int64](u.Ctx, u.Tx, query, args...)
	if err != nil || len(users) == 0 {
		return err
	}
	if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM sessions WHERE user_id=ANY($1)`, users); err != nil {
		return err
	}
	u.AfterCommit(func(ctx context.Context) error {
		store, err := websession.RedisFromEnv()
		if err != nil || store == nil {
			return err
		}
		defer store.Client.Close()
		return store.DestroyUsers(ctx, u.Crypt, users...)
	})
	return nil
}
