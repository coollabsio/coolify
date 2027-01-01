package nodes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/noderestore"
	"app/models"
)

type importDatabaseArgs struct {
	WorkloadID int64              `json:"workloadId"`
	Source     noderestore.Source `json:"source"`
}

type restoreDatabaseArgs struct {
	WorkloadID  int64 `json:"workloadId"`
	ExecutionID int64 `json:"executionId"`
}

func init() {
	importTimeout := time.Duration(noderestore.TimeoutSeconds+120) * time.Second
	live.Register("ImportNodeDatabaseJob", importDatabase, live.Options{
		Tries: 1, Timeout: importTimeout,
		Overlap: &live.Overlap{Key: restoreOverlapKey, Shared: true, ExpireAfter: importTimeout},
		Failed:  importDatabaseFailed,
	})
	live.Register("RestoreNodeDatabaseJob", restoreDatabase, live.Options{
		Tries: 1, Limits: restoreLimits,
		Overlap: &live.Overlap{Key: restoreOverlapKey, Shared: true},
		Failed:  restoreDatabaseFailed,
	})
}

func restoreOverlapKey(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
	var args struct {
		WorkloadID int64 `json:"workloadId"`
	}
	err := json.Unmarshal(raw, &args)
	return noderestore.LockKey(args.WorkloadID), err
}

func restoreTimeoutSeconds(ctx context.Context, d *live.Deps, executionID int64) (int64, error) {
	var timeout int64
	err := d.DB.QueryRowContext(ctx, `SELECT COALESCE(b.timeout,3600) FROM scheduled_database_backup_executions e JOIN scheduled_database_backups b ON b.id=e.scheduled_database_backup_id WHERE e.id=$1`, executionID).Scan(&timeout)
	if errors.Is(err, sql.ErrNoRows) {
		return 3600, nil
	}
	return timeout, err
}

func restoreLimits(ctx context.Context, d *live.Deps, raw json.RawMessage) (time.Duration, time.Duration, error) {
	var args restoreDatabaseArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return 0, 0, err
	}
	seconds, err := restoreTimeoutSeconds(ctx, d, args.ExecutionID)
	if err != nil {
		return 0, 0, err
	}
	total := time.Duration(seconds+120) * time.Second
	return total, total, nil
}

func loadJobWorkload(ctx context.Context, d *live.Deps, id int64) (*models.NodeWorkload, error) {
	var workload *models.NodeWorkload
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		found, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", id)
		workload = found
		return err
	})
	return workload, err
}

func importDatabase(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args importDatabaseArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	workload, err := loadJobWorkload(ctx, d, args.WorkloadID)
	if err != nil || workload == nil {
		return err
	}
	deadline := d.Now().Add(noderestore.TimeoutSeconds * time.Second)
	cache := d.Cache()
	err = noderestore.RunImport(ctx, d.Write, clusternode.Link(), workload, args.Source, deadline)
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		return noderestore.RecordImportFailure(context.WithoutCancel(ctx), cache, workload.ID, err.Error(), d.Now())
	}
	return noderestore.RecordImportSuccess(context.WithoutCancel(ctx), cache, workload.ID, d.Now())
}

func importDatabaseFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	var args importDatabaseArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	workload, err := loadJobWorkload(ctx, d, args.WorkloadID)
	if err != nil || workload == nil {
		return err
	}
	var discardErr error
	if args.Source.Type == "upload" {
		discardErr = noderestore.DiscardUploads(workload, "")
	}
	return errors.Join(discardErr, noderestore.RecordImportFailure(ctx, d.Cache(), workload.ID, workerStopped(cause, "The import worker stopped."), d.Now()))
}

func restoreDatabase(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args restoreDatabaseArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	var workload *models.NodeWorkload
	var execution *models.ScheduledDatabaseBackupExecution
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		if workload, err = models.First[models.NodeWorkload](u.Ctx, "", "id=$1", args.WorkloadID); err != nil || workload == nil {
			return err
		}
		execution, err = models.First[models.ScheduledDatabaseBackupExecution](u.Ctx, "", "id=$1", args.ExecutionID)
		return err
	})
	if err != nil || workload == nil || execution == nil {
		return err
	}
	seconds, err := restoreTimeoutSeconds(ctx, d, args.ExecutionID)
	if err != nil {
		return err
	}
	deadline := d.Now().Add(time.Duration(seconds) * time.Second)
	cache := d.Cache()
	err = noderestore.RunRestore(ctx, d.Write, clusternode.Link(), workload, execution.ID, deadline)
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		return noderestore.RecordRestoreFailure(context.WithoutCancel(ctx), cache, workload.ID, err.Error(), d.Now())
	}
	return noderestore.RecordRestoreSuccess(context.WithoutCancel(ctx), cache, workload.ID, d.Now())
}

func restoreDatabaseFailed(ctx context.Context, d *live.Deps, raw json.RawMessage, cause error) error {
	var args restoreDatabaseArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	workload, err := loadJobWorkload(ctx, d, args.WorkloadID)
	if err != nil || workload == nil {
		return err
	}
	return noderestore.RecordRestoreFailure(ctx, d.Cache(), workload.ID, workerStopped(cause, "The restore worker stopped."), d.Now())
}

func workerStopped(cause error, fallback string) string {
	if cause == nil || errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return fallback
	}
	return cause.Error()
}
