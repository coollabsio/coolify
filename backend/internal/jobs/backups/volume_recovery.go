package backups

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/outbound"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

const recoveryLock = 300 * time.Second

func init() {
	live.Register("VolumeBackupRecoveryJob", volumeRecovery, live.Options{
		Tries: 1, Timeout: 120 * time.Second,
		Unique: &live.Unique{For: recoveryLock, ID: func(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
			id, err := recoveryArgs(raw)
			return itoa(id), err
		}},
		// PHP has a second lock for the execution. The lock of its schedule covers it.
		Overlap: &live.Overlap{Shared: true, ExpireAfter: recoveryLock, Key: func(ctx context.Context, d *live.Deps, raw json.RawMessage) (string, error) {
			e, err := recoveryExecution(ctx, d, raw)
			if err != nil {
				return "", err
			}
			return volumeLockKey(e.ScheduledVolumeBackupID), nil
		}},
	})
}

func recoveryArgs(raw json.RawMessage) (int64, error) {
	var args struct{ Execution handoff.ModelRef }
	err := json.Unmarshal(raw, &args)
	return args.Execution.ID, err
}

func recoveryExecution(ctx context.Context, d *live.Deps, raw json.RawMessage) (*models.ScheduledVolumeBackupExecution, error) {
	id, err := recoveryArgs(raw)
	if err != nil {
		return nil, err
	}
	e, err := volumeExecution(ctx, d, id)
	if err == nil && e == nil {
		err = live.ErrMissingModel
	}
	return e, err
}

// volumeExecution returns nil when the execution is gone.
func volumeExecution(ctx context.Context, d *live.Deps, id int64) (*models.ScheduledVolumeBackupExecution, error) {
	return models.Find[models.ScheduledVolumeBackupExecution](d.Write.Context(ctx), id)
}

// volumeRecovery is recoverWithBounds(). An unreachable server waits until it works again, and every other failure needs a user.
func volumeRecovery(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	e, err := recoveryExecution(ctx, d, raw)
	if err != nil {
		return err
	}
	if !e.StopRecoveryPending && !e.S3CleanupPending || e.RecoveryNeedsAttention {
		return nil
	}
	failure := recoverVolumeBackup(ctx, d, e.ID)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if failure == nil {
		return updateRow[models.ScheduledVolumeBackupExecution](ctx, d, e.ID, apiwrite.M("recovery_last_attempt_at", nil, "recovery_error", nil, "recovery_needs_attention", false))
	}
	attention := failure.category != "server_unreachable"
	entered := false
	var schedule int64
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := models.Load[models.ScheduledVolumeBackupExecution](u.Ctx, "id = $1", e.ID)
		if err != nil || current == nil {
			return err
		}
		schedule, entered = current.ScheduledVolumeBackupID, attention && !current.RecoveryNeedsAttention
		return models.Update(u.Ctx, current, apiwrite.M("recovery_last_attempt_at", phptime.DateTime(d.Now()), "recovery_error", failure.category, "recovery_needs_attention", attention))
	}); err != nil {
		return err
	}
	log.Printf("backups: the recovery of volume backup execution %d failed: %s", e.ID, failure.category)
	if !entered {
		return nil
	}
	b, err := loadVolumeSchedule(ctx, d, schedule)
	if err != nil {
		return err
	}
	team, err := findTeam(ctx, d.DB, b.team)
	if err != nil {
		return err
	}
	if err := notify(ctx, d, team, `VolumeBackup\RecoveryFailed`, handoff.Args{"execution": handoff.Model("ScheduledVolumeBackupExecution", e.ID)}); err != nil {
		log.Printf("backups: cannot send the recovery failure of execution %d", e.ID)
	}
	return nil
}

// recoveryFailure is the first failure of a recovery.
type recoveryFailure struct {
	category string
	error
}

// recoverVolumeBackup starts the stopped containers and then removes partial uploads. Each step runs also when the other one fails.
func recoverVolumeBackup(ctx context.Context, d *live.Deps, id int64) *recoveryFailure {
	var failure *recoveryFailure
	e, err := volumeExecution(ctx, d, id)
	if err != nil || e == nil {
		return &recoveryFailure{"unknown", errors.Join(err, live.ErrMissingModel)}
	}
	if e.StopRecoveryPending {
		if err := recoverContainers(ctx, d, e); err != nil {
			failure = &recoveryFailure{containerFailure(err), err}
		}
	}
	if e.S3CleanupPending && ctx.Err() == nil {
		if err := cleanUpUpload(ctx, d, id); err != nil && failure == nil {
			failure = &recoveryFailure{storageFailure(err), err}
		}
	}
	return failure
}

func storageFailure(err error) string {
	if failure, ok := errors.AsType[*outbound.S3Error](err); ok {
		switch failure.Code {
		case "InvalidAccessKeyId", "SignatureDoesNotMatch", "AccessDenied":
			return "s3_auth"
		case "NoSuchBucket":
			return "s3_bucket"
		}
	}
	return "unknown"
}

var unreachable = []string{"ssh connection failed", "connection refused", "connection timed out", "operation timed out", "no route to host", "network is unreachable",
	"could not resolve hostname", "permission denied (publickey", "host key verification failed"}

func containerFailure(err error) string {
	message := strings.ToLower(err.Error())
	if backupstorage.Code(err) == 255 || slices.ContainsFunc(unreachable, func(text string) bool { return strings.Contains(message, text) }) {
		return "server_unreachable"
	}
	if _, ok := errors.AsType[*remote.Error](err); ok {
		return "remote_command"
	}
	return "unknown"
}

func stateFile(uuid string) string { return "/tmp/coolify-volume-backup-" + uuid + ".stopped" }

// skipRecovery ends a recovery that can never succeed, because it would block new backups.
func skipRecovery(ctx context.Context, d *live.Deps, e *models.ScheduledVolumeBackupExecution, values *apiwrite.Map, reason string) error {
	log.Printf("backups: execution %d: %s", e.ID, reason)
	values.Set("message", phpvalue.Trim(phpvalue.OrEmpty(e.Message)+" "+reason))
	return updateRow[models.ScheduledVolumeBackupExecution](ctx, d, e.ID, values)
}

var containerID = regexp.MustCompile(`^[a-fA-F0-9]{6,64}$`)

func containerIDs(output string) []string {
	ids := []string{}
	for _, id := range strings.Fields(output) {
		if containerID.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func recoverContainers(ctx context.Context, d *live.Deps, e *models.ScheduledVolumeBackupExecution) error {
	b, err := loadVolumeSchedule(ctx, d, e.ScheduledVolumeBackupID)
	if err != nil && !errors.Is(err, live.ErrMissingModel) {
		return err
	}
	var server *remote.Server
	if b != nil {
		if server, err = b.server(ctx); err != nil {
			return err
		}
	}
	if server == nil {
		return skipRecovery(ctx, d, e, apiwrite.M("stop_container_ids", nil, "stop_recovery_pending", false), "Container recovery was skipped because the server or resource no longer exists.")
	}
	run := func(command string) (remote.Output, error) {
		return d.Remote.Run(ctx, server, []string{command}, remote.Opts{DisableMultiplexing: true})
	}
	state := remote.Quote(stateFile(e.UUID))
	remaining := remote.Quote(stateFile(e.UUID) + ".remaining")
	out, err := run("cat " + state + " 2>/dev/null || true")
	if err != nil {
		return err
	}
	if err := updateRow[models.ScheduledVolumeBackupExecution](ctx, d, e.ID, apiwrite.M("stop_container_ids", containerIDs(out.Text))); err != nil {
		return err
	}
	// A container that is gone, for example after a new deployment, has nothing to start. Other containers stay in the file for the next attempt.
	script := "status=0; : > " + remaining + "; " +
		"if [ -f " + state + " ]; then while IFS= read -r container; do " +
		`[ -z "$container" ] && continue; running=$(docker inspect --format '{{.State.Running}}' "$container" 2>&1) ` +
		`|| { case "$running" in *"o such object"*|*"o such container"*) continue ;; esac; ` +
		`echo "$container" >> ` + remaining + "; status=1; continue; }; " +
		`if [ "$running" != true ] && ! docker start "$container" >/dev/null; then echo "$container" >> ` +
		remaining + "; status=1; fi; done < " + state + "; fi; " +
		"if [ -s " + remaining + " ]; then mv " + remaining + " " + state +
		"; else rm -f " + state + " " + remaining + "; fi; exit $status"
	if _, err := run("sh -c " + remote.Quote(script)); err != nil {
		return err
	}
	return updateRow[models.ScheduledVolumeBackupExecution](ctx, d, e.ID, apiwrite.M("stop_container_ids", nil, "stop_recovery_pending", false))
}

// cleanUpUpload is cleanupS3Upload(): it removes the object from each storage whose upload did not finish.
func cleanUpUpload(ctx context.Context, d *live.Deps, id int64) error {
	e, err := volumeExecution(ctx, d, id)
	if err != nil || e == nil {
		return err
	}
	copies, err := models.List[models.VolumeBackupS3Replica](d.Write.Context(ctx), "id", "execution_id = $1 AND NOT s3_storage_deleted AND s3_uploaded IS NOT TRUE", id)
	if err != nil {
		return err
	}
	filename := phpvalue.OrEmpty(e.Filename)
	if len(copies) == 0 || strings.TrimSpace(filename) == "" {
		return skipRecovery(ctx, d, e, apiwrite.M("s3_cleanup_pending", false), "S3 upload cleanup was skipped because the S3 storage or backup filename no longer exists.")
	}
	var failure error
	for _, c := range copies {
		err := func() error {
			storage, err := backupstorage.Load(ctx, d, "id", "id = $1", c.S3StorageID)
			if err != nil {
				return err
			}
			if len(storage) > 0 {
				if err := deleteObjects(ctx, d, storage[0].ID, []string{filename}); err != nil {
					return err
				}
			}
			return updateRow[models.VolumeBackupS3Replica](ctx, d, c.ID, apiwrite.M("s3_storage_deleted", true))
		}()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if failure == nil {
			failure = err
		}
	}
	if err := backupstorage.Volume.RefreshSummary(ctx, d, id); err != nil {
		return err
	}
	if failure != nil {
		return failure
	}
	return updateRow[models.ScheduledVolumeBackupExecution](ctx, d, id, apiwrite.M("s3_cleanup_pending", false))
}
