// Package ops runs the jobs that operate the services on a server: the proxy,
// Sentinel, certificates and the commands of activity_log.
package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"app/internal/activity"
	"app/internal/live"
)

func init() {
	live.Register("CoolifyTask", coolifyTask, live.Options{
		Tries: 3, MaxExceptions: 1, Timeout: defaultTimeout, Backoff: []time.Duration{30 * time.Second, 90 * time.Second, 180 * time.Second},
		Limits: func(_ context.Context, _ *live.Deps, raw json.RawMessage) (time.Duration, time.Duration, error) {
			var t activity.Task
			err := json.Unmarshal(raw, &t)
			return timeout(t), 0, err
		},
		Failed: func(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
			var t activity.Task
			if err := json.Unmarshal(raw, &t); err != nil {
				return err
			}
			return activity.Fail(ctx, d.Write, d.Now(), t, reason(t, cause))
		},
	})
}

const defaultTimeout = 10 * time.Minute

func timeout(t activity.Task) time.Duration {
	if t.Timeout == 0 {
		return defaultTimeout
	}
	return time.Duration(t.Timeout) * time.Second
}

// reason tells the user how long a task ran that reached its timeout.
func reason(t activity.Task, cause error) error {
	if errors.Is(cause, live.ErrTimeout) {
		return fmt.Errorf("The command on the server timed out after %.0f seconds.", timeout(t).Seconds())
	}
	return cause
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
