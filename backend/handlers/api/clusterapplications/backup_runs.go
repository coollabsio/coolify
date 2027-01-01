package clusterapplications

import (
	"context"
	"errors"
	"net/http"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/nodebackup"
	"app/internal/noderestore"
	"app/models"
)

var errNoRun = apiwrite.FailMessage(404, "Backup execution not found.")

// databaseRun is the run of the path, in its schedule and its database.
func databaseRun(c *apiwrite.Call, level string) (*models.NodeWorkload, *models.ScheduledDatabaseBackup, *models.ScheduledDatabaseBackupExecution, error) {
	found, err := find(c, level)
	if err != nil {
		return nil, nil, nil, err
	}
	backup, err := findDatabaseBackup(c, found)
	if err != nil {
		return nil, nil, nil, err
	}
	run, err := models.First[models.ScheduledDatabaseBackupExecution](c.Ctx, "", "uuid=$1 AND scheduled_database_backup_id=$2", c.Param("execution_uuid"), backup.ID)
	if err == nil && run == nil {
		err = errNoRun
	}
	return found, backup, run, err
}

// DeleteDatabaseBackupRun is DELETE /cluster-databases/{uuid}/backups/{backup_uuid}/executions/{execution_uuid}.
func DeleteDatabaseBackupRun(c *apiwrite.Call) (*apiwrite.Response, error) {
	_, _, run, err := databaseRun(c, clusternode.Delete)
	if err != nil {
		return nil, err
	}
	return deleteRun(c, func(ctx context.Context, d *live.Deps, s3 bool) error {
		return nodebackup.DeleteDatabaseRun(ctx, d, run, s3)
	})
}

// DeleteVolumeBackupRun is DELETE …/{uuid}/volume-backups/{backup_uuid}/executions/{execution_uuid}.
func DeleteVolumeBackupRun(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Delete)
	if err != nil {
		return nil, err
	}
	backup, err := findVolumeBackup(c, found)
	if err != nil {
		return nil, err
	}
	run, err := models.First[models.ScheduledVolumeBackupExecution](c.Ctx, "", "uuid=$1 AND scheduled_volume_backup_id=$2", c.Param("execution_uuid"), backup.ID)
	if err != nil {
		return nil, err
	}
	if run == nil {
		return nil, errNoRun
	}
	return deleteRun(c, func(ctx context.Context, d *live.Deps, s3 bool) error {
		return nodebackup.DeleteVolumeRun(ctx, d, run, s3)
	})
}

func deleteRun(c *apiwrite.Call, remove func(context.Context, *live.Deps, bool) error) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	d := live.ForCall(c)
	c.SlowReply(10 * time.Minute)
	if err := c.Commit(); err != nil {
		return nil, err
	}
	if err := remove(c.Ctx, d, in.Boolean("delete_s3", false)); err != nil {
		return nil, apiwrite.FailMessage(400, err.Error())
	}
	return apiwrite.Message(200, "Backup execution deleted.")
}

// RestoreDatabaseBackup is POST /cluster-databases/{uuid}/backups/{backup_uuid}/executions/{execution_uuid}/restore.
func RestoreDatabaseBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, backup, run, err := databaseRun(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	if err := noderestore.QueueRestore(c.Unit, found, run.ID, c.P.UserID); err != nil {
		if refusal, ok := errors.AsType[*noderestore.Error](err); ok {
			return nil, apiwrite.FailMessage(http.StatusBadRequest, refusal.Message)
		}
		return nil, err
	}
	if err := c.Audit("api.database.backup_restore_started", apiwrite.M("team_id", found.TeamID, "database_uuid", found.UUID,
		"backup_uuid", backup.UUID, "execution_uuid", run.UUID)); err != nil {
		return nil, err
	}
	url := "/api/v1/cluster-databases/" + found.UUID + "/backups/" + backup.UUID + "/executions/" + run.UUID + "/restore"
	return &apiwrite.Response{Status: http.StatusAccepted, Header: http.Header{"Location": {url}},
		Body: apiwrite.M("status", "queued", "message", "Database restore queued.", "status_url", url)}, nil
}

// ShowDatabaseRestore is GET …/restore: the last restore of the database, when it is of this run.
func ShowDatabaseRestore(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, _, run, err := databaseRun(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	cache, err := c.Cache()
	if err != nil {
		return nil, err
	}
	state, err := noderestore.ReadRestoreState(c.Ctx, cache, found.ID)
	if err != nil {
		return nil, err
	}
	if !state.Exists || state.ExecutionUUID != run.UUID {
		return nil, apiwrite.FailMessage(http.StatusNotFound, "Database restore not found.")
	}
	var failure any
	if allowed, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Write, found.ID); err != nil {
		return nil, err
	} else if allowed {
		failure = state.Error
	}
	return apiwrite.JSON(http.StatusOK, apiwrite.M("status", state.State, "bytes_done", state.BytesDone, "bytes_total", state.BytesTotal,
		"error", failure, "updated_at", state.UpdatedAt))
}
