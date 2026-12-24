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
	"app/internal/remote"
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
			return volumeLockKey(apiwrite.Int(e.Raw("scheduled_volume_backup_id"))), nil
		}},
	})
}

func recoveryArgs(raw json.RawMessage) (int64, error) {
	var args struct{ Execution handoff.ModelRef }
	err := json.Unmarshal(raw, &args)
	return args.Execution.ID, err
}

func recoveryExecution(ctx context.Context, d *live.Deps, raw json.RawMessage) (*apiwrite.Record, error) {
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
func volumeExecution(ctx context.Context, d *live.Deps, id int64) (e *apiwrite.Record, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		e, err = u.Load(backupstorage.Volume.Execution, "id = $1", id)
		return err
	})
	return e, err
}

func is(e *apiwrite.Record, column string) bool { return apiwrite.Bool(e.Raw(column)) }

// volumeRecovery is recoverWithBounds(). An unreachable server waits until it works again, and every other failure needs a user.
func volumeRecovery(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	e, err := recoveryExecution(ctx, d, raw)
	if err != nil {
		return err
	}
	if !is(e, "stop_recovery_pending") && !is(e, "s3_cleanup_pending") || is(e, "recovery_needs_attention") {
		return nil
	}
	var needsPHP bool
	if err := d.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM volume_backup_s3_replicas r JOIN s3_storages t ON t.id = r.s3_storage_id
		WHERE r.execution_id = $1 AND t.type <> 's3' AND NOT r.s3_storage_deleted AND r.s3_uploaded IS NOT TRUE)`, e.ID()).Scan(&needsPHP); err != nil {
		return err
	}
	if needsPHP && is(e, "s3_cleanup_pending") {
		return live.ErrRunInPHP
	}
	failure := recoverVolumeBackup(ctx, d, e.ID())
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if failure == nil {
		return updateRow(ctx, d, backupstorage.Volume.Execution, e.ID(), apiwrite.M("recovery_last_attempt_at", nil, "recovery_error", nil, "recovery_needs_attention", false))
	}
	attention := failure.category != "server_unreachable"
	entered := false
	var schedule any
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		current, err := u.Load(backupstorage.Volume.Execution, "id = $1", e.ID())
		if err != nil || current == nil {
			return err
		}
		schedule, entered = current.Raw("scheduled_volume_backup_id"), attention && !is(current, "recovery_needs_attention")
		return errors.Join(current.Fill(apiwrite.M("recovery_last_attempt_at", stamp(d.Now()), "recovery_error", failure.category, "recovery_needs_attention", attention)), u.Save(current))
	}); err != nil {
		return err
	}
	log.Printf("backups: the recovery of volume backup execution %d failed: %s", e.ID(), failure.category)
	if !entered {
		return nil
	}
	b, err := loadVolumeSchedule(ctx, d, apiwrite.Int(schedule))
	if err != nil {
		return err
	}
	team, err := findTeam(ctx, d.DB, b.team)
	if err != nil {
		return err
	}
	if err := notify(ctx, d, team, `VolumeBackup\RecoveryFailed`, handoff.Args{"execution": handoff.Model("ScheduledVolumeBackupExecution", e.ID())}); err != nil {
		log.Printf("backups: cannot send the recovery failure of execution %d", e.ID())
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
	if is(e, "stop_recovery_pending") {
		if err := recoverContainers(ctx, d, e); err != nil {
			failure = &recoveryFailure{containerFailure(err), err}
		}
	}
	if is(e, "s3_cleanup_pending") && ctx.Err() == nil {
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
func skipRecovery(ctx context.Context, d *live.Deps, e *apiwrite.Record, values *apiwrite.Map, reason string) error {
	log.Printf("backups: execution %d: %s", e.ID(), reason)
	values.Set("message", trim(e.Text("message")+" "+reason))
	return updateRow(ctx, d, backupstorage.Volume.Execution, e.ID(), values)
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

func recoverContainers(ctx context.Context, d *live.Deps, e *apiwrite.Record) error {
	b, err := loadVolumeSchedule(ctx, d, apiwrite.Int(e.Raw("scheduled_volume_backup_id")))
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
	state := remote.Quote(stateFile(e.UUID()))
	remaining := remote.Quote(stateFile(e.UUID()) + ".remaining")
	out, err := run("cat " + state + " 2>/dev/null || true")
	if err != nil {
		return err
	}
	if err := updateRow(ctx, d, backupstorage.Volume.Execution, e.ID(), apiwrite.M("stop_container_ids", containerIDs(out.Text))); err != nil {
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
	return updateRow(ctx, d, backupstorage.Volume.Execution, e.ID(), apiwrite.M("stop_container_ids", nil, "stop_recovery_pending", false))
}

// cleanUpUpload is cleanupS3Upload(): it removes the object from each storage whose upload did not finish.
func cleanUpUpload(ctx context.Context, d *live.Deps, id int64) error {
	e, err := volumeExecution(ctx, d, id)
	if err != nil || e == nil {
		return err
	}
	var copies []*apiwrite.Record
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		copies, err = u.List(backupstorage.Volume.Replica, "id", "execution_id = $1 AND NOT s3_storage_deleted AND s3_uploaded IS NOT TRUE", id)
		return err
	}); err != nil {
		return err
	}
	filename := e.Text("filename")
	if len(copies) == 0 || strings.TrimSpace(filename) == "" {
		return skipRecovery(ctx, d, e, apiwrite.M("s3_cleanup_pending", false), "S3 upload cleanup was skipped because the S3 storage or backup filename no longer exists.")
	}
	var failure error
	for _, c := range copies {
		err := func() error {
			storage, err := backupstorage.Load(ctx, d, "id", "id = $1", c.Raw("s3_storage_id"))
			if err != nil {
				return err
			}
			if len(storage) > 0 {
				if err := deleteObjects(ctx, d, storage[0].ID, []string{filename}); err != nil {
					return err
				}
			}
			return updateRow(ctx, d, backupstorage.Volume.Replica, c.ID(), apiwrite.M("s3_storage_deleted", true))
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
	return updateRow(ctx, d, backupstorage.Volume.Execution, id, apiwrite.M("s3_cleanup_pending", false))
}
