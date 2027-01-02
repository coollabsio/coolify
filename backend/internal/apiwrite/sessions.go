package apiwrite

import (
	"context"
	"log"

	"app/internal/handoff"
	"app/internal/sqltext"
	"app/internal/websession"
)

// EndSessions signs users out everywhere. The query selects their ids. Sessions in Redis end after the commit.
func (u *Unit) EndSessions(query sqltext.SQL, args ...any) error {
	users, err := Column[int64](u.Ctx, u.Tx, query, args...)
	if err != nil || len(users) == 0 {
		return err
	}
	if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM sessions WHERE user_id=ANY($1)`, users); err != nil {
		return err
	}
	u.AfterCommit(func(ctx context.Context) error {
		// The change is saved. A failed cleanup or queue must not stop later callbacks.
		if err := websession.EndRedisSessions(ctx, u.Crypt, users...); err != nil {
			for _, user := range users {
				job := handoff.Job{Class: `App\Jobs\EndRedisSessionsJob`, Args: handoff.Args{"userId": user}}
				if u.Queue == nil || u.Queue.Push(ctx, job) != nil {
					log.Print("cannot queue a retry to end Redis sessions")
				}
			}
		}
		return nil
	})
	return nil
}
