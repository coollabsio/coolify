package backups

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/compose/php"
	"app/internal/dockerconf"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/nodebackup"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/schedule"
	"app/internal/throttle"
	"app/models"
)

const (
	volumeBackupFailed  = `App\Notifications\VolumeBackup\BackupFailed`
	volumeBackupSuccess = `App\Notifications\VolumeBackup\BackupSuccess` // A backup with a warning.
)

func init() {
	live.Register("VolumeBackupJob", volumeBackup, live.Options{
		Tries: 1, MaxExceptions: 1,
		Overlap: &live.Overlap{Shared: true, Dropped: dropOccurrence, Key: func(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
			args, err := volumeArgs(raw)
			return volumeLockKey(args.Backup.ID), err
		}},
		Limits: func(ctx context.Context, d *live.Deps, raw json.RawMessage) (time.Duration, time.Duration, error) {
			args, err := volumeArgs(raw)
			if err != nil {
				return 0, 0, err
			}
			b, err := loadVolumeSchedule(ctx, d, args.Backup.ID)
			if err != nil {
				return 0, 0, err
			}
			return seconds(b.timeout), seconds(b.timeout) + time.Minute, nil
		},
		Failed: volumeBackupJobFailed,
	})
}

func volumeLockKey(schedule int64) string { return "volume-backup-" + itoa(schedule) }

// server is ScheduledVolumeBackup::server(), or nil when a parent of the storage is gone.
func (b *volumeSchedule) server(ctx context.Context) (*remote.Server, error) {
	id, err := volumeServer(ctx, b.DB, b.targetClass, b.targetID)
	if err != nil || id == nil {
		return nil, err
	}
	return loadServer(ctx, b.DB, *id)
}

type volumeRun struct {
	*volumeSchedule
	target *volumeTarget
	server *remote.Server
	image  string
	team   int64

	execution    int64
	uuid         string // Of the execution.
	location     string // The archive.
	storages     []*backupstorage.Storage
	stream       *backupstorage.Transfer // Set when the archive goes to a storage without a local file.
	warning      string
	uploadFailed bool
}

func volumeBackup(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	args, err := volumeArgs(raw)
	if err != nil {
		return err
	}
	b, err := loadVolumeSchedule(ctx, d, args.Backup.ID)
	if err != nil {
		return err
	}
	deliveries := schedule.Deliveries{Deps: d}
	if args.UUID != nil && !b.enabled {
		return deliveries.Skip(ctx, *args.UUID)
	}
	if args.UUID != nil {
		if claimed, err := deliveries.Claim(ctx, *args.UUID, live.ID(ctx)); err != nil || !claimed {
			return err
		}
	}
	if b.targetClass == nodebackup.NodeVolumeClass() {
		return nodeVolumeBackup(ctx, d, b, args)
	}
	r := &volumeRun{volumeSchedule: b}
	if err := r.start(ctx, args.ExecutionUUID); err != nil {
		return err
	}
	err = r.archive(ctx)
	if ctx.Err() != nil {
		return ctx.Err() // The failed hook recovers the containers and removes the archive.
	}
	if err != nil {
		err = r.fail(ctx, err)
	} else if args.UUID != nil {
		if err := deliveries.Complete(ctx, *args.UUID, live.ID(ctx)); err != nil {
			return err
		}
	}
	if updateErr := errors.Join(r.update(ctx, apiwrite.M("finished_at", phptime.DateTime(d.Now()))), event(ctx, d, "BackupCreated", r.team)); updateErr != nil {
		return updateErr
	}
	if err != nil {
		return err
	}
	var warning any
	if r.warning != "" {
		warning = r.warning
	}
	if err := notify(ctx, d, &r.team, `VolumeBackup\BackupSuccess`, handoff.Args{"backup": handoff.Model("ScheduledVolumeBackup", b.id), "warning": warning, "uploadFailed": r.uploadFailed}); err != nil {
		return err
	}
	if r.warning == "" {
		return r.recovered(ctx)
	}
	return nil
}

func (r *volumeRun) update(ctx context.Context, values *apiwrite.Map) error {
	return updateRow[models.ScheduledVolumeBackupExecution](ctx, r.Deps, r.execution, values)
}

func (r *volumeRun) run(ctx context.Context, commands ...string) (remote.Output, error) {
	return r.Remote.Run(ctx, r.server, commands, remote.Opts{Timeout: seconds(r.timeout), DisableMultiplexing: true})
}

// start creates the execution with one copy for each storage.
func (r *volumeRun) start(ctx context.Context, uuid *string) error {
	team, err := findTeam(ctx, r.DB, r.volumeSchedule.team)
	if err != nil {
		return err
	}
	if r.server, err = r.volumeSchedule.server(ctx); err != nil {
		return err
	}
	if r.target, err = r.volumeSchedule.target(ctx); err != nil {
		return err
	}
	if team == nil || r.server == nil || r.target == nil {
		return errors.New("The storage backup resource, team, or server no longer exists.")
	}
	r.team = *team
	var primary any
	if r.saveS3 {
		if r.storages, err = backupstorage.Volume.Selected(ctx, r.Deps, r.id); err != nil {
			return err
		}
		if len(r.storages) > 0 {
			primary = r.storages[0].ID
		}
	}
	if uuid != nil {
		r.uuid = *uuid
	}
	if r.uuid == "" {
		if r.uuid, err = apiwrite.NewPublicID(); err != nil {
			return err
		}
	}
	name, err := teamName(ctx, r.Deps, r.team)
	if err != nil {
		return err
	}
	r.location = fmt.Sprintf("%s/volumes/%s-%d/%s/%s-%d.tar.gz", backupstorage.Root, php.Slug(name), r.team, r.target.UUID(), r.target.label(), r.Now().Unix())
	if err := r.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		e, err := models.Create[models.ScheduledVolumeBackupExecution](u.Ctx, apiwrite.M("uuid", r.uuid, "scheduled_volume_backup_id", r.id, "s3_storage_id", primary, "filename", r.location))
		if err != nil {
			return err
		}
		r.execution = e.ID
		for _, storage := range r.storages {
			if _, err := models.Create[models.VolumeBackupS3Replica](u.Ctx, apiwrite.M("execution_id", r.execution, "s3_storage_id", storage.ID)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return event(ctx, r.Deps, "BackupCreated", r.team)
}

// archive writes the backup and ends the execution with success.
func (r *volumeRun) archive(ctx context.Context) error {
	// A stream has one S3 destination, and curl needs the size of the file before it starts.
	streams := r.disableLocal && len(r.storages) == 1 && r.storages[0].IsS3() && !r.storages[0].UsesCurl()
	if streams {
		r.stream = &backupstorage.Transfer{Deps: r.Deps, Storage: r.storages[0], Server: r.server, Container: "volume-backup-" + r.uuid}
	}
	source, err := r.target.source(ctx, r.Deps, r.server)
	if err != nil {
		return err
	}
	if r.image, err = dockerconf.HelperImage(ctx, r.DB, r.Instance.Root); err != nil {
		return err
	}
	compressor, err := compressorOf(ctx, r.Deps, r.server.ID)
	if err != nil {
		return err
	}
	// GNU tar exits with 1 when a file changes while it reads it. The archive is still valid.
	script := "compressor=$(" + compressor + `); { tar -I "$compressor" -cf - -C /volume . || { status=$?; [ $status -eq 1 ] || exit $status; }; }`
	var command string
	if streams {
		if err := r.update(ctx, apiwrite.M("local_storage_deleted", true)); err != nil {
			return err
		}
		r.stream.Image = r.image
		if err := r.storages[0].Test(ctx, r.Deps); err != nil {
			return err
		}
		if err := r.stream.PinAddress(ctx); err != nil {
			return err
		}
		command = r.stream.StreamCommand(script, r.location)
		if err := r.update(ctx, apiwrite.M("s3_cleanup_pending", true)); err != nil {
			return err
		}
	} else {
		command = "docker run --rm --name " + remote.Quote("volume-backup-"+r.uuid) + " -v " + remote.Quote(source+":/volume:ro") + " " + remote.Quote(r.image) + " sh -c " + remote.Quote(script) + " > " + remote.Quote(r.location)
	}
	if r.stopsContainers {
		containers, err := r.containersOf(ctx, source)
		if err != nil {
			return err
		}
		if len(containers) > 0 {
			if err := r.update(ctx, apiwrite.M("stop_recovery_pending", true)); err != nil {
				return err
			}
			command = whileStopped(command, containers, stateFile(r.uuid))
		}
	}
	verify := "test -d " + remote.Quote(source)
	if r.target.isDockerVolume() {
		verify = "docker volume inspect " + remote.Quote(source) + " >/dev/null"
	}
	size, err := r.write(ctx, verify, source, command)
	if err != nil {
		return err
	}
	if err := r.update(ctx, apiwrite.M("stop_container_ids", nil, "stop_recovery_pending", false)); err != nil {
		return err
	}
	if !streams {
		out, err := r.Remote.Run(ctx, r.server, []string{"du -b " + remote.Quote(r.location) + " | cut -f1"}, remote.Opts{DisableMultiplexing: true})
		if err != nil {
			return err
		}
		size = phpInt(out.Text)
	}
	if size <= 0 {
		return errors.New("The storage backup archive is empty or was not created.")
	}
	return r.finish(ctx, size)
}

// write creates the archive. It returns the size of a streamed one.
func (r *volumeRun) write(ctx context.Context, verify, source, command string) (int64, error) {
	if r.stream == nil {
		_, err := r.run(ctx, append(append([]string{verify}, backupstorage.DirectoryCommands(r.server, path.Dir(r.location))...), command)...)
		return 0, err
	}
	helper := remote.Quote(r.stream.Container)
	defer r.removeHelper(ctx, "docker rm -f "+helper+" >/dev/null 2>&1 || true")
	if _, err := r.run(ctx, verify, "docker rm -f "+helper+" >/dev/null 2>&1 || true",
		"docker run -d --rm --name "+helper+" "+r.stream.Storage.EnvOptions()+" -v "+remote.Quote(source+":/volume:ro")+" "+remote.Quote(r.image)+" >/dev/null"); err != nil {
		return 0, err
	}
	if err := r.stream.SetAlias(ctx); err != nil {
		return 0, err
	}
	out, err := r.run(ctx, verify, command)
	if err != nil {
		if size := r.stream.StreamedSize(ctx, err, r.location); size > 0 && ctx.Err() == nil {
			return size, nil
		}
		return 0, err
	}
	lines := strings.Split(phpvalue.Trim(out.Text), "\n")
	return phpInt(lines[len(lines)-1]), nil
}

// removeHelper also removes the helper container after the timeout of the job, so that it does not go on.
func (r *volumeRun) removeHelper(ctx context.Context, command string) {
	options := remote.Opts{IgnoreErrors: true, DisableMultiplexing: true}
	if ctx.Err() != nil {
		ctx, options.Timeout = context.WithoutCancel(ctx), cleanupTimeout
	}
	r.Remote.Run(ctx, r.server, []string{command}, options)
}

// containersOf lists the running containers that mount the source. A container can end during the command, but an
// existing one that Docker cannot inspect is an error.
func (r *volumeRun) containersOf(ctx context.Context, source string) ([]string, error) {
	out, err := r.Remote.Run(ctx, r.server, []string{`containers=$(docker ps -q) || exit 1; for container in $containers; do mounts=$(docker inspect --format '{{if not .State.Paused}}{{range .Mounts}}{{println .Source}}{{println .Name}}{{end}}{{end}}' "$container" 2>/dev/null) || ` +
		`{ remaining=$(docker ps -aq --filter "id=$container") || exit 1; [ -z "$remaining" ] && continue; docker inspect "$container" >/dev/null; exit 1; }; if printf '%s\n' "$mounts" | grep -Fqx -- ` +
		remote.Quote(source) + `; then echo "$container"; fi; done`}, remote.Opts{DisableMultiplexing: true})
	return containerIDs(out.Text), err
}

// whileStopped stops the containers during a command and always starts them again. The state file has the containers
// that still have to start, for the recovery job.
func whileStopped(command string, containers []string, state string) string {
	return "sh -c " + remote.Quote("set -eu\n"+
		"state_file="+remote.Quote(state)+"\n"+
		": > \"$state_file\"\n"+
		"cleanup() { status=$?; trap - EXIT HUP INT TERM; while IFS= read -r container; do docker start \"$container\" >/dev/null || status=1; done < \"$state_file\"; [ $status -eq 0 ] && rm -f \"$state_file\"; exit $status; }\n"+
		"trap cleanup EXIT\n"+
		"trap 'exit 129' HUP\n"+
		"trap 'exit 130' INT\n"+
		"trap 'exit 143' TERM\n"+
		"for container in "+strings.Join(containers, " ")+"; do echo \"$container\" >> \"$state_file\"; docker stop \"$container\" >/dev/null; done\n"+
		command)
}

// finish uploads the archive and ends the execution. A failed upload keeps the local archive and is only a warning.
func (r *volumeRun) finish(ctx context.Context, size int64) error {
	cleanup, localDeleted := false, r.stream != nil
	switch {
	case r.stream != nil:
		if _, err := r.DB.ExecContext(ctx, `UPDATE volume_backup_s3_replicas SET s3_uploaded = true, updated_at = $2 WHERE execution_id = $1`, r.execution, phptime.DateTime(r.Now())); err != nil {
			return err
		}
		if err := backupstorage.Volume.RefreshSummary(ctx, r.Deps, r.execution); err != nil {
			return err
		}
	case r.saveS3 && len(r.storages) == 0:
		r.uploadFailed = true
		r.warning = "Storage upload failed: The selected backup storage no longer exists."
		if err := r.update(ctx, apiwrite.M("s3_uploaded", false)); err != nil {
			return err
		}
	case r.saveS3:
		if err := r.update(ctx, apiwrite.M("s3_cleanup_pending", true)); err != nil {
			return err
		}
		failures, err := r.upload(ctx, size)
		if err != nil {
			return err
		}
		if len(failures) > 0 {
			r.uploadFailed = true
			r.warning = "Storage upload failed: " + strings.Join(failures, " ")
			if err := cleanUpUpload(ctx, r.Deps, r.execution); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				cleanup = true
				if err := r.dispatchRecovery(ctx, r.execution); err != nil {
					return err
				}
				r.warning += " Partial storage upload cleanup failed: " + err.Error()
			}
		} else if r.disableLocal {
			if err := backupstorage.DeleteLocal(ctx, r.Deps, r.server, true, r.location); err != nil {
				r.warning = "Storage upload succeeded, but the local archive could not be deleted: " + err.Error()
			} else {
				localDeleted = true
			}
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var message any
	if r.warning != "" {
		r.warning = r.redact(ctx, r.warning)
		message = r.warning
	}
	if err := r.update(ctx, apiwrite.M("status", "success", "message", message, "size", size, "filename", r.location, "s3_cleanup_pending", cleanup, "local_storage_deleted", localDeleted)); err != nil {
		return err
	}
	if err := r.removeOld(ctx, r.server); err != nil {
		log.Printf("backups: the retention cleanup of volume backup %s failed", r.volumeSchedule.uuid)
	}
	return ctx.Err()
}

func (b *volumeSchedule) dispatchRecovery(ctx context.Context, execution int64) error {
	return b.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\VolumeBackupRecoveryJob`, Args: handoff.Args{"execution": handoff.Model("ScheduledVolumeBackupExecution", execution)}})
}

// upload is uploadToDestinations(). It returns one message for each storage that failed.
func (r *volumeRun) upload(ctx context.Context, size int64) ([]string, error) {
	copies, err := models.List[models.VolumeBackupS3Replica](r.Write.Context(ctx), "id", "execution_id = $1", r.execution)
	if err != nil {
		return nil, err
	}
	var failures []string
	for _, c := range copies {
		name := "Deleted storage"
		err := func() error {
			list, err := backupstorage.Load(ctx, r.Deps, "id", "id = $1", c.S3StorageID)
			if err != nil {
				return err
			}
			if len(list) == 0 {
				return errors.New("The selected backup storage no longer exists.")
			}
			name = list[0].Name
			return r.uploadTo(ctx, list[0], size)
		}()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var message any
		if err != nil {
			text := r.redact(ctx, err.Error())
			message = text
			failures = append(failures, name+": "+text)
		}
		if err := updateRow[models.VolumeBackupS3Replica](ctx, r.Deps, c.ID, apiwrite.M("s3_uploaded", err == nil, "message", message)); err != nil {
			return nil, err
		}
	}
	return failures, backupstorage.Volume.RefreshSummary(ctx, r.Deps, r.execution)
}

func (r *volumeRun) uploadTo(ctx context.Context, storage *backupstorage.Storage, size int64) error {
	if err := storage.Test(ctx, r.Deps); err != nil {
		return err
	}
	name := "volume-upload-" + r.uuid
	helper := remote.Quote(name)
	if !storage.IsS3() {
		rclone := backupstorage.Rclone{Transfer: &backupstorage.Transfer{Deps: r.Deps, Storage: storage, Server: r.server, Container: name}}
		defer r.removeHelper(ctx, rclone.RemoveCommand())
		if err := rclone.Start(ctx, [][2]string{{r.location, r.location}}, seconds(r.timeout)); err != nil {
			return err
		}
		return rclone.Upload(ctx, r.location, seconds(r.timeout))
	}
	defer r.removeHelper(ctx, "docker rm -f "+helper)
	if _, err := r.run(ctx, "docker rm -f "+helper+" >/dev/null 2>&1 || true",
		"docker run -d --name "+helper+" --rm "+storage.EnvOptions()+" "+backupstorage.FileMount(r.location, r.location)+" "+remote.Quote(r.image)); err != nil {
		return err
	}
	transfer := &backupstorage.Transfer{Deps: r.Deps, Storage: storage, Server: r.server, Container: name, Image: r.image}
	return transfer.UploadFile(ctx, r.location, size, helper, func() (time.Duration, error) { return seconds(r.timeout), nil })
}

// recoverIncomplete is recoverIncompleteBackup(). It returns the text for the message of the execution.
func (b *volumeSchedule) recoverIncomplete(ctx context.Context, execution int64) (string, error) {
	failure := recoverVolumeBackup(ctx, b.Deps, execution)
	if failure == nil {
		return "", nil
	}
	return " Container recovery failed: " + failure.Error(), b.dispatchRecovery(ctx, execution)
}

// fail starts the containers again, removes the archive and ends the execution. It returns the error of the job.
func (r *volumeRun) fail(ctx context.Context, cause error) error {
	recoveryError, err := r.recoverIncomplete(ctx, r.execution)
	if err != nil {
		return err
	}
	deleted := r.stream != nil
	message := cause.Error()
	if deleted {
		message = "S3-only streaming backup failed: " + message + ". The S3 destination may not support streaming uploads. Enable local backups to use the local archive upload method."
	} else if err := backupstorage.DeleteLocal(ctx, r.Deps, r.server, true, r.location); err != nil {
		recoveryError += " Archive cleanup failed: " + err.Error()
	} else {
		deleted = true
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if _, err := r.DB.ExecContext(ctx, `UPDATE volume_backup_s3_replicas SET s3_uploaded = false, updated_at = $2 WHERE execution_id = $1 AND s3_uploaded IS NULL`, r.execution, phptime.DateTime(r.Now())); err != nil {
		return err
	}
	if err := backupstorage.Volume.RefreshSummary(ctx, r.Deps, r.execution); err != nil {
		return err
	}
	e, err := volumeExecution(ctx, r.Deps, r.execution)
	if err != nil {
		return err
	}
	var filename any
	if e != nil && e.S3CleanupPending || !deleted {
		filename = r.location // The recovery needs the name.
	}
	if err := r.update(ctx, apiwrite.M("status", "failed", "message", r.redact(ctx, message+recoveryError), "filename", filename, "local_storage_deleted", deleted)); err != nil {
		return err
	}
	return errors.New(r.redact(ctx, message))
}

// recovered tells the team once that a backup that failed before works again.
func (r *volumeRun) recovered(ctx context.Context) error {
	failing, warned, err := releaseBoth(ctx, r.DB, throttle.Subject{Model: "ScheduledVolumeBackup", ID: r.id}, volumeBackupFailed, volumeBackupSuccess)
	if err != nil || !failing && !warned {
		return err
	}
	link, err := r.target.link(ctx, r.Deps)
	if err != nil {
		return err
	}
	return notify(ctx, r.Deps, &r.team, "ScheduledJobRecovered", handoff.Args{
		"failureEvent": "backup_failure", "title": "Storage backup of " + r.target.kind() + " " + r.target.name() + " works again.", "webhookEvent": "volume_backup_recovered", "url": link,
		"webhookData": map[string]string{"backup_uuid": r.volumeSchedule.uuid}, "resource": handoff.Model(r.target.model, r.target.resourceID),
	})
}

// volumeBackupJobFailed is failed(). After a timeout it recovers the newest execution that is still running.
func volumeBackupJobFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	args, err := volumeArgs(raw)
	if err != nil {
		return err
	}
	if args.UUID != nil {
		if err := (schedule.Deliveries{Deps: d}).Fail(ctx, *args.UUID, live.ID(ctx)); err != nil {
			return err
		}
	}
	b, err := loadVolumeSchedule(ctx, d, args.Backup.ID)
	if errors.Is(err, live.ErrMissingModel) {
		return nil
	}
	if err != nil || movedToOtherNode(ctx, d, "volume_backup", b.id) {
		return err
	}
	if b.targetClass == nodebackup.NodeVolumeClass() {
		return nodeVolumeBackupFailed(ctx, d, b, cause)
	}
	message := reason(cause)
	running, err := models.List[models.ScheduledVolumeBackupExecution](d.Write.Context(ctx), "created_at DESC, id DESC", "scheduled_volume_backup_id = $1 AND status = 'running'", b.id)
	if err != nil {
		return err
	}
	if len(running) > 0 {
		if err := b.endRunning(ctx, running[0], message); err != nil {
			return err
		}
	}
	team, err := findTeam(ctx, d.DB, b.team)
	if err != nil {
		return err
	}
	return notify(ctx, d, team, `VolumeBackup\BackupFailed`, handoff.Args{"backup": handoff.Model("ScheduledVolumeBackup", b.id), "output": b.redact(ctx, message)})
}

func (b *volumeSchedule) endRunning(ctx context.Context, e *models.ScheduledVolumeBackupExecution, message string) error {
	recoveryError, err := b.recoverIncomplete(ctx, e.ID)
	if err != nil {
		return err
	}
	server, err := b.server(ctx)
	if err != nil {
		return err
	}
	filename, deleted := e.Filename, e.LocalStorageDeleted
	if archive := phpvalue.OrEmpty(filename); server != nil && phpvalue.Filled(archive) {
		if err := backupstorage.DeleteLocal(ctx, b.Deps, server, true, archive); err != nil {
			recoveryError += " Archive cleanup failed: " + err.Error()
		} else {
			deleted = true
			current, err := volumeExecution(ctx, b.Deps, e.ID)
			if err != nil {
				return err
			}
			if current != nil && !current.S3CleanupPending {
				filename = nil
			}
		}
	}
	var kept any
	if filename != nil {
		kept = *filename
	}
	return updateRow[models.ScheduledVolumeBackupExecution](ctx, b.Deps, e.ID, apiwrite.M("status", "failed", "message", b.redact(ctx, message+recoveryError), "finished_at", phptime.DateTime(b.Now()), "filename", kept, "local_storage_deleted", deleted))
}
