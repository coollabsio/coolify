package team

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"app/internal/live"
	"app/internal/websession"
)

func init() {
	live.Register("EndRedisSessionsJob", endRedisSessions, live.Options{
		Tries:   5,
		Backoff: []time.Duration{10 * time.Second, 30 * time.Second, time.Minute, 5 * time.Minute},
	})
}

func endRedisSessions(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct{ UserID *int64 }
	if err := json.Unmarshal(raw, &args); err != nil {
		return live.Fail(err)
	}
	if args.UserID == nil {
		return live.Fail(errors.New("missing userId"))
	}
	return websession.EndRedisSessions(ctx, d.Key, *args.UserID)
}
