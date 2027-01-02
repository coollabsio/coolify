// Package servers has the live jobs that check, monitor and validate servers.
package servers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/serverstate"
)

func serverID(raw json.RawMessage) (int64, error) {
	var args struct{ Server *handoff.ModelRef }
	if err := json.Unmarshal(raw, &args); err != nil {
		return 0, err
	}
	if args.Server == nil {
		return 0, errors.New("the job has no server")
	}
	return args.Server.ID, nil
}

func load(ctx context.Context, d *live.Deps, raw json.RawMessage) (*serverstate.Env, *serverstate.Server, error) {
	id, err := serverID(raw)
	if err != nil {
		return nil, nil, err
	}
	server, err := serverstate.Load(ctx, d.DB, id)
	if errors.Is(err, remote.ErrServerNotFound) {
		err = live.ErrMissingModel
	}
	return d.ServerEnv(), server, err
}

// oneAtATime is (new WithoutOverlapping($prefix.$server->uuid))->expireAfter($seconds)->dontRelease().
func oneAtATime(prefix string, expire time.Duration) *live.Overlap {
	return &live.Overlap{ExpireAfter: expire, Key: func(ctx context.Context, d *live.Deps, raw json.RawMessage) (string, error) {
		id, err := serverID(raw)
		if err != nil {
			return "", err
		}
		server, err := remote.LoadServerWithTrashed(ctx, d.DB, id)
		if errors.Is(err, remote.ErrServerNotFound) {
			return "", live.ErrMissingModel
		}
		if err != nil {
			return "", err
		}
		return prefix + server.UUID, nil
	}}
}

func timedOut(cause error) bool { return strings.Contains(cause.Error(), "has timed out") }
