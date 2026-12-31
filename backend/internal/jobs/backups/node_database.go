package backups

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/nodebackup"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/schedule"
	"app/internal/throttle"
	wk "app/internal/workload"
	"app/models"
)

const nodeDatabaseFailed = `App\Notifications\Database\BackupFailed`

func nodeTeam(ctx context.Context, d *live.Deps, b *databaseSchedule) (*int64, error) {
	return findTeam(ctx, d.DB, b.team)
}

func nodeDatabaseBackup(ctx context.Context, d *live.Deps, b *databaseSchedule, due occurrence) (err error) {
	team, err := nodeTeam(ctx, d, b)
	if err != nil {
		return err
	}
	if team != nil {
		defer func() {
			if eventErr := event(ctx, d, "BackupCreated", *team); eventErr != nil && err == nil {
				err = eventErr
			}
		}()
	}
	workload, err := nodebackup.DumpWorkloadOf(d.Write.Context(ctx), nodebackup.NodeWorkloadClass(), b.databaseID)
	if err != nil {
		return err
	}
	if team == nil {
		return errors.New("The team of the backup no longer exists.")
	}
	if err := markStaleNodeDatabaseExecutions(ctx, d, b); err != nil {
		log.Printf("backups: cannot end the stale executions of backup %s", b.uuid)
	}
	deadline := d.Now().Add(seconds(b.timeout))
	var databases []string
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		databases, err = nodebackup.DatabaseNames(u, workload, b.dumpAll, b.databases.String)
		return err
	}); err != nil {
		return err
	}
	runHadProblem := false
	for _, database := range databases {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		execution, err := createNodeDatabaseExecution(ctx, d, workload, b, database)
		if err != nil {
			return err
		}
		if err := event(ctx, d, "BackupCreated", *team); err != nil {
			return err
		}
		dump, err := runNodeDatabaseDump(ctx, d, workload, b, execution, deadline)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			runHadProblem = true
			message := nodebackup.Redact(ctx, d, backupstorage.Database, &workload.ID, b.id, err.Error())
			if _, updateErr := d.DB.ExecContext(ctx, `UPDATE database_backup_s3_replicas SET s3_uploaded=false, updated_at=$2 WHERE execution_id=$1 AND s3_uploaded IS NULL`, execution.ID, phptime.DateTime(d.Now())); updateErr != nil {
				log.Printf("backups: cannot update the copies of backup %s", b.uuid)
			}
			if refreshErr := backupstorage.Database.RefreshSummary(ctx, d, execution.ID); refreshErr != nil {
				log.Printf("backups: cannot refresh the summary of backup %s", b.uuid)
			}
			if updateErr := updateRow[models.ScheduledDatabaseBackupExecution](ctx, d, execution.ID, apiwrite.M("status", "failed", "message", message, "finished_at", phptime.DateTime(d.Now()))); updateErr != nil {
				return updateErr
			}
			notifyNodeDatabase(ctx, d, team, workload, b, database, `Database\BackupFailed`, handoff.Args{"output": message, "database_name": database})
			continue
		}
		if _, err := d.DB.ExecContext(ctx, `UPDATE database_backup_s3_replicas SET s3_uploaded=true, updated_at=$2 WHERE execution_id=$1`, execution.ID, phptime.DateTime(d.Now())); err != nil {
			return err
		}
		if err := backupstorage.Database.RefreshSummary(ctx, d, execution.ID); err != nil {
			return err
		}
		if err := updateRow[models.ScheduledDatabaseBackupExecution](ctx, d, execution.ID, apiwrite.M(
			"status", "success", "size", dump.Size, "sha256", dump.SHA256, "local_storage_deleted", true, "finished_at", phptime.DateTime(d.Now()))); err != nil {
			return err
		}
		notifyNodeDatabase(ctx, d, team, workload, b, database, `Database\BackupSuccess`, handoff.Args{"database_name": database})
	}
	if err := b.removeOld(ctx); err != nil {
		log.Printf("backups: the retention cleanup of backup %s failed", b.uuid)
	}
	if !runHadProblem {
		if err := nodeDatabaseRecovered(ctx, d, b, workload, *team); err != nil {
			return err
		}
	}
	if due.UUID != nil {
		if err := (schedule.Deliveries{Deps: d}).Complete(ctx, *due.UUID, live.ID(ctx)); err != nil {
			return err
		}
	}
	return nil
}

func notifyNodeDatabase(ctx context.Context, d *live.Deps, team *int64, workload *models.NodeWorkload, b *databaseSchedule, database, class string, args handoff.Args) {
	args["backup"] = handoff.Model("ScheduledDatabaseBackup", b.id)
	args["database"] = handoff.Model("NodeWorkload", workload.ID)
	if err := notify(ctx, d, team, class, args); err != nil {
		log.Printf("backups: cannot send a notification for backup %s", b.uuid)
	}
}

func markStaleNodeDatabaseExecutions(ctx context.Context, d *live.Deps, b *databaseSchedule) error {
	cutoff := phptime.DateTime(d.Now().Add(-2 * seconds(b.timeout)))
	_, err := d.DB.ExecContext(ctx, `UPDATE scheduled_database_backup_executions SET status='failed', message=$2, finished_at=$3, updated_at=$3
		WHERE scheduled_database_backup_id=$1 AND status='running' AND created_at < $4`,
		b.id, "Marked as failed - backup execution exceeded maximum allowed time", phptime.DateTime(d.Now()), cutoff)
	return err
}

func newNodeExecutionUUID(ctx context.Context, d *live.Deps) (string, error) {
	for range 3 {
		id, err := apiwrite.NewPublicID()
		if err != nil {
			return "", err
		}
		uuid := executionID(ctx, 16) + id[:8]
		exists, err := models.Exists[models.ScheduledDatabaseBackupExecution](d.Write.Context(ctx), "uuid=$1", uuid)
		if err != nil || !exists {
			return uuid, err
		}
	}
	return "", errors.New("Unable to generate unique UUID for backup execution after 3 attempts")
}

func createNodeDatabaseExecution(ctx context.Context, d *live.Deps, workload *models.NodeWorkload, b *databaseSchedule, database string) (*models.ScheduledDatabaseBackupExecution, error) {
	uuid, err := newNodeExecutionUUID(ctx, d)
	if err != nil {
		return nil, err
	}
	engine := wk.Engine(workload)
	key := nodebackup.DumpKey(workload.TeamID, workload, engine.Type, database, d.Now())
	var execution *models.ScheduledDatabaseBackupExecution
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		execution, err = models.Create[models.ScheduledDatabaseBackupExecution](u.Ctx, apiwrite.M(
			"uuid", uuid, "database_name", database, "filename", key, "scheduled_database_backup_id", b.id, "local_storage_deleted", false))
		if err != nil {
			return err
		}
		var storageID any
		if b.storage.Valid {
			storageID = b.storage.Int64
		}
		_, err = models.Create[models.DatabaseBackupS3Replica](u.Ctx, apiwrite.M("execution_id", execution.ID, "s3_storage_id", storageID))
		return err
	})
	return execution, err
}

func runNodeDatabaseDump(ctx context.Context, d *live.Deps, workload *models.NodeWorkload, b *databaseSchedule, execution *models.ScheduledDatabaseBackupExecution, deadline time.Time) (nodebackup.Result, error) {
	engine := wk.Engine(workload)
	if engine == nil || !engine.Dumps {
		return nodebackup.Result{}, &wk.Refusal{Message: nodebackup.DumpUnavailableMessage}
	}
	node, err := nodebackup.DataNode(d.Write.Context(ctx), workload.ID)
	if err != nil {
		return nodebackup.Result{}, err
	}
	if node == nil {
		return nodebackup.Result{}, &wk.Refusal{Message: nodebackup.NoDatabaseServerMessage}
	}
	if err := nodebackup.EnsureCapabilities(node, nodebackup.DumpCapabilities); err != nil {
		return nodebackup.Result{}, err
	}
	var storageID *int64
	if b.storage.Valid {
		value := b.storage.Int64
		storageID = &value
	}
	storage, err := nodebackup.StorageOf(ctx, d, storageID, workload.TeamID)
	if err != nil {
		return nodebackup.Result{}, err
	}
	container, err := nodebackup.ContainerNameOn(d.Write.Context(ctx), workload, node)
	if err != nil {
		return nodebackup.Result{}, err
	}
	database := phpvalue.OrEmpty(execution.DatabaseName)
	if database == nodebackup.All {
		database = ""
	}
	request := nodebackup.DumpRequest{NodeUUID: node.UUID, DumpID: execution.UUID, ContainerName: container, Engine: engine.Type, Database: database}
	progress := func(size int64) error {
		return updateRow[models.ScheduledDatabaseBackupExecution](ctx, d, execution.ID, apiwrite.M("size", size))
	}
	return nodebackup.RunDump(ctx, d, clusternode.Link(), request, storage, phpvalue.OrEmpty(execution.Filename), deadline, progress)
}

func nodeDatabaseRecovered(ctx context.Context, d *live.Deps, b *databaseSchedule, workload *models.NodeWorkload, team int64) error {
	failing, warned, err := releaseBoth(ctx, d.DB, throttle.Subject{Model: "ScheduledDatabaseBackup", ID: b.id}, databaseBackupFailed, databaseBackupWarning)
	if err != nil || !failing && !warned {
		return err
	}
	link, err := nodeWorkloadLink(ctx, d, workload)
	if err != nil {
		return err
	}
	return notify(ctx, d, &team, "ScheduledJobRecovered", handoff.Args{
		"failureEvent": "backup_failure", "title": "Database backup for " + workload.Name + " works again.", "webhookEvent": "backup_recovered", "url": link,
		"webhookData": map[string]string{"database_name": workload.Name, "database_uuid": workload.UUID, "backup_uuid": b.uuid},
		"resource":    handoff.Model("NodeWorkload", workload.ID),
	})
}

func nodeDatabaseBackupFailed(ctx context.Context, d *live.Deps, b *databaseSchedule, due occurrence, cause error) error {
	message := reason(cause)
	executions, err := models.List[models.ScheduledDatabaseBackupExecution](d.Write.Context(ctx), "id",
		"scheduled_database_backup_id=$1 AND uuid LIKE $2", b.id, executionID(ctx, 16)+"%")
	if err != nil {
		return err
	}
	var unfinished []*models.ScheduledDatabaseBackupExecution
	var names []string
	for _, execution := range executions {
		if execution.Status == "success" || execution.Status == "failed" {
			continue
		}
		unfinished = append(unfinished, execution)
		name := "unknown"
		if execution.DatabaseName != nil && *execution.DatabaseName != "" {
			name = *execution.DatabaseName
		}
		names = append(names, name)
	}
	for _, execution := range unfinished {
		nodebackup.AbandonDatabaseDump(ctx, d, b.id, execution.ID)
	}
	text := nodebackup.Redact(ctx, d, backupstorage.Database, &b.databaseID, b.id,
		fmt.Sprintf("Job permanently failed after %d attempts: %s", live.Attempt(ctx), message))
	for _, execution := range unfinished {
		if err := updateRow[models.ScheduledDatabaseBackupExecution](ctx, d, execution.ID, apiwrite.M(
			"status", "failed", "message", text, "size", int64(0), "filename", nil, "finished_at", phptime.DateTime(d.Now()))); err != nil {
			return err
		}
	}
	for _, execution := range executions {
		if execution.Status == "failed" && phpvalue.OrEmpty(execution.Filename) != "" {
			if err := updateRow[models.ScheduledDatabaseBackupExecution](ctx, d, execution.ID, apiwrite.M("filename", nil)); err != nil {
				return err
			}
		}
	}
	if len(executions) > 0 && len(unfinished) == 0 {
		return nil
	}
	team, err := nodeTeam(ctx, d, b)
	if err != nil {
		return err
	}
	workload, err := models.First[models.NodeWorkload](d.Write.Context(ctx), "", "id=$1", b.databaseID)
	if err != nil || workload == nil {
		log.Printf("backups: backup %s failed and its database is gone", b.uuid)
		return err
	}
	if len(names) == 0 {
		names = []string{"unknown"}
	}
	output := nodebackup.Redact(ctx, d, backupstorage.Database, &workload.ID, b.id, message)
	for _, name := range names {
		notifyNodeDatabase(ctx, d, team, workload, b, name, `Database\BackupFailed`, handoff.Args{"output": output, "database_name": name, "trigger": due.trigger()})
	}
	return nil
}
