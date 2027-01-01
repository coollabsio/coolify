package backups

import (
	"context"
	"log"
	"maps"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/handoff"
	"app/internal/resourcestatus"
	"app/internal/stopping"
	"app/models"
)

// resourcesSQL selects the class, id and server of the resources of the schedules in chunk, which has id, kind and
// resource. It reads each resource by its primary key through chunk.
var resourcesSQL = func() string {
	const destination = `COALESCE(d.server_id, w.server_id) FROM `
	var parts []string
	for _, model := range slices.Sorted(maps.Keys(stopping.Tables)) {
		class := `App\Models\` + model
		parts = append(parts, `SELECT c.id AS schedule, '`+class+`' AS class, r.id, `+destination+`chunk c JOIN `+stopping.Tables[model]+` r ON r.id = c.resource AND r.deleted_at IS NULL`+apiwrite.DestinationJoins+` WHERE c.kind = '`+class+`'`)
	}
	// owner() is the service, or the application of a Compose deployment.
	parts = append(parts, `SELECT c.id AS schedule, 'App\Models\ServiceDatabase' AS class, x.id, `+destination+`chunk c JOIN service_databases x ON x.id = c.resource AND x.deleted_at IS NULL
		LEFT JOIN services s ON s.id = x.service_id AND s.deleted_at IS NULL LEFT JOIN applications a ON a.id = x.application_id AND a.deleted_at IS NULL
		LEFT JOIN standalone_dockers d ON d.id = COALESCE(s.destination_id, a.destination_id) AND COALESCE(s.destination_type, a.destination_type) = 'App\Models\StandaloneDocker'
		LEFT JOIN swarm_dockers w ON w.id = COALESCE(s.destination_id, a.destination_id) AND COALESCE(s.destination_type, a.destination_type) = 'App\Models\SwarmDocker'
		WHERE c.kind = 'App\Models\ServiceDatabase'`)
	return "SELECT r.schedule, r.class, r.id, v.id AS server FROM (" + strings.Join(parts, " UNION ALL ") + ") r(schedule, class, id, server) LEFT JOIN servers v ON v.id = r.server AND v.deleted_at IS NULL"
}()

type scheduled struct {
	id, resource int64
	kind         string // The class of the database.
	frequency    string
	found        bool // The database, application or service still exists.
	server       *int64
	appStatus    *string
	service      *string // The uuid.
	team         int64
	recovering   bool // Containers that a volume backup stopped still have to start.
	target       *target
}

func (m *manager) chunk(ctx context.Context, after *int64, query string) (list []*scheduled, err error) {
	rows, err := m.DB.QueryContext(ctx, query, after, managerChunk)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		s := &scheduled{}
		if err := rows.Scan(&s.id, &s.frequency, &s.kind, &s.resource, &s.found, &s.server, &s.appStatus, &s.service, &s.team, &s.recovering); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	return list, rows.Err()
}

var backupsSQL = `WITH chunk AS (
	SELECT id, frequency, database_type AS kind, database_id AS resource, database_type, database_id
	FROM scheduled_database_backups
	WHERE enabled AND ($1::bigint IS NULL OR id > $1) ORDER BY id LIMIT $2
)
SELECT b.id, b.frequency, b.database_type, b.database_id, r.id IS NOT NULL OR n.id IS NOT NULL, r.server, NULL, NULL, 0, false
FROM chunk b LEFT JOIN (` + resourcesSQL + `) r ON r.schedule = b.id
LEFT JOIN node_workloads n ON b.database_type = 'App\Models\NodeWorkload' AND n.id = b.database_id ORDER BY b.id`

var tasksSQL = `WITH chunk AS (
	SELECT t.id, t.frequency, CASE WHEN a.id IS NOT NULL THEN 'App\Models\Application' ELSE 'App\Models\Service' END AS kind,
		COALESCE(a.id, s.id) AS resource, a.id IS NOT NULL OR s.id IS NOT NULL OR n.id IS NOT NULL AS found, a.status, s.uuid, t.node_workload_id, t.team_id
	FROM scheduled_tasks t LEFT JOIN applications a ON a.id = t.application_id AND a.deleted_at IS NULL LEFT JOIN services s ON s.id = t.service_id AND s.deleted_at IS NULL
	LEFT JOIN node_workloads n ON n.id = t.node_workload_id
	WHERE t.enabled AND ($1::bigint IS NULL OR t.id > $1) ORDER BY t.id LIMIT $2
)
SELECT b.id, b.frequency, CASE WHEN b.node_workload_id IS NOT NULL THEN 'App\Models\NodeWorkload' ELSE '' END, COALESCE(b.node_workload_id, 0), b.found, r.server, b.status, b.uuid, b.team_id, false
FROM chunk b LEFT JOIN (` + resourcesSQL + `) r ON r.schedule = b.id ORDER BY b.id`

// backupsAndTasks starts them in turn, so that neither type waits for all of the other.
func (m *manager) backupsAndTasks(ctx context.Context) error {
	var lastBackup, lastTask *int64
	for {
		var backups, tasks []*scheduled
		var err error
		if m.includes("backups") {
			if backups, err = m.chunk(ctx, lastBackup, backupsSQL); err != nil {
				return err
			}
		}
		if m.includes("tasks") {
			if tasks, err = m.chunk(ctx, lastTask, tasksSQL); err != nil {
				return err
			}
		}
		if len(backups) == 0 && len(tasks) == 0 {
			return nil
		}
		if n := len(backups); n > 0 {
			lastBackup = &backups[n-1].id
		}
		if n := len(tasks); n > 0 {
			lastTask = &tasks[n-1].id
		}
		nodeBackups, localBackups := split(backups)
		nodeTasks, localTasks := split(tasks)
		m.nodeDatabaseSchedules(ctx, nodeBackups)
		m.nodeTaskSchedules(ctx, nodeTasks)
		dueBackups, dueTasks := m.dueSchedules(ctx, "backup", localBackups, m.removeBackup), m.dueSchedules(ctx, "task", localTasks, m.removeTask)
		for i := range max(len(dueBackups), len(dueTasks)) {
			if i < len(dueBackups) {
				m.each("backup", dueBackups[i], func(b *scheduled) error {
					return m.start(ctx, occurrenceOf("scheduled-backup", "database-backup", b.frequency, b.id, b.target), b.target.skipReason())
				})
			}
			if i < len(dueTasks) {
				m.each("task", dueTasks[i], func(t *scheduled) error { return m.startTask(ctx, t) })
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

// split separates the schedules of cluster resources.
func split(list []*scheduled) (node, local []*scheduled) {
	for _, s := range list {
		if s.kind == `App\Models\NodeWorkload` {
			node = append(node, s)
		} else {
			local = append(local, s)
		}
	}
	return node, local
}

func (m *manager) each(kind string, s *scheduled, run func(*scheduled) error) {
	if err := run(s); err != nil {
		log.Printf("backups: cannot start %s %d", kind, s.id)
	}
}

// dueSchedules removes the schedules without a resource or server, and returns the due ones.
func (m *manager) dueSchedules(ctx context.Context, kind string, list []*scheduled, remove func(context.Context, *scheduled) error) (due []*scheduled) {
	for _, s := range list {
		m.each(kind, s, func(s *scheduled) (err error) {
			if s.target, err = m.server(ctx, s.server); err != nil {
				return err
			}
			if !s.found || s.target == nil {
				return remove(ctx, s)
			}
			ready, err := m.due(s.frequency, s.target)
			if ready {
				due = append(due, s)
			}
			return err
		})
	}
	return due
}

// removeBackup deletes the schedule of a deleted database. While DeleteResourceJob still has to delete the backup files,
// the schedule stays, because the job finds the files with it.
func (m *manager) removeBackup(ctx context.Context, b *scheduled) error {
	model := strings.TrimPrefix(b.kind, `App\Models\`)
	table, trashed := stopping.Tables[model], ""
	if model == "ServiceDatabase" {
		table, trashed = "service_databases", " OR EXISTS (SELECT 1 FROM services s WHERE s.id = r.service_id AND s.deleted_at IS NOT NULL)"
	}
	if table != "" {
		var deleting bool
		if err := m.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM `+table+` r WHERE r.id = $1 AND (r.deleted_at IS NOT NULL`+trashed+`))`, b.resource).Scan(&deleting); err != nil {
			return err
		}
		if deleting {
			m.skip("backup", "database_being_deleted", b.id)
			return nil
		}
	}
	if err := deleteRow[models.ScheduledDatabaseBackup](ctx, m.Deps, b.id); err != nil {
		return err
	}
	m.skip("backup", "database_or_server_deleted", b.id)
	return nil
}

func (m *manager) removeTask(ctx context.Context, t *scheduled) error {
	if err := deleteRow[models.ScheduledTask](ctx, m.Deps, t.id); err != nil {
		return err
	}
	m.skip("task", "resource_or_server_deleted", t.id)
	return nil
}

func (m *manager) startTask(ctx context.Context, t *scheduled) error {
	reason := t.target.skipReason()
	if reason == "" && t.appStatus != nil && !strings.Contains(*t.appStatus, "running") {
		reason = "application_not_running"
	}
	if reason == "" && t.service != nil {
		status, err := m.serviceStatus(ctx, *t.service)
		if err != nil {
			return err
		}
		if !strings.Contains(status, "running") {
			reason = "service_not_running"
		}
	}
	return m.start(ctx, occurrenceOf("scheduled-task", "scheduled-task", t.frequency, t.id, t.target), reason)
}

// serviceStatus is the status attribute of a service.
func (m *manager) serviceStatus(ctx context.Context, uuid string) (string, error) {
	starting := false
	if err := m.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		starting, err = databaseops.LatestRunning(u, uuid)
		return err
	}); err != nil || starting {
		return "starting:unhealthy", err
	}
	parts, err := apiwrite.Column[string](ctx, m.DB, `SELECT COALESCE(x.status, '') || CASE WHEN x.exclude_from_status THEN ':excluded' ELSE '' END FROM services s JOIN (
			SELECT service_id, status, exclude_from_status, is_removed_from_compose, deleted_at FROM service_applications UNION ALL SELECT service_id, status, exclude_from_status, is_removed_from_compose, deleted_at FROM service_databases
		) x ON x.service_id = s.id WHERE s.uuid = $1 AND x.deleted_at IS NULL AND NOT COALESCE(x.is_removed_from_compose, false)`, uuid)
	return resourcestatus.ServiceStatus(parts), err
}

// recoverVolumeBackups starts the recovery of runs that left stopped containers or partial uploads.
func (m *manager) recoverVolumeBackups(ctx context.Context) error {
	dispatched := 0
	var last *int64
	for {
		ids, err := apiwrite.Column[int64](ctx, m.DB, `SELECT id FROM scheduled_volume_backup_executions WHERE (stop_recovery_pending OR s3_cleanup_pending) AND NOT recovery_needs_attention AND ($1::bigint IS NULL OR id > $1) ORDER BY id LIMIT $2`, last, managerChunk)
		if err != nil || len(ids) == 0 {
			return err
		}
		last = &ids[len(ids)-1]
		for _, id := range ids {
			if dispatched >= recoveryDispatches {
				return nil
			}
			waits, err := m.waitsForServer(ctx, id)
			if err != nil {
				return err
			}
			if waits {
				continue
			}
			added, err := m.Cache().Add(ctx, "volume-backup-recovery-dispatched:"+itoa(id), "1", recoveryInterval)
			if err != nil {
				return err
			}
			if !added {
				continue
			}
			if err := m.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\VolumeBackupRecoveryJob`, Args: handoff.Args{"execution": handoff.Model("ScheduledVolumeBackupExecution", id)}}); err != nil {
				return err
			}
			dispatched++
		}
	}
}

// waitsForServer reports stopped containers on a server that does not answer now.
func (m *manager) waitsForServer(ctx context.Context, execution int64) (bool, error) {
	var stopped bool
	var kind string
	var resource int64
	if err := m.DB.QueryRowContext(ctx, `SELECT x.stop_recovery_pending, COALESCE(b.backupable_type, ''), COALESCE(b.backupable_id, 0) FROM scheduled_volume_backup_executions x LEFT JOIN scheduled_volume_backups b ON b.id = x.scheduled_volume_backup_id WHERE x.id = $1`, execution).
		Scan(&stopped, &kind, &resource); err != nil || !stopped {
		return false, err
	}
	id, err := volumeServer(ctx, m.DB, kind, resource)
	if err != nil {
		return false, err
	}
	s, err := m.server(ctx, id)
	return s != nil && !s.functional, err
}

const volumesSQL = `SELECT b.id, b.frequency, b.backupable_type, b.backupable_id,
		CASE b.backupable_type WHEN 'App\Models\LocalPersistentVolume' THEN EXISTS (SELECT 1 FROM local_persistent_volumes v WHERE v.id = b.backupable_id)
			WHEN 'App\Models\LocalFileVolume' THEN EXISTS (SELECT 1 FROM local_file_volumes v WHERE v.id = b.backupable_id)
			WHEN 'App\Models\NodeVolume' THEN EXISTS (SELECT 1 FROM node_volumes v WHERE v.id = b.backupable_id) ELSE false END, NULL::bigint, NULL, NULL, b.team_id,
		EXISTS (SELECT 1 FROM scheduled_volume_backup_executions x WHERE x.scheduled_volume_backup_id = b.id AND x.stop_recovery_pending)
	FROM scheduled_volume_backups b WHERE b.enabled AND ($1::bigint IS NULL OR b.id > $1) ORDER BY b.id LIMIT $2`

func (m *manager) volumeBackups(ctx context.Context) error {
	var last *int64
	for {
		list, err := m.chunk(ctx, last, volumesSQL)
		if err != nil || len(list) == 0 {
			return err
		}
		last = &list[len(list)-1].id
		for _, b := range list {
			m.each("volume backup", b, func(b *scheduled) error { return m.volumeBackup(ctx, b) })
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func (m *manager) volumeBackup(ctx context.Context, b *scheduled) error {
	if b.kind == `App\Models\NodeVolume` {
		return m.nodeVolumeSchedule(ctx, b)
	}
	if b.recovering {
		m.skip("volume backup", "stopped_container_recovery_pending", b.id)
		return nil
	}
	if !b.found {
		// The cleanup deletes the archives on the backup storages of the team, so it runs on the queue.
		added, err := m.Cache().Add(ctx, "scheduled-volume-backup-cleanup-dispatched:"+itoa(b.id), "1", orphanInterval)
		if err == nil && added {
			err = m.Queue.Push(ctx, handoff.Job{Class: `App\Actions\Shared\DeleteScheduledVolumeBackup`, Args: handoff.Args{"backup": handoff.Model("ScheduledVolumeBackup", b.id)}})
		}
		m.skip("volume backup", "resource_deleted", b.id)
		return err
	}
	id, err := volumeServer(ctx, m.DB, b.kind, b.resource)
	if err != nil {
		return err
	}
	s, err := m.server(ctx, id)
	if err != nil {
		return err
	}
	if s == nil {
		m.skip("volume backup", "server_missing", b.id)
		return nil
	}
	if due, err := m.due(b.frequency, s); err != nil || !due {
		return err
	}
	reason := ""
	if !s.functional {
		reason = "server_not_functional"
	} else if m.Instance.Cloud && b.team != 0 {
		paid, err := models.PluckOwned[models.Subscription, bool](m.Write.Context(ctx), b.team, "stripe_invoice_paid", "id LIMIT 1", "true")
		if err != nil {
			return err
		}
		if len(paid) == 0 || !paid[0] {
			reason = "subscription_unpaid"
		}
	}
	return m.start(ctx, occurrenceOf("scheduled-volume-backup", "volume-backup", b.frequency, b.id, s), reason)
}
