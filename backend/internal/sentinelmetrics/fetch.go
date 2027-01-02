// Package sentinelmetrics reads the metrics of a server and its containers from Sentinel over SSH. It ports
// App\Services\SentinelMetricsClient::fetchOverSsh() and App\Traits\HasMetrics.
package sentinelmetrics

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"app/internal/remote"
	"app/internal/serverstate"
)

// FetchOverSSH is fetchOverSsh(). ok is false without an answer: Sentinel failed in the last minute, another request
// reads at the same time, or the command failed. An error means that the cache or the request is gone.
func FetchOverSSH(ctx context.Context, env *serverstate.Env, server *serverstate.Server, command, cacheKey string) (response string, ok bool, err error) {
	prefix := fmt.Sprintf("sentinel:metrics-ssh:%d", server.ID)
	unavailable, key := prefix+":unavailable", fmt.Sprintf("%s:response:%x", prefix, sha256.Sum256([]byte(cacheKey)))
	known := func() (done bool, err error) {
		value, err := env.Cache.GetValue(ctx, unavailable)
		if err != nil || value != nil {
			return true, err
		}
		if value, err = env.Cache.GetValue(ctx, key); err != nil || value == nil {
			return err != nil, err
		}
		response, ok = value.Str()
		return ok, nil
	}
	if done, err := known(); done {
		return response, ok, err
	}
	release, locked, err := env.Cache.Lock(ctx, prefix+":inflight", 15*time.Second)
	if err != nil || !locked {
		return "", false, err
	}
	defer release()
	// Another request may have completed a read while this one took the lock.
	if done, err := known(); done {
		return response, ok, err
	}
	out, err := env.Remote.Run(ctx, server.Server, []string{command}, remote.Opts{Timeout: 8 * time.Second, DisableMultiplexing: true, MaxAttempts: 1})
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	if err != nil || strings.TrimSpace(out.Text) == "" {
		return "", false, env.Cache.PutValue(ctx, unavailable, true, time.Minute)
	}
	return out.Text, true, env.Cache.PutValue(ctx, key, out.Text, 10*time.Second)
}
