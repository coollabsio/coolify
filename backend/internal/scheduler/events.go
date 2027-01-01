// Package scheduler starts the work of the schedule in app/Console/Kernel.php that Go can do.
// tests/Support/LaravelGoScheduler.php has the same list for the comparisons.
package scheduler

import (
	"cmp"
	"context"
	"hash/crc32"
	"math"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/cleanup"
	"app/internal/config"
	"app/internal/dns"
	"app/internal/handoff"
	"app/internal/instanceupdate"
	"app/internal/jobs/backups"
	"app/internal/live"
	"app/internal/projectconfig"
	"app/internal/schedule"
)

const (
	everyMinute = "* * * * *"
	hourly      = "0 * * * *"
	daily       = "0 0 * * *"
)

// event is an Illuminate\Console\Scheduling\Event.
type event struct {
	name       string // The name in PHP, which is part of its locks.
	cron       string
	zone       *time.Location // Nil means UTC, app.timezone.
	oneServer  bool
	overlap    time.Duration // withoutOverlapping()
	background bool          // The next event does not wait for it.
	run        func(ctx context.Context, d *live.Deps) error
}

type settings struct {
	updateCheck, autoUpdate string
	automatic, nodes        bool
	zone                    *time.Location
}

func loadSettings(ctx context.Context, d *live.Deps) (s settings, err error) {
	var zone string
	err = d.DB.QueryRowContext(ctx, `SELECT COALESCE(update_check_frequency, ''), COALESCE(auto_update_frequency, ''), is_auto_update_enabled, COALESCE(instance_timezone, ''), is_nodes_enabled OR EXISTS (SELECT 1 FROM nodes) FROM instance_settings WHERE id = 0`).
		Scan(&s.updateCheck, &s.autoUpdate, &s.automatic, &zone, &s.nodes)
	s.updateCheck = cmp.Or(s.updateCheck, hourly)
	if s.zone = apiwrite.Timezone(zone); s.zone == nil {
		s.zone = time.UTC
	}
	return s, err
}

// command is an Artisan command that Go runs itself.
func command(signature, cron string, oneServer bool, run func(ctx context.Context, d *live.Deps) error) event {
	return event{name: cron + "php artisan " + signature, cron: cron, oneServer: oneServer, run: run}
}

// alone keeps a slow command from running two times, and the next event does not wait for it.
func alone(e event) event {
	e.overlap, e.background = time.Hour, true
	return e
}

// job queues a job as Schedule::job() does. Go or PHP runs it, see COOLIFY_GO_JOBS.
func job(name, cron string) event {
	return delayed(name, cron, nil, 0)
}

func delayed(name, cron string, zone *time.Location, delay time.Duration) event {
	class := `App\Jobs\` + name
	return event{name: class, cron: cron, zone: zone, oneServer: true, run: func(ctx context.Context, d *live.Deps) error {
		return d.Queue.Push(ctx, handoff.Job{Class: class, Args: handoff.Args{}, Delay: delay})
	}}
}

// events has the order of Kernel::schedule().
func events(d *live.Deps, s settings) []event {
	list := []event{
		{name: "cleanup:ssh-keys", cron: hourly, run: func(ctx context.Context, d *live.Deps) error { return d.Remote.CleanupKeys(ctx, d.Now()) }},
		{name: "cleanup:livewire-tmp", cron: "*/15 * * * *", run: cleanupUploads},
		{name: "cleanup:ssh-mux", cron: hourly, run: func(ctx context.Context, d *live.Deps) error { return d.Remote.CleanupMux(ctx) }},
	}
	if d.Instance.Cloud {
		// Each node has its own versions.json.
		list = append(list, event{name: "versions:refresh-local", cron: hourly, run: instanceupdate.RefreshLocal})
	}
	if s.nodes {
		list = append(list, job("RefreshConnectedNodesJob", everyMinute), job("RecoverStaleNodeOperationsJob", "*/5 * * * *"), job("InspectNodeClusterNetworksJob", everyMinute),
			job("AutoUpgradeSentinelJob", hourly), job("ProcessNodeBuildQueueJob", everyMinute), job("NotifyNodeHealthJob", everyMinute), job("DeleteExpiredNodeVolumeCopiesJob", hourly),
			job("RemoveClosedNodePreviewsJob", daily), job("RenewNodeDatabaseSslCertificatesJob", "0 1,13 * * *"),
			job("PurgeMovedV4ResourcesJob", hourly), job("CheckClusterMoveForwardsJob", "*/10 * * * *"), job("DistributeFluxTrustBundleJob", "*/5 * * * *"))
	}
	list = append(list,
		command("cleanup:redis --clear-locks", daily, false, cleanup.Redis),
		event{name: "cleanup:scheduled-job-occurrences", cron: "0 4 * * *", oneServer: true, run: func(ctx context.Context, d *live.Deps) error { return schedule.Deliveries{Deps: d}.DeleteOld(ctx) }},
		alone(command("cleanup:stucked-resources", "17 3 * * *", true, cleanup.StuckResources)),
		event{name: "cleanup:node-operations", cron: daily, oneServer: true, overlap: 30 * time.Minute, run: cleanup.NodeOperations},
		command("sanctum:prune-expired --hours=1", hourly, true, cleanup.ExpiredTokens),
		command("cleanup:database-import-uploads", hourly, true, cleanup.Uploads),
		command("uploads:clear", hourly, false, cleanup.Chunks),
		command("project-config:release-stuck", "*/5 * * * *", true, func(ctx context.Context, d *live.Deps) error {
			return projectconfig.ReleaseStuck(ctx, d.Write, d.Now())
		}),
		alone(command("dns:release-orphaned-records", hourly, true, func(ctx context.Context, d *live.Deps) error { return dns.ReleaseOrphans(ctx, d.Write, d.Now()) })),
		job("ApiTokenExpirationWarningJob", hourly),
		job("CheckMissingDatabaseBackupsJob", hourly),
		job("CheckMissingVolumeBackupsJob", hourly),
		job("RevalidateUnusableS3StoragesJob", hourly),
		job("ReconcileGithubRunnersJob", everyMinute),
	)
	if config.Get().Local() {
		list = append(list, job("CleanupInstanceStuffsJob", everyMinute), job("CheckHelperImageJob", "*/10 * * * *"), job("ServerManagerJob", everyMinute))
	} else {
		fromCDN := func(name, cron string) event { return delayed(name, cron, s.zone, cdnDelay(cron, d.Now())) }
		list = append(list, command("cleanup:unreachable-servers", daily, true, cleanup.UnreachableServers), fromCDN("PullTemplatesFromCDN", s.updateCheck), fromCDN("PullChangelog", s.updateCheck), job("CleanupInstanceStuffsJob", "*/2 * * * *"), fromCDN("CheckForUpdatesJob", s.updateCheck))
		if s.automatic {
			list = append(list, fromCDN("UpdateCoolifyJob", s.autoUpdate))
		}
		list = append(list, job("ServerManagerJob", everyMinute), job("RegenerateSslCertJob", "0 1,13 * * *"),
			command("cleanup:database --yes", daily, false, cleanup.Database), job("CleanupOrphanedPreviewContainersJob", daily))
	}
	return append(list, dispatchers(d.Instance.Cloud)...)
}

// dispatchers start the due backups, tasks and Docker cleanups. They run here and not on a queue, because a long queue
// could delay them past the catch-up window. In the concurrent mode a slow type cannot make another type skip a run.
func dispatchers(cloud bool) (list []event) {
	mode := config.Get().Scheduler.DispatchMode
	concurrent := mode == "concurrent" || cloud && mode != "sequential"
	kinds := []string{""}
	if concurrent {
		kinds = backups.ScheduleTypes
	}
	for _, kind := range kinds {
		name := everyMinute + "php artisan scheduled:dispatch"
		if kind != "" {
			name += " --type=" + kind
		}
		list = append(list, event{name: name, cron: everyMinute, oneServer: true, overlap: 5 * time.Minute, background: concurrent,
			run: func(ctx context.Context, d *live.Deps) error { return backups.Dispatch(ctx, d, kind) }})
	}
	return list
}

// cdnDelay gives each instance its own offset, so that not all instances ask the CDN at the same second.
func cdnDelay(cron string, now time.Time) time.Duration {
	window := int64(3600)
	if expression, err := schedule.Parse(cron); err == nil {
		if next, err := expression.Next(now.UTC()); err == nil {
			if after, err := expression.Next(next); err == nil {
				window = max(1, min(int64(after.Sub(next)/time.Second), window))
			}
		}
	}
	settings := config.Get()
	id := cmp.Or(settings.ID, settings.App.Key)
	return time.Duration(int64(crc32.ChecksumIEEE([]byte("cdn-delay:"+id)))%window) * time.Second
}

func due(list []event, now time.Time) []event {
	return slices.DeleteFunc(list, func(e event) bool { return !e.due(now) })
}

func (e event) due(now time.Time) bool {
	expression, err := schedule.Parse(e.cron)
	if err != nil {
		return false
	}
	return expression.Due(e.wall(now))
}

// wall is the local time as if it were UTC. Laravel compares the local time without its zone, so a clock change moves no run.
func (e event) wall(now time.Time) time.Time {
	if e.zone == nil {
		return now.UTC()
	}
	local := now.In(e.zone)
	return time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), 0, 0, time.UTC)
}

// describe tells the admin page when the event starts next. A delayed job waits in its queue after that.
func (e event) describe(now time.Time) live.ScheduledEvent {
	zone := e.zone
	if zone == nil {
		zone = time.UTC
	}
	out := live.ScheduledEvent{Name: strings.TrimPrefix(strings.TrimPrefix(e.name, e.cron), "php artisan "), Cron: e.cron, Timezone: zone.String()}
	if expression, err := schedule.Parse(e.cron); err == nil {
		if at, err := e.next(expression, now, zone); err == nil {
			unix := at.Unix()
			out.NextRunAt = &unix
		}
	}
	return out
}

// next follows the real time for a day, because a clock change skips or repeats local times. After that the local time is
// exact enough.
func (e event) next(expression schedule.Expression, now time.Time, zone *time.Location) (time.Time, error) {
	start, end := now.In(zone).ZoneBounds()
	if start.After(now.AddDate(0, 0, -1)) || !end.IsZero() && end.Before(now.AddDate(0, 0, 1)) {
		for at := now.Truncate(time.Minute).Add(time.Minute); at.Before(now.AddDate(0, 0, 2)); at = at.Add(time.Minute) {
			if expression.Due(e.wall(at)) {
				return at, nil
			}
		}
	}
	next, err := expression.Next(e.wall(now))
	return time.Date(next.Year(), next.Month(), next.Day(), next.Hour(), next.Minute(), 0, 0, zone), err
}

// describeAll puts the event that starts first at the top, and one that never starts at the end.
func describeAll(list []event, now time.Time) []live.ScheduledEvent {
	out := make([]live.ScheduledEvent, len(list))
	for i, e := range list {
		out[i] = e.describe(now)
	}
	start := func(e live.ScheduledEvent) int64 {
		if e.NextRunAt == nil {
			return math.MaxInt64
		}
		return *e.NextRunAt
	}
	slices.SortStableFunc(out, func(a, b live.ScheduledEvent) int { return cmp.Compare(start(a), start(b)) })
	return out
}
