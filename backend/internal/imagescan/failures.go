package imagescan

import (
	"context"
	"strconv"
	"time"

	"app/internal/phpserialize"
	"app/internal/remote"
)

func failuresKey(server int64) string {
	return "image-rescan:failures:" + strconv.FormatInt(server, 10)
}

// FailedDays gives the days in a row on which the daily scan of a server failed, and whether a digest told the team.
func FailedDays(ctx context.Context, values remote.RedisCache, server int64) (days int64, told bool, err error) {
	state, err := values.GetValue(ctx, failuresKey(server))
	if state == nil || err != nil {
		return 0, false, err
	}
	days, _ = state.Get("days").Integer()
	return days, state.Get("notified").Truthy(), nil
}

func MarkFailureTold(ctx context.Context, values remote.RedisCache, server int64) error {
	state, err := values.GetValue(ctx, failuresKey(server))
	if state == nil || err != nil {
		return err
	}
	state.Set("notified", phpserialize.Boolean(true))
	return values.PutValue(ctx, failuresKey(server), state, week)
}

// RecordRescan counts the days on which the daily scan failed. A success starts again.
func RecordRescan(ctx context.Context, values remote.RedisCache, server int64, succeeded bool, now time.Time) error {
	if succeeded {
		return values.Forget(ctx, failuresKey(server))
	}
	state, err := values.GetValue(ctx, failuresKey(server))
	if err != nil {
		return err
	}
	today := now.UTC().Format(time.DateOnly)
	last, _ := state.Get("last").Str()
	switch last {
	case today:
	case now.UTC().AddDate(0, 0, -1).Format(time.DateOnly):
		days, _ := state.Get("days").Integer()
		state.Set("days", phpserialize.Number(days+1))
		state.Set("last", phpserialize.Text(today))
	default:
		state = phpserialize.List()
		state.Set("days", phpserialize.Number(1))
		state.Set("last", phpserialize.Text(today))
		state.Set("notified", phpserialize.Boolean(false))
	}
	return values.PutValue(ctx, failuresKey(server), state, week)
}
