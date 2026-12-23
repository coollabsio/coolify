// Package ops runs the jobs that operate the services on a server: the proxy,
// Sentinel, certificates and the commands of activity_log.
package ops

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"app/internal/activity"
	"app/internal/live"
)

func init() {
	live.Register("CoolifyTask", coolifyTask, live.Options{
		Tries: 3, MaxExceptions: 1, Timeout: 10 * time.Minute, Backoff: []time.Duration{30 * time.Second, 90 * time.Second, 180 * time.Second},
		Limits: func(_ context.Context, _ *live.Deps, raw json.RawMessage) (time.Duration, time.Duration, error) {
			var t activity.Task
			err := json.Unmarshal(raw, &t)
			if t.Timeout == 0 {
				return 10 * time.Minute, 0, err
			}
			return time.Duration(t.Timeout) * time.Second, 0, err
		},
		Failed: func(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
			var t activity.Task
			if err := json.Unmarshal(raw, &t); err != nil {
				return err
			}
			return activity.Fail(ctx, d.Write, d.Now(), t, cause)
		},
	})
}

func coolifyTask(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var t activity.Task
	if err := json.Unmarshal(raw, &t); err != nil {
		return err
	}
	err := activity.Run(ctx, d.Write, d.Now, t)
	if errors.Is(err, activity.ErrMissing) {
		return live.ErrMissingModel
	}
	return err
}
