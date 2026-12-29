package servers

import (
	"context"
	"errors"
	"time"

	"app/internal/schedule"
)

const (
	isoTime    = "2006-01-02T15:04:05-07:00"
	cronMemory = 30 * 24 * time.Hour
	// PHP looks back without a limit. An expression without a run in this time is not possible.
	cronWindow = 9 * 366 * 24 * time.Hour
)

// cronDue is shouldRunCronNow() with a key: it runs a missed schedule once, and never runs one twice. The first call
// for a key runs only a schedule of this minute.
func (m *manager) cronDue(ctx context.Context, frequency string, zone *time.Location, key string) (bool, error) {
	cron, err := schedule.Parse(frequency)
	if err != nil {
		return false, err
	}
	now := m.now.In(zone)
	previous := cron.Previous(now, cronWindow)
	if previous.IsZero() {
		return false, errors.New("impossible cron expression")
	}
	stored, found, err := m.Cache.Get(ctx, key)
	if err != nil {
		return false, err
	}
	due := cron.Due(now)
	if found {
		last, err := time.Parse(isoTime, stored)
		if err != nil {
			return false, err
		}
		due = previous.After(last) && !cron.Repeats(last, previous)
	}
	next := previous.Format(isoTime)
	if due {
		next = now.Format(isoTime)
	} else if found {
		next = stored // The stored time never goes back.
	}
	return due, m.Cache.Put(ctx, key, next, cronMemory)
}
