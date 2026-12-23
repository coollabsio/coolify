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
	"github.com/redis/go-redis/v9"
)

func envOf(d *live.Deps) *serverstate.Env {
	locks, _ := d.Queue.Redis.(*redis.Client)
	return &serverstate.Env{
		DB: d.DB, Cache: remote.RedisCache{Values: d.Redis, Locks: locks, Prefix: d.CachePrefix},
		Remote: d.Remote, Queue: d.Queue, Write: d.Write, Now: d.Now, Cloud: d.Instance.Cloud,
		Version: d.Instance.Version, Root: d.Instance.Root, Storage: remote.ConfigFromEnv().StorageDir,
	}
}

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
	return envOf(d), server, err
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

// runInPHP starts the same job again in PHP, for a rare case that is not ported. The delay lets this run release its
// overlap lock first, because PHP drops a job that finds the lock.
func runInPHP(ctx context.Context, d *live.Deps, class string, args handoff.Args) error {
	envelope, err := d.Queue.Seal(handoff.Job{Class: `App\Jobs\` + class, Args: args, Delay: 5 * time.Second})
	if err != nil {
		return err
	}
	return d.Queue.PushPHP(ctx, envelope)
}
