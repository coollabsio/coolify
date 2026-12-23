// Package sentinelreport handles one report of Sentinel, which Sentinel pushed or Coolify read over SSH. It ports
// App\Actions\Server\ProcessSentinelReport.
package sentinelreport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/serverstate"
)

// ErrNoContainers is the ValidationException of a report without a containers array.
var ErrNoContainers = errors.New("the Sentinel report has no containers list")

// The seconds after which an unchanged report starts the update job again: SENTINEL_PUSH_FORCE_INTERVAL_SECONDS.
const defaultForceInterval = 300

// Process saves the heartbeat and the usage of the server, starts an update of an old Sentinel, and starts
// PushServerUpdateJob when the containers changed. version is the X-Sentinel-Version header, or "".
func Process(ctx context.Context, env *serverstate.Env, server *serverstate.Server, report *apiwrite.Map, version string) error {
	containers, ok := items(report.Get("containers"))
	if !ok {
		if err := RememberProblem(ctx, env, server.ID, "Coolify rejected the push: the payload is not valid."); err != nil {
			return err
		}
		return ErrNoContainers
	}
	now := env.Now()
	wasLive := server.SentinelLive(now)
	if err := env.Save(ctx, env.DB, server, apiwrite.M("sentinel_waiting_since", nil, "sentinel_updated_at", now), nil); err != nil {
		return err
	}
	ref := handoff.Args{"server": handoff.Model("Server", server.ID)}
	if !wasLive {
		if err := RememberProblem(ctx, env, server.ID, ""); err != nil {
			return err
		}
		if err := env.Push(ctx, `App\Events\SentinelSynchronized`, ref); err != nil {
			return err
		}
	}
	// A usage value that is malformed or cannot be stored must not fail the report.
	_ = rememberUsage(ctx, env, server, report)
	if outdated, err := outdated(ctx, env, server.ID, version); err != nil {
		return err
	} else if outdated {
		if err := env.Push(ctx, `App\Jobs\CheckAndStartSentinelJob`, ref); err != nil {
			return err
		}
	}
	if changed, err := changed(ctx, env, server.ID, report, containers); err != nil || !changed {
		return err
	}
	return env.Push(ctx, `App\Jobs\PushServerUpdateJob`, handoff.Args{"server": handoff.Model("Server", server.ID), "data": report})
}

// RememberProblem is rememberSentinelPushProblem(). An empty problem clears it.
func RememberProblem(ctx context.Context, env *serverstate.Env, server int64, problem string) error {
	key := "sentinel:push-problem:" + strconv.FormatInt(server, 10)
	if strings.TrimSpace(problem) == "" {
		return env.Cache.Forget(ctx, key)
	}
	return env.Cache.Put(ctx, key, Limit(problem, 500), 24*time.Hour)
}

// Limit is Str::limit().
func Limit(text string, length int) string {
	runes := []rune(text)
	if len(runes) <= length {
		return text
	}
	return strings.TrimRight(string(runes[:length]), " \t\n\r\x00\v") + "..."
}

// items are the values of a PHP array, which is a list or an object in JSON.
func items(value any) ([]any, bool) {
	switch v := value.(type) {
	case []any:
		return v, true
	case *apiwrite.Map:
		if v == nil {
			return nil, false
		}
		values := make([]any, 0, v.Len())
		for _, key := range v.Keys() {
			values = append(values, v.Get(key))
		}
		return values, true
	}
	return nil, false
}

func outdated(ctx context.Context, env *serverstate.Env, server int64, version string) (bool, error) {
	if !releaseVersion.MatchString(version) {
		return false, nil
	}
	id := strconv.FormatInt(server, 10)
	if err := env.Cache.Put(ctx, "sentinel:reported-version:"+id, version, 2*time.Hour); err != nil {
		return false, err
	}
	latest, err := LatestVersion(ctx, env)
	if err != nil || latest == "" || phpvalue.CompareVersions(version, latest) >= 0 {
		return false, err
	}
	// A failed update runs again after an hour.
	return env.Cache.Add(ctx, "sentinel:update-dispatched:"+id, "1", time.Hour)
}

var releaseVersion = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// changed is shouldDispatchUpdate(). Its hash is not the xxh128 of PHP, so the first report after a change of the
// runtime starts one more update.
func changed(ctx context.Context, env *serverstate.Env, server int64, report *apiwrite.Map, containers []any) (bool, error) {
	hash, err := stateHash(report, containers)
	if err != nil {
		return false, err
	}
	id := strconv.FormatInt(server, 10)
	deadline := time.Now().Add(5 * time.Second)
	for {
		release, locked, err := env.Cache.Lock(ctx, "sentinel:push-lock:"+id, 10*time.Second)
		if err != nil {
			return false, err
		}
		if locked {
			defer release()
			break
		}
		if time.Now().After(deadline) {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	last, _, err := env.Cache.Get(ctx, "sentinel:push-hash:"+id)
	if err != nil {
		return false, err
	}
	_, fresh, err := env.Cache.Get(ctx, "sentinel:push-force:"+id)
	if err != nil || last == hash && fresh {
		return false, err
	}
	if err := env.Cache.Put(ctx, "sentinel:push-hash:"+id, hash, 24*time.Hour); err != nil {
		return false, err
	}
	return true, env.Cache.Put(ctx, "sentinel:push-force:"+id, "1", forceInterval())
}

// stateHash covers the state of the containers, but not the usage values, which change in each report.
func stateHash(report *apiwrite.Map, containers []any) (string, error) {
	lines := make([]string, 0, len(containers))
	for _, container := range containers {
		fields, _ := container.(*apiwrite.Map)
		var values []any
		for _, name := range []string{"name", "state", "health_status", "restart_count"} {
			values = append(values, fields.Get(name))
		}
		line, err := apiwrite.Encode(values)
		if err != nil {
			return "", err
		}
		lines = append(lines, string(line))
	}
	slices.Sort(lines)
	if !Complete(report) {
		lines = append(lines, "partial")
	}
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:16]), nil
}

// Complete tells whether the report lists all containers of the server.
func Complete(report *apiwrite.Map) bool {
	snapshot, _ := report.Get("snapshot").(*apiwrite.Map)
	complete, isBool := snapshot.Get("complete").(bool)
	return !isBool || complete
}
