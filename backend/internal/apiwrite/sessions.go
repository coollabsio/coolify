package apiwrite

import (
	"context"

	"app/internal/websession"
)

// EndSessions signs users out everywhere. The query selects their ids. Sessions in Redis end after the commit.
func (u *Unit) EndSessions(query string, args ...any) error {
	rows, err := u.Tx.QueryContext(u.Ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var users []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		users = append(users, id)
	}
	if err := rows.Err(); err != nil || len(users) == 0 {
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
