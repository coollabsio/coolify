// Package cloud has the live jobs for servers at a cloud provider.
package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/serverstate"
	"github.com/redis/go-redis/v9"
)

const (
	maxAttempts = 40
	retryDelay  = 30 * time.Second
	tooLate     = "The server did not start or accept SSH connections within 20 minutes after it was created. Validate it manually."
)

func init() {
	live.Register("ServerCloudProviderStatusCheckJob", checkStatus, live.Options{
		Tries: 1, Timeout: 2 * time.Minute, Overlap: &live.Overlap{Key: statusLock, ExpireAfter: 130 * time.Second},
	})
	live.Register("ValidateNewCloudServerJob", validateNew, live.Options{Tries: 1, Timeout: time.Minute, DeleteWhenMissingModels: true})
}

type arguments struct {
	Server  *handoff.ModelRef
	Attempt int
}

func read(ctx context.Context, d *live.Deps, raw json.RawMessage) (*serverstate.Server, int, error) {
	in := arguments{Attempt: 1}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, 0, err
	}
	if in.Server == nil {
		return nil, 0, errors.New("the job has no server")
	}
	server, err := serverstate.Load(ctx, d.DB, in.Server.ID)
	if errors.Is(err, remote.ErrServerNotFound) {
		err = live.ErrMissingModel
	}
	return server, in.Attempt, err
}

func statusLock(ctx context.Context, d *live.Deps, raw json.RawMessage) (string, error) {
	server, _, err := read(ctx, d, raw)
	if err != nil {
		return "", err
	}
	return "server-cloud-provider-status-" + server.UUID, nil
}

func checkStatus(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	server, _, err := read(ctx, d, raw)
	if err != nil {
		return err
	}
	if _, err := refresh(ctx, d, server); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The next check tries again.
		log.Printf("live: cannot read the state of the cloud server of server %d", server.ID)
	}
	return nil
}

// validateNew waits until a new cloud server runs and accepts SSH, then starts its validation and the Docker installation.
func validateNew(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	server, attempt, err := read(ctx, d, raw)
	if err != nil {
		return err
	}
	locks, _ := d.Queue.Redis.(*redis.Client)
	env := &serverstate.Env{
		DB: d.DB, Cache: remote.RedisCache{Values: d.Redis, Locks: locks, Prefix: d.CachePrefix}, Remote: d.Remote, Queue: d.Queue, Write: d.Write,
		Now: d.Now, Cloud: d.Instance.Cloud, Version: d.Instance.Version, Root: d.Instance.Root, Storage: remote.ConfigFromEnv().StorageDir,
	}
	var validating bool
	if err := d.DB.QueryRowContext(ctx, "SELECT COALESCE(is_validating, false) FROM servers WHERE id = $1", server.ID).Scan(&validating); err != nil {
		return err
	}
	if server.IsTransferredAway() || validating || env.Functional(server) {
		return nil
	}
	ready, err := isReady(ctx, d, env, server)
	if err != nil {
		return err
	}
	reference := handoff.Model("Server", server.ID)
	if ready {
		return env.Push(ctx, `App\Jobs\ValidateAndInstallServerJob`, handoff.Args{"server": reference})
	}
	if attempt >= maxAttempts {
		return env.Save(ctx, d.DB, server, apiwrite.M("validation_logs", tooLate), nil)
	}
	return d.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\ValidateNewCloudServerJob`, Args: handoff.Args{"server": reference, "attempt": attempt + 1}, Delay: retryDelay})
}

func isReady(ctx context.Context, d *live.Deps, env *serverstate.Env, server *serverstate.Server) (bool, error) {
	status, err := refresh(ctx, d, server)
	if err != nil {
		return false, ctx.Err() // The next attempt asks the provider again.
	}
	if status != "running" && status != "active" || server.HasPlaceholderIP() {
		return false, nil
	}
	problem, err := env.ValidateConnection(ctx, server)
	return err == nil && problem == "", err
}
