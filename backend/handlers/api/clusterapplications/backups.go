package clusterapplications

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/live"
	"app/internal/nodebackup"
	"app/internal/workload"
	"app/models"
)

var databaseScheduleKeys = []string{
	"frequency", "enabled", "databases_to_backup", "dump_all",
	"database_backup_retention_amount_s3", "database_backup_retention_days_s3", "database_backup_retention_max_storage_s3",
	"timeout", "missing_backup_notification_days",
}

const databaseNameMessage = "Enter database names separated by commas. A name has letters, digits, `_`, and `-`."
const databaseNameRule = `regex:/^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}(\s*,\s*[A-Za-z0-9_][A-Za-z0-9_-]{0,63})*$/`

var databaseShapeMessages = apiwrite.Messages{"databases_to_backup.regex": databaseNameMessage}

func validateFields(in apiwrite.Input, rules []apiwrite.FieldRules, allowed []string, messages apiwrite.Messages) error {
	errs := in.Validate(apiwrite.APIMessages(messages), rules...).Extra(in, allowed...)
	if errs.Any() {
		return apiwrite.Invalid(errs)
	}
	return nil
}

func databaseShapeRules(optional bool) []apiwrite.FieldRules {
	if !optional {
		return []apiwrite.FieldRules{
			apiwrite.F("frequency", "required", "string"),
			apiwrite.F("s3_storage_uuid", "required", "string"),
		}
	}
	return []apiwrite.FieldRules{
		apiwrite.F("frequency", "sometimes", "string"),
		apiwrite.F("enabled", "sometimes", "boolean"),
		apiwrite.F("databases_to_backup", "sometimes", "nullable", "string", "max:2000", databaseNameRule),
		apiwrite.F("dump_all", "sometimes", "boolean"),
		apiwrite.F("database_backup_retention_amount_s3", "sometimes", "integer", "min:0", "max:10000"),
		apiwrite.F("database_backup_retention_days_s3", "sometimes", "integer", "min:0"),
		apiwrite.F("database_backup_retention_max_storage_s3", "sometimes", "numeric", "min:0"),
		apiwrite.F("timeout", "sometimes", "integer", "min:60", "max:36000"),
		apiwrite.F("missing_backup_notification_days", "sometimes", "integer", "min:0", "max:365"),
		apiwrite.F("s3_storage_uuid", "sometimes", "string"),
	}
}

func scheduleError(c *apiwrite.Call, err error, rename map[string]string) error {
	if err == nil {
		return nil
	}
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok && refusal.Denied {
		return c.AuthorizeTeam("write", refusal.Message)
	}
	if invalid, ok := errors.AsType[*nodebackup.ValidationError](err); ok {
		errs := apiwrite.NewErrors()
		invalid.Errors.All(func(attribute, message string) {
			if name := rename[attribute]; name != "" {
				attribute = name
			}
			errs.Add(attribute, message)
		})
		return apiwrite.Invalid(errs)
	}
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return apiwrite.FailMessage(400, refusal.Message)
	}
	return err
}

func findDatabaseBackup(c *apiwrite.Call, found *models.NodeWorkload) (*models.ScheduledDatabaseBackup, error) {
	backup, err := nodebackup.FindDatabaseSchedule(c.Unit, found, c.Param("backup_uuid"))
	if err != nil {
		return nil, err
	}
	if backup == nil {
		return nil, apiwrite.FailMessage(404, "Backup schedule not found.")
	}
	return backup, nil
}

func findStorageByUUID(storages []*models.S3Storage, uuid string) *models.S3Storage {
	for _, storage := range storages {
		if storage.UUID == uuid {
			return storage
		}
	}
	return nil
}

func storageByID(c *apiwrite.Call, team int64, id *int64) (*models.S3Storage, error) {
	if id == nil {
		return nil, nil
	}
	return models.FirstOwned[models.S3Storage](c.Ctx, team, "", "id=$2", *id)
}

func databaseBackupRow(c *apiwrite.Call, team int64, backup *models.ScheduledDatabaseBackup) (*apiwrite.Map, error) {
	var s3UUID any
	storage, err := storageByID(c, team, backup.S3StorageID)
	if err != nil {
		return nil, err
	}
	if storage != nil {
		s3UUID = storage.UUID
	}
	var databases any
	if backup.DatabasesToBackup != nil {
		databases = *backup.DatabasesToBackup
	}
	return apiwrite.M(
		"uuid", backup.UUID, "frequency", backup.Frequency, "enabled", backup.Enabled, "s3_storage_uuid", s3UUID,
		"databases_to_backup", databases, "dump_all", backup.DumpAll,
		"database_backup_retention_amount_s3", backup.DatabaseBackupRetentionAmountS3,
		"database_backup_retention_days_s3", backup.DatabaseBackupRetentionDaysS3,
		"database_backup_retention_max_storage_s3", apiwrite.Float(backup.DatabaseBackupRetentionMaxStorageS3),
		"timeout", backup.Timeout, "missing_backup_notification_days", backup.MissingBackupNotificationDays,
		"created_at", models.JSONTime(backup.CreatedAt),
	), nil
}

// ListDatabaseBackups lists the dump backup schedules of a cluster database, the oldest first.
func ListDatabaseBackups(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	backups, err := nodebackup.DatabaseSchedules(c.Unit, found)
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, backup := range backups {
		row, err := databaseBackupRow(c, found.TeamID, backup)
		if err != nil {
			return nil, err
		}
		list = append(list, row)
	}
	return apiwrite.JSON(200, list)
}

// CreateDatabaseBackup creates a dump backup schedule of a cluster database.
func CreateDatabaseBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if err := validateFields(in, databaseShapeRules(false), []string{"frequency", "s3_storage_uuid"}, nil); err != nil {
		return nil, err
	}
	storages, err := nodebackup.Storages(c.Unit, found.TeamID, nil)
	if err != nil {
		return nil, err
	}
	s3 := findStorageByUUID(storages, in.Text("s3_storage_uuid"))
	if s3 == nil {
		errs := apiwrite.NewErrors()
		errs.Add("s3_storage_uuid", "Select a usable S3 storage of the team.")
		return nil, apiwrite.Invalid(errs)
	}
	backup, err := nodebackup.CreateDatabaseSchedule(c.Unit, found, in.Text("frequency"), s3, "api", func() (bool, error) {
		return c.P.Allows("write", "", "", ""), nil
	})
	if err != nil {
		return nil, scheduleError(c, err, nil)
	}
	row, err := databaseBackupRow(c, found.TeamID, backup)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, row)
}

// UpdateDatabaseBackup changes a dump backup schedule of a cluster database.
func UpdateDatabaseBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	backup, err := findDatabaseBackup(c, found)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	allowed := append(append([]string{}, databaseScheduleKeys...), "s3_storage_uuid")
	if err := validateFields(in, databaseShapeRules(true), allowed, databaseShapeMessages); err != nil {
		return nil, err
	}
	var s3 *models.S3Storage
	if in.Has("s3_storage_uuid") {
		storages, err := nodebackup.Storages(c.Unit, found.TeamID, backup.S3StorageID)
		if err != nil {
			return nil, err
		}
		s3 = findStorageByUUID(storages, in.Text("s3_storage_uuid"))
	} else {
		if s3, err = storageByID(c, found.TeamID, backup.S3StorageID); err != nil {
			return nil, err
		}
	}
	if s3 == nil {
		errs := apiwrite.NewErrors()
		errs.Add("s3_storage_uuid", "Select a usable S3 storage of the team.")
		return nil, apiwrite.Invalid(errs)
	}
	input := apiwrite.M(
		"frequency", backup.Frequency, "enabled", backup.Enabled, "databases_to_backup", nil, "dump_all", backup.DumpAll,
		"database_backup_retention_amount_s3", backup.DatabaseBackupRetentionAmountS3,
		"database_backup_retention_days_s3", backup.DatabaseBackupRetentionDaysS3,
		"database_backup_retention_max_storage_s3", backup.DatabaseBackupRetentionMaxStorageS3,
		"timeout", backup.Timeout, "missing_backup_notification_days", backup.MissingBackupNotificationDays,
	)
	if backup.DatabasesToBackup != nil {
		input.Set("databases_to_backup", *backup.DatabasesToBackup)
	}
	for _, field := range databaseScheduleKeys {
		if in.Has(field) {
			input.Set(field, in.Get(field))
		}
	}
	if err := nodebackup.UpdateDatabaseSchedule(c.Unit, found, backup, input, s3, "api", func() (bool, error) {
		return c.P.Allows("write", "", "", ""), nil
	}); err != nil {
		return nil, scheduleError(c, err, nil)
	}
	row, err := databaseBackupRow(c, found.TeamID, backup)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, row)
}

// DeleteDatabaseBackup deletes a dump backup schedule of a cluster database and its runs.
func DeleteDatabaseBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Delete)
	if err != nil {
		return nil, err
	}
	backup, err := findDatabaseBackup(c, found)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	deleteS3 := in.Boolean("delete_s3", false)
	d := live.ForCall(c)
	c.SlowReply(10 * time.Minute)
	if err := c.Commit(); err != nil {
		return nil, err
	}
	if err := nodebackup.DeleteDatabaseSchedule(c.Ctx, d, found, backup, deleteS3, "api"); err != nil {
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			return nil, apiwrite.FailMessage(400, refusal.Message)
		}
		return nil, apiwrite.FailMessage(400, err.Error())
	}
	return apiwrite.Message(200, "Backup schedule deleted.")
}

// RunDatabaseBackup queues a dump backup of a cluster database now.
func RunDatabaseBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	backup, err := findDatabaseBackup(c, found)
	if err != nil {
		return nil, err
	}
	if err := nodebackup.RunDatabaseScheduleNow(c.Unit, found, backup, "api"); err != nil {
		return nil, scheduleError(c, err, nil)
	}
	return apiwrite.Message(200, "Backup queued.")
}

// DatabaseBackupExecutions lists the newest runs of a dump backup schedule.
func DatabaseBackupExecutions(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	backup, err := findDatabaseBackup(c, found)
	if err != nil {
		return nil, err
	}
	executions, err := models.List[models.ScheduledDatabaseBackupExecution](c.Ctx, "id DESC", "scheduled_database_backup_id=$1", backup.ID)
	if err != nil {
		return nil, err
	}
	list := []any{}
	for i, execution := range executions {
		if i >= 100 {
			break
		}
		var size any
		if execution.Size != nil {
			if n, err := strconv.ParseInt(strings.TrimSpace(*execution.Size), 10, 64); err == nil {
				size = n
			} else {
				size = int64(0)
			}
		}
		var message, filename any
		if execution.Message != nil {
			message = *execution.Message
		}
		if execution.Filename != nil {
			filename = *execution.Filename
		}
		list = append(list, apiwrite.M("uuid", execution.UUID, "status", execution.Status, "message", message,
			"size", size, "filename", filename, "created_at", models.JSONTime(execution.CreatedAt), "finished_at", models.JSONTime(execution.FinishedAt)))
	}
	return apiwrite.JSON(200, list)
}
