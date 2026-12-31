package backups

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"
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
	"app/models"
)

func nodeVolumeBackup(ctx context.Context, d *live.Deps, b *volumeSchedule, args volumeArguments) error {
	team, err := findTeam(ctx, d.DB, b.team)
	if err != nil {
		return err
	}
	var volume *models.NodeVolume
	var workload *models.NodeWorkload
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		if volume, err = models.First[models.NodeVolume](u.Ctx, "", "id=$1", b.targetID); err != nil || volume == nil {
			return err
		}
		workload, err = nodebackup.VolumeWorkload(u.Ctx, volume)
		return err
	}); err != nil {
		return err
	}
	if volume == nil || workload == nil || team == nil {
		return errors.New("The storage backup volume or team no longer exists.")
	}
	owner := workload.UUID
	if volume.NodeStackID != nil {
		var stackUUID string
		err := d.DB.QueryRowContext(ctx, `SELECT uuid FROM node_stacks WHERE id=$1`, *volume.NodeStackID).Scan(&stackUUID)
		if err == nil && stackUUID != "" {
			owner = stackUUID
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	var storageID any
	if b.storage.Valid {
		storageID = b.storage.Int64
	}
	var execution *models.ScheduledVolumeBackupExecution
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		execution, err = models.Create[models.ScheduledVolumeBackupExecution](u.Ctx, apiwrite.M(
			"scheduled_volume_backup_id", b.id, "s3_storage_id", storageID, "local_storage_deleted", true,
			"filename", nodebackup.VolumeKey(workload.TeamID, owner, volume, d.Now())))
		if err != nil {
			return err
		}
		_, err = models.Create[models.VolumeBackupS3Replica](u.Ctx, apiwrite.M("execution_id", execution.ID, "s3_storage_id", storageID))
		return err
	}); err != nil {
		return err
	}
	if err := event(ctx, d, "BackupCreated", *team); err != nil {
		return err
	}
	deadline := d.Now().Add(time.Duration(max(int64(60), b.timeout-60)) * time.Second)
	archive, runErr := runNodeVolumeBackup(ctx, d, b, workload, volume, execution, deadline)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	finish := func() error {
		return errors.Join(updateRow[models.ScheduledVolumeBackupExecution](ctx, d, execution.ID, apiwrite.M("finished_at", phptime.DateTime(d.Now()))),
			event(ctx, d, "BackupCreated", *team))
	}
	if runErr != nil {
		if _, err := d.DB.ExecContext(ctx, `UPDATE volume_backup_s3_replicas SET s3_uploaded=false, updated_at=$2 WHERE execution_id=$1 AND s3_uploaded IS NULL`, execution.ID, phptime.DateTime(d.Now())); err != nil {
			return err
		}
		if err := backupstorage.Volume.RefreshSummary(ctx, d, execution.ID); err != nil {
			return err
		}
		message := nodebackup.Redact(ctx, d, backupstorage.Volume, nil, b.id, runErr.Error())
		if err := updateRow[models.ScheduledVolumeBackupExecution](ctx, d, execution.ID, apiwrite.M("status", "failed", "message", message)); err != nil {
			return err
		}
		if err := finish(); err != nil {
			return err
		}
		return errors.New(message)
	}
	if _, err := d.DB.ExecContext(ctx, `UPDATE volume_backup_s3_replicas SET s3_uploaded=true, updated_at=$2 WHERE execution_id=$1`, execution.ID, phptime.DateTime(d.Now())); err != nil {
		return err
	}
	if err := backupstorage.Volume.RefreshSummary(ctx, d, execution.ID); err != nil {
		return err
	}
	if err := updateRow[models.ScheduledVolumeBackupExecution](ctx, d, execution.ID, apiwrite.M(
		"status", "success", "size", archive.Size, "sha256", archive.SHA256)); err != nil {
		return err
	}
	if err := b.removeOld(ctx, nil); err != nil {
		log.Printf("backups: the retention cleanup of volume backup %s failed", b.uuid)
	}
	if args.UUID != nil {
		if err := (schedule.Deliveries{Deps: d}).Complete(ctx, *args.UUID, live.ID(ctx)); err != nil {
			return err
		}
	}
	if err := finish(); err != nil {
		return err
	}
	if err := notify(ctx, d, team, `VolumeBackup\BackupSuccess`, handoff.Args{"backup": handoff.Model("ScheduledVolumeBackup", b.id), "warning": nil, "uploadFailed": false}); err != nil {
		return err
	}
	return nodeVolumeRecovered(ctx, d, b, workload, volume, *team)
}

func runNodeVolumeBackup(ctx context.Context, d *live.Deps, b *volumeSchedule, workload *models.NodeWorkload, volume *models.NodeVolume, execution *models.ScheduledVolumeBackupExecution, deadline time.Time) (nodebackup.Result, error) {
	var node *models.Node
	if volume.NodeID != nil {
		var err error
		node, err = models.First[models.Node](d.Write.Context(ctx), "", "id=$1", *volume.NodeID)
		if err != nil {
			return nodebackup.Result{}, err
		}
	}
	if workload == nil || node == nil {
		return nodebackup.Result{}, errors.New(nodebackup.NoVolumeDataMessage)
	}
	if moving, err := nodebackup.HasActiveMove(d.Write.Context(ctx), volume); err != nil {
		return nodebackup.Result{}, err
	} else if moving {
		return nodebackup.Result{}, errors.New(nodebackup.MovingMessage)
	}
	if err := nodebackup.EnsureCapabilities(node, nodebackup.VolumeCapabilities); err != nil {
		return nodebackup.Result{}, err
	}
	if b.stopsContainers && volume.NodeStackID != nil {
		return nodebackup.Result{}, errors.New(nodebackup.SharedStopMessage)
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
	var stopContainer string
	var stopTimeout uint32
	if b.stopsContainers {
		container, err := nodebackup.ContainerNameOn(d.Write.Context(ctx), workload, node)
		if err != nil {
			return nodebackup.Result{}, err
		}
		stopContainer, stopTimeout = container, 120
	}
	request := nodebackup.VolumeBackupRequest{NodeUUID: node.UUID, BackupID: execution.UUID, VolumeName: nodebackup.PodmanName(volume),
		StopContainer: stopContainer, StopTimeoutSeconds: stopTimeout}
	progress := func(size int64) error {
		return updateRow[models.ScheduledVolumeBackupExecution](ctx, d, execution.ID, apiwrite.M("size", size))
	}
	return nodebackup.RunVolumeBackup(ctx, d, clusternode.Link(), request, storage, phpvalue.OrEmpty(execution.Filename), deadline, progress)
}

func nodeVolumeRecovered(ctx context.Context, d *live.Deps, b *volumeSchedule, workload *models.NodeWorkload, volume *models.NodeVolume, team int64) error {
	failing, warned, err := releaseBoth(ctx, d.DB, throttle.Subject{Model: "ScheduledVolumeBackup", ID: b.id}, volumeBackupFailed, volumeBackupSuccess)
	if err != nil || !failing && !warned {
		return err
	}
	link, err := nodeVolumeLink(ctx, d, workload)
	if err != nil {
		return err
	}
	return notify(ctx, d, &team, "ScheduledJobRecovered", handoff.Args{
		"failureEvent": "backup_failure", "title": "Storage backup of Volume " + volume.Name + " works again.", "webhookEvent": "volume_backup_recovered", "url": link,
		"webhookData": map[string]string{"backup_uuid": b.uuid}, "resource": handoff.Model("NodeWorkload", workload.ID),
	})
}

func nodeVolumeBackupFailed(ctx context.Context, d *live.Deps, b *volumeSchedule, cause error) error {
	message := reason(cause)
	if strings.TrimSpace(message) == "" {
		message = "Volume backup timed out or was terminated."
	}
	running, err := models.List[models.ScheduledVolumeBackupExecution](d.Write.Context(ctx), "id DESC", "scheduled_volume_backup_id=$1 AND status='running'", b.id)
	if err != nil {
		return err
	}
	if len(running) > 0 {
		nodebackup.AbandonVolumeBackup(ctx, d, b.id, running[0].ID)
		text := nodebackup.Redact(ctx, d, backupstorage.Volume, nil, b.id, message)
		if err := updateRow[models.ScheduledVolumeBackupExecution](ctx, d, running[0].ID, apiwrite.M("status", "failed", "message", text, "finished_at", phptime.DateTime(d.Now()))); err != nil {
			return err
		}
	}
	team, err := findTeam(ctx, d.DB, b.team)
	if err != nil {
		return err
	}
	output := nodebackup.Redact(ctx, d, backupstorage.Volume, nil, b.id, message)
	return notify(ctx, d, team, `VolumeBackup\BackupFailed`, handoff.Args{"backup": handoff.Model("ScheduledVolumeBackup", b.id), "output": output})
}
