package containerstatus

import (
	"context"
	"fmt"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/serverstate"
)

// up are the resources that ran before a status check, by table.
type up struct {
	tables []*Resource
	ids    map[string][]int64
}

func upResources(lists ...[]*Resource) up {
	u := up{ids: map[string][]int64{}}
	for _, r := range slices.Concat(lists...) {
		if !apiwrite.Blank(r.status()) && !r.exited() {
			if u.ids[r.Table] == nil {
				u.tables = append(u.tables, r)
			}
			u.ids[r.Table] = append(u.ids[r.Table], r.ID)
		}
	}
	return u
}

// notifyStopped is NotifyResourceStoppedJob::dispatchForStopped(). The job checks the resource again after a delay.
func (u up) notifyStopped(ctx context.Context, env *serverstate.Env) error {
	for _, kind := range u.tables {
		var stopped []int64
		err := query(ctx, env.DB, "SELECT id FROM "+kind.Table+" WHERE deleted_at IS NULL AND id = ANY($1) AND status LIKE 'exited%' ORDER BY id", []any{u.ids[kind.Table]}, func(rows scanner) error {
			var id int64
			err := rows.Scan(&id)
			stopped = append(stopped, id)
			return err
		})
		if err != nil {
			return err
		}
		for _, id := range stopped {
			_, expected, err := env.Cache.Get(ctx, fmt.Sprintf(`resource-stop-expected:App\Models\%s:%d`, kind.Model, id))
			if err != nil {
				return err
			}
			if expected {
				continue
			}
			if err := env.Push(ctx, `App\Jobs\NotifyResourceStoppedJob`, handoff.Args{"resource": handoff.Model(kind.Model, id)}); err != nil {
				return err
			}
		}
	}
	return nil
}

// stopAtRestartLimit stops an application that restarted too often, and tells its team once.
func (r *Resource) stopAtRestartLimit(ctx context.Context, env *serverstate.Env, statuses *containerStatuses) error {
	claimed, err := r.claimRestartLimit(ctx, env)
	if err != nil {
		return err
	}
	// It stops again while a container still runs, because an earlier stop can fail or come too late.
	if claimed || !statuses.allExited() {
		if err := r.refresh(ctx, env); err != nil {
			return err
		}
		err := env.Push(ctx, `App\Actions\Application\StopApplication`, handoff.Args{
			"application": r.ref(), "previewDeployments": false, "dockerCleanup": false, "resetRestartCount": false, "removeContainers": false,
		})
		if err != nil {
			return err
		}
	}
	if !claimed {
		return nil
	}
	return r.notifyLimit(ctx, env)
}

func (r *Resource) notifyLimit(ctx context.Context, env *serverstate.Env) error {
	team, err := r.team(ctx, env)
	if err != nil || team == nil {
		return err
	}
	return env.Notify(ctx, *team, `Application\RestartLimitReached`, handoff.Args{"resource": r.ref()})
}

// checkRestartLimit handles a preview or an application of a service. It reports true when this run stops it.
func (r *Resource) checkRestartLimit(ctx context.Context, env *serverstate.Env, restarts int64) (bool, error) {
	limit, err := r.trackRestarts(ctx, env, restarts)
	if err != nil || !limit {
		return false, err
	}
	if claimed, err := r.claimRestartLimit(ctx, env); err != nil || !claimed {
		return false, err
	}
	class, args := `App\Actions\Service\StopServiceApplication`, handoff.Args{"serviceApplication": r.ref(), "resetRestartCount": false, "removeContainer": false}
	if r.Model == "ApplicationPreview" {
		class, args = `App\Actions\Application\StopApplicationPreview`, handoff.Args{"preview": r.ref(), "resetRestartCount": false, "removeContainer": false}
	}
	if err := env.Push(ctx, class, args); err != nil {
		return true, err
	}
	return true, r.notifyLimit(ctx, env)
}

// claimProxyRefresh is StartDatabaseProxy::claimOutdatedRefresh().
func claimProxyRefresh(ctx context.Context, env *serverstate.Env, uuid string, l labels) (bool, error) {
	if l.text("coolify.databaseProxyConfigVersion") == "3" {
		return false, nil
	}
	return env.Cache.Add(ctx, "database-proxy-refresh:"+uuid, "1", 10*time.Minute)
}

// ClaimLogDrainRefresh is StartLogDrain::claimOutdatedRefresh() for the labels of the log drain container.
func ClaimLogDrainRefresh(ctx context.Context, env *serverstate.Env, uuid string, containerLabels any) (bool, error) {
	if labelsOf(containerLabels).text("coolify.logDrainConfigVersion") == "5" {
		return false, nil
	}
	return env.Cache.Add(ctx, "log-drain-refresh:"+uuid, "1", 10*time.Minute)
}

func databaseProxy(ctx context.Context, env *serverstate.Env, action string, r *Resource) error {
	return env.Push(ctx, `App\Actions\Database\`+action, handoff.Args{"database": r.ref()})
}
