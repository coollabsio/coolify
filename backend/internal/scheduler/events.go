// Package scheduler starts the work of the schedule in app/Console/Kernel.php that Go can do.
// App\Queue\GoScheduler has the same list, and PHP keeps all other events.
package scheduler

import (
	"cmp"
	"context"
	"hash/crc32"
	"os"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/jobs/backups"
	"app/internal/live"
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
	automatic               bool
	zone                    *time.Location
}

func loadSettings(ctx context.Context, d *live.Deps) (s settings, err error) {
	var zone string
	err = d.DB.QueryRowContext(ctx, `SELECT COALESCE(update_check_frequency, ''), COALESCE(auto_update_frequency, ''), is_auto_update_enabled, COALESCE(instance_timezone, '') FROM instance_settings WHERE id = 0`).
		Scan(&s.updateCheck, &s.autoUpdate, &s.automatic, &zone)
	s.updateCheck = cmp.Or(s.updateCheck, hourly)
	if s.zone = apiwrite.Timezone(zone); s.zone == nil {
		s.zone = time.UTC
	}
	return s, err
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
		{name: "cleanup:scheduled-job-occurrences", cron: "0 4 * * *", oneServer: true, run: func(ctx context.Context, d *live.Deps) error { return schedule.Deliveries{Deps: d}.DeleteOld(ctx) }},
		job("ApiTokenExpirationWarningJob", hourly),
		job("CheckMissingDatabaseBackupsJob", hourly),
		job("CheckMissingVolumeBackupsJob", hourly),
		job("RevalidateUnusableS3StoragesJob", hourly),
		job("ReconcileGithubRunnersJob", everyMinute),
	}
	if os.Getenv("APP_ENV") == "local" {
		list = append(list, job("CleanupInstanceStuffsJob", everyMinute), job("CheckHelperImageJob", "*/10 * * * *"), job("ServerManagerJob", everyMinute))
	} else {
		fromCDN := func(name, cron string) event { return delayed(name, cron, s.zone, cdnDelay(cron, d.Now())) }
		list = append(list, fromCDN("PullTemplatesFromCDN", s.updateCheck), fromCDN("PullChangelog", s.updateCheck), job("CleanupInstanceStuffsJob", "*/2 * * * *"), fromCDN("CheckForUpdatesJob", s.updateCheck))
		if s.automatic {
			list = append(list, fromCDN("UpdateCoolifyJob", s.autoUpdate))
		}
		list = append(list, job("ServerManagerJob", everyMinute), job("RegenerateSslCertJob", "0 1,13 * * *"), job("CleanupOrphanedPreviewContainersJob", daily))
	}
	return append(list, dispatchers(d.Instance.Cloud)...)
}

// dispatchers start the due backups, tasks and Docker cleanups. They run here and not on a queue, because a long queue
// could delay them past the catch-up window. In the concurrent mode a slow type cannot make another type skip a run.
func dispatchers(cloud bool) (list []event) {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("SCHEDULED_JOBS_DISPATCH_MODE")))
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
	id := cmp.Or(os.Getenv("APP_ID"), os.Getenv("APP_KEY"))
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
	if e.zone != nil {
		// Laravel compares the local time without its zone, so a clock change moves no run.
		local := now.In(e.zone)
		now = time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), 0, 0, time.UTC)
	}
	return expression.Due(now.UTC())
}
