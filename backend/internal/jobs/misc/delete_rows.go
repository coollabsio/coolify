package misc

import (
	"context"
	"log"
	"os"
	"path/filepath"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/sqltext"
	"app/internal/stopping"
)

// eraser deletes the rows of resources in one transaction. It has the effects of the model events that PHP fires for a
// forceDelete(), which internal/apiwrite does not know. Foreign keys with a cascade remove the rest.
type eraser struct {
	*apiwrite.Unit
	err error
}

func (e *eraser) exec(query sqltext.SQL, args ...any) {
	if e.err == nil {
		_, e.err = e.Tx.ExecContext(e.Ctx, query, args...)
	}
}

// tasks deletes the scheduled tasks that match the condition, with their executions.
func (e *eraser) tasks(condition sqltext.SQL, args ...any) {
	if e.err == nil {
		e.err = application.DeleteTasks(e.Unit, condition, args...)
	}
}

func (e *eraser) ids(query sqltext.SQL, args ...any) []int64 {
	if e.err != nil {
		return nil
	}
	ids, err := apiwrite.Column[int64](e.Ctx, e.Tx, query, args...)
	e.err = err
	return ids
}

// morphed deletes the rows of a table that point to a model with a type and an id column.
func (e *eraser) morphed(table, relation sqltext.SQL, class string, id int64) {
	e.exec(`DELETE FROM `+table+` WHERE `+relation+`_type=$1 AND `+relation+`_id=$2`, class, id)
}

// scans is the deleting event of HasImageScans.
func (e *eraser) scans(class string, id int64) {
	e.morphed("image_scans", "resource", class, id)
	e.morphed("image_scan_policies", "scope", class, id)
	e.morphed("image_scan_ignores", "resource", class, id)
	e.morphed("image_scan_notification_states", "resource", class, id)
}

// dns is the deleted event of ReleasesManagedDnsRecords. A failure must not stop the deletion.
func (e *eraser) dns(class string, id int64) {
	if e.err != nil {
		return
	}
	where, args := sqltext.SQL(`resource_type=$1 AND resource_id=$2`), []any{class, id}
	if class == `App\Models\Application` {
		where += ` OR resource_type='App\Models\ApplicationPreview' AND resource_id IN (SELECT id FROM application_previews WHERE application_id=$2)`
	}
	var found bool
	if found, e.err = e.Exists("managed_dns_record_references WHERE "+where, args...); !found || e.err != nil {
		return
	}
	e.AfterCommit(func(ctx context.Context) error {
		if e.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\ReleaseManagedDnsRecordsJob`, Args: handoff.Args{"resourceType": class, "resourceId": id}}) != nil {
			log.Printf("could not queue the managed DNS cleanup of %s %d", class, id)
		}
		return nil
	})
}

// volumeSchedules is volumeBackupSchedules()->each->delete(). Without it, the scheduler keeps running backups of
// volumes that no longer exist in Coolify.
func (e *eraser) volumeSchedules(r *stopping.Resource) {
	e.exec(`DELETE FROM scheduled_volume_backups WHERE (backupable_type,backupable_id) IN (SELECT v.type,v.id FROM (`+storagesOf+`) v)`, r.Class, r.ID)
}

// storagesOf selects the volumes and the file mounts of a resource, and of the parts of a service. They are in the
// order in which PHP reads them.
const storagesOf = `SELECT s.type, s.id, s.name, s.external, s.sqlite, o.n, s.kind FROM (
 SELECT $1::text AS class, $2::bigint AS id, 0 AS n WHERE $1::text<>'App\Models\Service'
 UNION ALL SELECT 'App\Models\ServiceApplication', id, 1 FROM service_applications WHERE $1::text='App\Models\Service' AND service_id=$2 AND deleted_at IS NULL
 UNION ALL SELECT 'App\Models\ServiceDatabase', id, 2 FROM service_databases WHERE $1::text='App\Models\Service' AND service_id=$2 AND deleted_at IS NULL
) o JOIN (
 SELECT 'App\Models\LocalPersistentVolume' AS type, id, name, coalesce(is_external, false) AS external, standalone_sqlite_id AS sqlite, 0 AS kind, resource_type, resource_id FROM local_persistent_volumes
 UNION ALL SELECT 'App\Models\LocalFileVolume', id, '', false, NULL, 1, resource_type, resource_id FROM local_file_volumes
) s ON s.resource_type=o.class AND s.resource_id=o.id`

func (e *eraser) serviceApplication(id int64) {
	class := `App\Models\ServiceApplication`
	e.scans(class, id)
	e.morphed("local_persistent_volumes", "resource", class, id)
	e.morphed("local_file_volumes", "resource", class, id)
	e.exec(`DELETE FROM service_applications WHERE id=$1`, id)
	e.dns(class, id)
}

func (e *eraser) serviceDatabase(id int64) {
	class := `App\Models\ServiceDatabase`
	e.scans(class, id)
	e.morphed("local_persistent_volumes", "resource", class, id)
	e.morphed("local_file_volumes", "resource", class, id)
	e.morphed("scheduled_database_backups", "database", class, id)
	e.exec(`DELETE FROM service_databases WHERE id=$1`, id)
}

// finish deletes the row of the resource itself, with the events that all resources share.
func (e *eraser) finish(r *stopping.Resource) {
	e.morphed("secret_manager_links", "resourceable", r.Class, r.ID)
	e.exec(`DELETE FROM `+sqltext.Name(r.Table)+` WHERE id=$1`, r.ID)
	e.morphed("stars", "starrable", r.Class, r.ID)
	if r.TeamID != nil {
		e.ClearSearchCache(*r.TeamID)
	}
}

// service is DeleteService::deleteLocal().
func (e *eraser) service(r *stopping.Resource) {
	for _, id := range e.ids(`SELECT id FROM service_applications WHERE service_id=$1 AND deleted_at IS NULL ORDER BY id`, r.ID) {
		e.serviceApplication(id)
	}
	for _, id := range e.ids(`SELECT id FROM service_databases WHERE service_id=$1 AND deleted_at IS NULL ORDER BY id`, r.ID) {
		e.serviceDatabase(id)
	}
	e.tasks("service_id=$1", r.ID)
	e.morphed("environment_variables", "resourceable", r.Class, r.ID)
	e.morphed("taggables", "taggable", r.Class, r.ID)
	e.finish(r)
}

func (e *eraser) database(r *stopping.Resource) {
	e.morphed("ssl_certificates", "resource", r.Class, r.ID)
	e.morphed("scheduled_database_backups", "database", r.Class, r.ID)
	e.morphed("taggables", "taggable", r.Class, r.ID)
	e.morphed("environment_variables", "resourceable", r.Class, r.ID)
	e.morphed("local_persistent_volumes", "resource", r.Class, r.ID)
	e.scans(r.Class, r.ID)
	e.finish(r)
}

func (e *eraser) application(r *stopping.Resource) {
	for _, id := range e.ids(`SELECT id FROM service_databases WHERE application_id=$1 ORDER BY id`, r.ID) {
		e.serviceDatabase(id)
	}
	e.morphed("environment_variables", "resourceable", r.Class, r.ID)
	e.exec(`DELETE FROM application_settings WHERE application_id=$1`, r.ID)
	e.morphed("local_persistent_volumes", "resource", r.Class, r.ID)
	e.tasks("application_id=$1", r.ID)
	e.morphed("taggables", "taggable", r.Class, r.ID)
	now := e.Now().Format("2006-01-02 15:04:05")
	e.exec(`UPDATE application_previews SET deleted_at=$2::timestamp, updated_at=$2::timestamp WHERE application_id=$1 AND deleted_at IS NULL`, r.ID, now)
	e.exec(`DELETE FROM application_deployment_queues WHERE application_id=$1::bigint::text`, r.ID)
	e.scans(r.Class, r.ID)
	e.finish(r)
	e.dns(r.Class, r.ID)
}

// deleteRows is deleteLocalResource(). It deletes everything or nothing.
func deleteRows(ctx context.Context, d *live.Deps, r *stopping.Resource) error {
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		e := &eraser{Unit: u}
		e.volumeSchedules(r)
		if r.Class != `App\Models\Service` {
			e.morphed("local_file_volumes", "resource", r.Class, r.ID)
		}
		switch r.Class {
		case `App\Models\Service`:
			e.service(r)
		case `App\Models\Application`:
			e.application(r)
		default:
			e.database(r)
		}
		return e.err
	})
	// The uuid is the name of a directory below the storage of Coolify.
	if err == nil && r.Class == `App\Models\Application` && safeUUID.MatchString(r.UUID) {
		if os.RemoveAll(filepath.Join(remote.ConfigFromEnv().StorageDir, "app/applications", r.UUID, "static-archives")) != nil {
			warn("cannot remove the static archives of application %d", r.ID)
		}
	}
	return err
}
