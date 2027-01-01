package backups

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/config"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/nodeadmin"
	"app/internal/phptime"
	"app/internal/remote"
	"app/internal/schedule"
	"app/models"
)

const (
	managerLock         = 90 * time.Second
	managerChunk        = 100
	recoveryInterval    = 5 * time.Minute
	recoveryDispatches  = 100
	orphanInterval      = time.Hour
	dockerCleanupLock   = 660 * time.Second // CleanupDocker::overlapLockExpiresAfter()
	interruptedMessage  = "Docker cleanup was interrupted: its worker stopped before the cleanup finished."
	managerClass        = `App\Jobs\ScheduledJobManager`
	defaultCleanupTimes = "0 * * * *"
)

// ScheduleTypes are the schedule types that run apart in the concurrent mode, in the order of PHP.
var ScheduleTypes = []string{"backups", "tasks", "volume-backups", "docker-cleanups"}

var deliveryTypes = map[string][]string{"backups": {"database-backup"}, "tasks": {"scheduled-task"}, "volume-backups": {"volume-backup"}, "docker-cleanups": {"docker-cleanup", schedule.NodeImageCleanup}}

func init() {
	live.Register("ScheduledJobManager", func(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
		kind, err := managerType(raw)
		if err != nil {
			return err
		}
		return manage(ctx, d, kind)
	}, live.Options{Overlap: &live.Overlap{ExpireAfter: managerLock, Key: func(ctx context.Context, d *live.Deps, raw json.RawMessage) (string, error) {
		kind, err := managerType(raw)
		if err != nil {
			return "", err
		}
		clearStaleLock(ctx, d, kind)
		return managerLockName(kind), nil
	}}})
}

func managerType(raw json.RawMessage) (string, error) {
	var args struct{ Type *string }
	if err := json.Unmarshal(raw, &args); err != nil || args.Type == nil {
		return "", err
	}
	if deliveryTypes[*args.Type] == nil {
		return "", fmt.Errorf("Unknown scheduled job type [%s].", *args.Type)
	}
	return *args.Type, nil
}

func managerLockName(kind string) string {
	if kind == "" {
		return "scheduled-job-manager"
	}
	return "scheduled-job-manager:" + kind
}

// clearStaleLock removes a lock without an expiry, which would block all schedules forever.
func clearStaleLock(ctx context.Context, d *live.Deps, kind string) {
	key := d.CachePrefix + "laravel-queue-overlap:" + managerClass + ":" + managerLockName(kind)
	if ttl, err := d.Queue.Redis.TTL(ctx, key).Result(); err != nil {
		log.Print("backups: cannot check the lock of the schedules")
	} else if ttl == -1 {
		log.Print("backups: removed a stale lock of the schedules")
		d.Queue.Redis.Del(ctx, key)
	}
}

// Dispatch is scheduled:dispatch: it starts the due schedules of one type, or of all types for an empty name. A run in PHP
// or Go that still holds the lock makes it do nothing.
func Dispatch(ctx context.Context, d *live.Deps, kind string) error {
	clearStaleLock(ctx, d, kind)
	release, ok, err := d.Cache().Lock(ctx, "laravel-queue-overlap:"+managerClass+":"+managerLockName(kind), managerLock)
	if err != nil || !ok {
		return err
	}
	defer release()
	return manage(ctx, d, kind)
}

// manager is one run. All schedules are compared with the same time.
type manager struct {
	schedule.Deliveries
	kind                string
	now                 time.Time
	dispatched, skipped int
	servers             map[int64]*target
}

// target is a server with the facts that decide about a schedule.
type target struct {
	id           int64
	zone         *time.Location
	functional   bool
	team         *int64
	unpaid       bool // Only on Coolify Cloud.
	frequency    string
	volumes, net bool
}

func manage(ctx context.Context, d *live.Deps, kind string) error {
	m := &manager{Deliveries: schedule.Deliveries{Deps: d}, kind: kind, now: d.Now(), servers: map[int64]*target{}}
	m.started(ctx)
	var types []string
	if kind != "" {
		types = deliveryTypes[kind]
	}
	m.step("recover lost occurrences", func() error { return m.RecoverStale(ctx, types) })
	m.step("end interrupted occurrences", func() error { return m.FailInterrupted(ctx, types, workerTimeout()) })
	m.step("publish pending occurrences", func() error { return m.PublishPending(ctx, types) })
	if m.includes("backups") || m.includes("tasks") {
		m.step("start backups and tasks", func() error { return m.backupsAndTasks(ctx) })
	}
	if m.includes("volume-backups") {
		m.step("start volume backups", func() error {
			if err := m.recoverVolumeBackups(ctx); err != nil {
				return err
			}
			return m.volumeBackups(ctx)
		})
	}
	if m.includes("docker-cleanups") {
		m.step("start Docker cleanups", func() error {
			if err := m.failInterruptedCleanups(ctx); err != nil {
				return err
			}
			return m.dockerCleanups(ctx)
		})
		m.step("start image cleanups of cluster servers", func() error { return m.nodeImageCleanups(ctx) })
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	log.Printf("backups: the schedules (%s) started %d jobs and skipped %d in %s", managerLockName(kind), m.dispatched, m.skipped, d.Now().Sub(m.now).Round(time.Millisecond))
	d.Cache().Put(ctx, "scheduled-job-manager:heartbeat", phptime.ISO(d.Now()), 300*time.Second)
	return nil
}

// step logs a failure, so that one type of schedule does not stop the others.
func (m *manager) step(name string, run func() error) {
	if err := run(); err != nil {
		log.Printf("backups: the schedules cannot %s", name)
	}
}

func (m *manager) includes(kind string) bool { return m.kind == "" || m.kind == kind }

// workerTimeout is horizon.worker_timeout.
func workerTimeout() time.Duration {
	return seconds(int64(min(max(config.Get().Worker.Timeout, defaultVolumeTimeout+600), 85800)))
}

func (m *manager) started(ctx context.Context) {
	key := managerLockName(m.kind) + ":last-started-at"
	if text, found, err := m.Cache().Get(ctx, key); err == nil && found {
		if last, err := time.Parse(time.RFC3339, text); err == nil && m.now.Sub(last) > schedule.CatchUpWindow {
			log.Print("backups: the schedules started late; occurrences before the catch-up window do not run")
		}
	}
	m.Cache().Put(ctx, key, phptime.ISO(m.now), 24*time.Hour)
}

// server returns nil for a missing server.
func (m *manager) server(ctx context.Context, id *int64) (*target, error) {
	if id == nil {
		return nil, nil
	}
	if s, found := m.servers[*id]; found {
		return s, nil
	}
	list, err := m.loadServers(ctx, "s.id = $1 ORDER BY t.id LIMIT 1", *id)
	if err != nil {
		return nil, err
	}
	m.servers[*id] = nil
	if len(list) > 0 {
		m.servers[*id] = list[0]
	}
	return m.servers[*id], nil
}

func (m *manager) loadServers(ctx context.Context, where string, args ...any) ([]*target, error) {
	rows, err := m.DB.QueryContext(ctx, `SELECT s.id, COALESCE(t.server_timezone, ''), `+remote.FunctionalServer+`,
			team.id, COALESCE((SELECT x.stripe_invoice_paid FROM subscriptions x WHERE x.team_id = team.id ORDER BY x.id LIMIT 1), false),
			COALESCE(t.docker_cleanup_frequency, '`+defaultCleanupTimes+`'), COALESCE(t.delete_unused_volumes, false), COALESCE(t.delete_unused_networks, false)
		FROM servers s LEFT JOIN server_settings t ON t.server_id = s.id LEFT JOIN teams team ON team.id = s.team_id WHERE s.deleted_at IS NULL AND `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*target
	for rows.Next() {
		s := &target{}
		var zone string
		var paid bool
		if err := rows.Scan(&s.id, &zone, &s.functional, &s.team, &paid, &s.frequency, &s.volumes, &s.net); err != nil {
			return nil, err
		}
		if s.zone = apiwrite.Timezone(zone); s.zone == nil {
			s.zone = time.UTC // app.timezone
		}
		s.unpaid = m.Instance.Cloud && !paid && (s.team == nil || *s.team != 0)
		list = append(list, s)
	}
	return list, rows.Err()
}

func (s *target) skipReason() string {
	switch {
	case !s.functional:
		return "server_not_functional"
	case s.unpaid:
		return "subscription_unpaid"
	}
	return ""
}

// due checks the time of a schedule before the queries that are more expensive.
func (m *manager) due(frequency string, s *target) (bool, error) {
	cron, err := schedule.Parse(frequency)
	if err != nil {
		return false, err
	}
	return !cron.Previous(m.now.In(s.zone), schedule.CatchUpWindow).IsZero(), nil
}

func (m *manager) skip(kind, reason string, id int64) {
	m.skipped++
	log.Printf("backups: skipped %s %d: %s", kind, id, reason)
}

// start queues the job of a due occurrence, or records that the occurrence was skipped for the reason.
func (m *manager) start(ctx context.Context, o schedule.Occurrence, reason string) error {
	if reason != "" {
		recorded, err := m.Skipped(ctx, o, m.now)
		if recorded {
			m.skip(o.JobType, reason, o.Resource)
		}
		return err
	}
	published, err := m.Publish(ctx, o, m.now)
	if published {
		m.dispatched++
	}
	return err
}

func occurrenceOf(prefix, jobType, frequency string, id int64, s *target) schedule.Occurrence {
	return schedule.Occurrence{Key: prefix + ":" + itoa(id), Frequency: frequency, Zone: s.zone, JobType: jobType, Resource: id}
}

// failInterruptedCleanups is DockerCleanupJob::failInterruptedExecutions().
func (m *manager) failInterruptedCleanups(ctx context.Context) error {
	ids, err := models.Pluck[models.DockerCleanupExecution, int64](m.Write.Context(ctx), "id", "id", "status = 'running' AND finished_at IS NULL AND created_at < $1", phptime.DateTime(m.Now().Add(-dockerCleanupLock)))
	if err != nil {
		return err
	}
	for _, id := range ids {
		teams, err := apiwrite.Column[cleanupOwner](ctx, m.DB, `UPDATE docker_cleanup_executions SET status = 'failed', message = $2, finished_at = $3::timestamp, updated_at = $3::timestamp WHERE id = $1 AND status = 'running' AND finished_at IS NULL
			RETURNING (SELECT json_build_object('server', s.id, 'team', t.id) FROM servers s JOIN teams t ON t.id = s.team_id WHERE s.id = docker_cleanup_executions.server_id AND s.deleted_at IS NULL)`, id, interruptedMessage, phptime.DateTime(m.Now()))
		if err != nil {
			return err
		}
		if len(teams) == 0 {
			continue
		}
		if err := m.Queue.Push(ctx, handoff.Job{Class: `App\Events\DockerCleanupDone`, Args: handoff.Args{"execution": handoff.Model("DockerCleanupExecution", id)}}); err != nil {
			return err
		}
		if err := notify(ctx, m.Deps, teams[0].Team, `Server\DockerCleanupFailed`, handoff.Args{"server": handoff.Model("Server", teams[0].Server), "message": "Docker cleanup job failed with the following error: " + interruptedMessage}); err != nil {
			return err
		}
	}
	return nil
}

type cleanupOwner struct {
	Server int64
	Team   *int64
}

func (o *cleanupOwner) Scan(value any) error {
	switch raw := value.(type) {
	case []byte:
		return json.Unmarshal(raw, o)
	case string:
		return json.Unmarshal([]byte(raw), o)
	}
	return nil // The server is gone.
}

func (m *manager) dockerCleanups(ctx context.Context) error {
	where := `s.ip NOT IN ` + remote.PlaceholderIPs
	if m.Instance.Cloud {
		where += ` AND (s.team_id = 0 OR EXISTS (SELECT 1 FROM subscriptions x WHERE x.team_id = team.id AND x.stripe_invoice_paid))`
	}
	servers, err := m.loadServers(ctx, where+" ORDER BY s.id")
	if err != nil {
		return err
	}
	for _, s := range servers {
		if err := m.dockerCleanup(ctx, s); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Printf("backups: cannot start the Docker cleanup of server %d", s.id)
		}
	}
	return nil
}

// nodeImageCleanups is processNodeImageCleanups(), the image cleanup of each cluster server (decision 0027).
func (m *manager) nodeImageCleanups(ctx context.Context) error {
	db := m.Write.Context(ctx)
	if enabled, err := clusternode.Enabled(db); err != nil || !enabled {
		return err
	}
	nodes, err := models.List[models.Node](db, "id", "is_usable")
	if err != nil {
		return err
	}
	for _, node := range nodes {
		if err := m.nodeImageCleanup(ctx, node); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Printf("backups: cannot start the image cleanup of cluster server %d", node.ID)
		}
	}
	return nil
}

func (m *manager) nodeImageCleanup(ctx context.Context, node *models.Node) error {
	t := &target{zone: time.UTC}
	if settings, ok := node.Settings.Decode().(*apiwrite.Map); ok {
		if zone := apiwrite.Timezone(apiwrite.String(settings.Get("server_timezone"))); zone != nil {
			t.zone = zone
		}
	}
	frequency := cmp.Or(node.ImageCleanupFrequency, "0 0 * * *")
	if due, err := m.due(frequency, t); err != nil || !due {
		return err
	}
	reason := ""
	if supported, known := clusternode.Supports(node, nodeadmin.ImageCleanupCommand); !node.IsReachable {
		reason = "node_offline"
	} else if !known || !supported {
		reason = "node_capability_missing"
	}
	return m.start(ctx, occurrenceOf(schedule.NodeImageCleanup, schedule.NodeImageCleanup, frequency, node.ID, t), reason)
}

func (m *manager) dockerCleanup(ctx context.Context, s *target) error {
	if due, err := m.due(s.frequency, s); err != nil || !due {
		return err
	}
	o := occurrenceOf("docker-cleanup", "docker-cleanup", s.frequency, s.id, s)
	o.Payload = map[string]bool{"delete_unused_volumes": s.volumes, "delete_unused_networks": s.net}
	return m.start(ctx, o, s.skipReason())
}
