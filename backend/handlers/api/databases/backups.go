package databases

import (
	"errors"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupschedules"
	"app/internal/databaseops"
	"app/internal/databases"
	"app/internal/live"
	"app/internal/serverstate"
	"app/models"
)

var backupFields = []string{
	"save_s3", "enabled", "dump_all", "frequency", "databases_to_backup",
	"database_backup_retention_amount_locally", "database_backup_retention_days_locally", "database_backup_retention_max_storage_locally",
	"database_backup_retention_amount_s3", "database_backup_retention_days_s3", "database_backup_retention_max_storage_s3",
	"s3_storage_uuid", "s3_storage_uuids", "timeout", "missing_backup_notification_days", "disable_local_backup",
}

// newFrequency are the rules of a new schedule. The fields of a changed one have another order in the errors.
const newFrequency = "required|string"

func validateBackup(c *apiwrite.Call, in apiwrite.Input, frequency string) *apiwrite.Errors {
	exists := func(_ *apiwrite.Validation, _ string, value any) []string {
		uuid, ok := value.(string)
		if !ok {
			return nil // Laravel skips "exists" after another rule failed.
		}
		if found, err := models.ExistsOwned[models.S3Storage](c.Ctx, c.P.TeamID, "uuid=$2", uuid); err != nil || !found {
			return []string{"The selected :attribute is invalid."}
		}
		return nil
	}
	flag := func(field string) apiwrite.FieldRules { return apiwrite.F(field, "boolean") }
	now, schedule := apiwrite.F("backup_now", "boolean|nullable"), apiwrite.F("frequency", frequency)
	rules := []apiwrite.FieldRules{flag("save_s3"), flag("disable_local_backup"), now, flag("enabled"), flag("dump_all")}
	if frequency == newFrequency {
		rules = []apiwrite.FieldRules{schedule, flag("enabled"), flag("save_s3"), flag("disable_local_backup"), flag("dump_all"), now}
	}
	rules = append(rules,
		apiwrite.F("s3_storage_uuid", "string", apiwrite.RuleFunc(exists), "nullable"),
		apiwrite.F("s3_storage_uuids", "array"),
		apiwrite.F("s3_storage_uuids.*", "string|distinct"),
		apiwrite.F("databases_to_backup", "string|nullable"),
	)
	if frequency != newFrequency {
		rules = append(rules, schedule)
	}
	for _, place := range []string{"locally", "s3"} {
		rules = append(rules,
			apiwrite.F("database_backup_retention_amount_"+place, "integer|min:0"),
			apiwrite.F("database_backup_retention_days_"+place, "integer|min:0"),
			apiwrite.F("database_backup_retention_max_storage_"+place, "numeric|min:0"))
	}
	return in.Validate(apiwrite.APIMessages(nil), append(rules,
		apiwrite.F("timeout", "integer|min:60|max:36000"),
		apiwrite.F("missing_backup_notification_days", "integer|min:0|max:365"),
	)...)
}

// backupRequest reads the parts that a new and a changed schedule share.
func backupRequest(c *apiwrite.Call, frequency string) (in apiwrite.Input, database *apiwrite.Resource, now bool, err error) {
	if in, err = c.Body(); err != nil {
		return in, nil, false, err
	}
	if errs := validateBackup(c, in, frequency); errs.Any() {
		return in, nil, false, apiwrite.Invalid(errs)
	}
	if frequency != newFrequency && !apiwrite.Bool(c.Param("scheduled_backup_uuid")) {
		return in, nil, false, apiwrite.FailMessage(400, "Scheduled backup UUID is required.")
	}
	if database, err = c.FindRouted("database"); err != nil {
		return in, nil, false, err
	}
	if err = c.Authorize("manageBackups", database); err != nil {
		return in, nil, false, err
	}
	now = apiwrite.Bool(in.Get("backup_now"))
	if now && !c.P.HasAbility("deploy") {
		return in, nil, false, apiwrite.FailMessage(403, missingDeploy+". A backup that runs now copies the database on the server, so it needs a token with the deploy permission.")
	}
	if frequency == newFrequency && !databases.EngineOf(database.Record).Backups {
		return in, nil, false, apiwrite.FailMessage(422, "Scheduled backups are not supported for this database type.")
	}
	if now {
		if reason := backupschedules.BlockedReason(database.ID(), database.Text("status")); reason != "" {
			err = apiwrite.InvalidField("backup_now", reason)
		}
	}
	return in, database, now, err
}

func checkFrequency(in apiwrite.Input) error {
	if apiwrite.ValidateCron(in.Text("frequency")) {
		return nil
	}
	return apiwrite.InvalidField("frequency", "Invalid cron expression or frequency format.")
}

// requestedStorages is requestedBackupS3Storages(): the ids of the selected storages, the primary one first. selected is false
// when the request selects none. backup is nil for a new schedule.
func requestedStorages(c *apiwrite.Call, in apiwrite.Input, backup *models.ScheduledDatabaseBackup) (ids []int64, selected bool, err error) {
	storages, selected, err := destinationsOf(backup).Requested(c.Unit, c.P.TeamID, in, "The selected S3 storage is invalid for this team.")
	if invalid, ok := errors.AsType[backupschedules.InvalidField](err); ok {
		err = apiwrite.InvalidField(invalid.Field, invalid.Message)
	}
	return backupschedules.StorageIDs(storages), selected, err
}

func destinationsOf(backup *models.ScheduledDatabaseBackup) backupschedules.Destinations {
	d := backupschedules.Destinations{Kind: "scheduled_database_backup"}
	if backup != nil {
		d.ID, d.Primary = backup.ID, backup.S3StorageID
	}
	return d
}

var (
	errStorageRequired = apiwrite.InvalidField("s3_storage_uuid", "The s3_storage_uuid or s3_storage_uuids field is required when save_s3 is true.")
	errLocalRequired   = apiwrite.InvalidField("disable_local_backup", "Local backups can only be disabled when save_s3 is true.")
)

func checkBackupExtra(in apiwrite.Input) error {
	if errs := apiwrite.NewErrors().Extra(in, append([]string{"backup_now"}, backupFields...)...); errs.Any() {
		return apiwrite.Invalid(errs)
	}
	return nil
}

func backupColumns(in apiwrite.Input, storages []int64, selected bool) *apiwrite.Map {
	columns := only(in, backupFields)
	columns.Delete("s3_storage_uuid")
	columns.Delete("s3_storage_uuids")
	if selected {
		columns.Set("s3_storage_id", nil)
		if len(storages) > 0 {
			columns.Set("s3_storage_id", storages[0])
		}
	}
	return columns
}

// checkDatabases is validateDatabasesBackupInput(). "|" separates the databases of MongoDB with their collections.
func checkDatabases(value any) error {
	if err := databases.CheckDatabaseNames(value); err != nil {
		return apiwrite.InvalidField("databases_to_backup", err.Error())
	}
	return nil
}

func CreateBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, database, now, err := backupRequest(c, newFrequency)
	if err != nil {
		return nil, err
	}
	e := databases.EngineOf(database.Record)
	if err := checkFrequency(in); err != nil {
		return nil, err
	}
	storages, selected, err := requestedStorages(c, in, nil)
	if err != nil {
		return nil, err
	}
	saveToS3 := in.Boolean("save_s3", false)
	if saveToS3 && len(storages) == 0 {
		return nil, errStorageRequired
	}
	if in.Boolean("disable_local_backup", false) && !saveToS3 {
		return nil, errLocalRequired
	}
	if err := checkBackupExtra(in); err != nil {
		return nil, err
	}
	columns := backupColumns(in, storages, selected)
	if !apiwrite.Bool(columns.Get("databases_to_backup")) && e.DatabaseName != "" {
		columns.Set("databases_to_backup", database.Get(e.DatabaseName))
	}
	if err := checkDatabases(columns.Get("databases_to_backup")); err != nil {
		return nil, err
	}
	columns.Set("database_id", database.ID())
	columns.Set("database_type", database.Model.Class)
	columns.Set("team_id", c.P.TeamID)
	for field, value := range map[string]bool{"enabled": true, "save_s3": false} {
		if columns.Get(field) == nil {
			columns.Set(field, value)
		}
	}
	if len(storages) > 0 {
		if err := c.AuthorizeTeam("write", backupschedules.ErrTeamCredentials.Error()); err != nil {
			return nil, err
		}
	}
	backup, err := models.Create[models.ScheduledDatabaseBackup](c.Ctx, columns)
	if err != nil {
		return nil, err
	}
	if err := destinationsOf(backup).Replace(c.Unit, nil, storages); err != nil {
		return nil, err
	}
	message := "Backup configuration created successfully."
	if now {
		backupschedules.Dispatch(c.Unit, backup.ID)
	}
	if err := c.Audit("api.database.backup_created", apiwrite.M(
		"team_id", c.P.TeamID, "database_uuid", database.UUID(), "backup_uuid", backup.UUID, "frequency", backup.Frequency,
		"save_s3", backup.SaveS3, "backup_now", now,
	)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", backup.UUID, "message", message))
}

// findBackup finds the schedule in the team of the token, and only below the database.
func findBackup(c *apiwrite.Call, database *apiwrite.Resource, missing string) (*models.ScheduledDatabaseBackup, error) {
	backup, err := models.LoadOwned[models.ScheduledDatabaseBackup](c.Ctx, c.P.TeamID, "database_id=$2 AND database_type=$3 AND uuid=$4", database.ID(), database.Model.Class, c.Param("scheduled_backup_uuid"))
	if err == nil && backup == nil {
		err = apiwrite.FailMessage(404, missing)
	}
	return backup, err
}

func UpdateBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, database, now, err := backupRequest(c, "string")
	if err != nil {
		return nil, err
	}
	removeUnnecessaryFields(in)
	if !apiwrite.Blank(in.Get("frequency")) {
		if err := checkFrequency(in); err != nil {
			return nil, err
		}
	}
	backup, err := findBackup(c, database, "Backup config not found.")
	if err != nil {
		return nil, err
	}
	storages, selected, err := requestedStorages(c, in, backup)
	if err != nil {
		return nil, err
	}
	had := backup.SaveS3
	saveToS3 := in.Boolean("save_s3", had)
	if in.Boolean("save_s3", false) && !selected || saveToS3 && selected && len(storages) == 0 {
		return nil, errStorageRequired
	}
	if err := checkBackupExtra(in); err != nil {
		return nil, err
	}
	if in.Boolean("disable_local_backup", false) && !saveToS3 {
		return nil, errLocalRequired
	}
	columns := backupColumns(in, storages, selected)
	if !saveToS3 {
		columns.Set("disable_local_backup", false)
	}
	if err := checkDatabases(columns.Get("databases_to_backup")); err != nil {
		return nil, err
	}
	destinations, stored := destinationsOf(backup), []int64{}
	if selected {
		if stored, err = destinations.Stored(c.Unit); err != nil {
			return nil, err
		}
		current, err := destinations.Selected(c.Unit, c.P.TeamID)
		if err != nil {
			return nil, err
		}
		// An older client sends only s3_storage_uuid. When it is already a destination, the other destinations stay.
		if ids := backupschedules.StorageIDs(current); !in.Has("s3_storage_uuids") && len(storages) > 0 && slices.Contains(ids, storages[0]) {
			storages = ids
		}
		if destinations.NeedTeam(stored, storages, saveToS3 && !had) {
			if err := c.AuthorizeTeam("write", backupschedules.ErrTeamCredentials.Error()); err != nil {
				return nil, err
			}
		}
	}
	if err := models.Update(c.Ctx, backup, columns); err != nil {
		return nil, err
	}
	if selected {
		if err := destinations.Replace(c.Unit, stored, storages); err != nil {
			return nil, err
		}
	}
	message := "Database backup configuration updated"
	if now {
		backupschedules.Dispatch(c.Unit, backup.ID)
	}
	changed := []any{}
	for _, field := range backupFields {
		if in.Has(field) {
			changed = append(changed, field)
		}
	}
	if err := c.Audit("api.database.backup_updated", apiwrite.M(
		"team_id", c.P.TeamID, "backup_uuid", backup.UUID, "database_id", backup.DatabaseID, "changed_fields", changed, "backup_now", now,
	)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, message)
}

// owned finds the schedule of a DELETE request.
func owned(c *apiwrite.Call, execution bool) (in apiwrite.Input, database *apiwrite.Resource, backup *models.ScheduledDatabaseBackup, err error) {
	if !apiwrite.Bool(c.Param("scheduled_backup_uuid")) {
		return in, nil, nil, apiwrite.FailMessage(400, "Scheduled backup UUID is required.")
	}
	if execution && !apiwrite.Bool(c.Param("execution_uuid")) {
		return in, nil, nil, apiwrite.FailMessage(400, "Execution UUID is required.")
	}
	if database, in, err = findFor(c, "delete"); err != nil {
		return in, nil, nil, err
	}
	backup, err = findBackup(c, database, "Backup configuration not found.")
	return in, database, backup, err
}

func DeleteBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, database, backup, err := owned(c, false)
	if err != nil {
		return nil, err
	}
	executions, err := models.Count[models.ScheduledDatabaseBackupExecution](c.Ctx, "scheduled_database_backup_id=$1", backup.ID)
	if err != nil {
		return nil, err
	}
	deleteS3 := in.Boolean("delete_s3", false)
	files, err := filesOf(c, database)
	if err != nil {
		return nil, err
	}
	if err := files.DeleteSchedule(c.Ctx, backup.ID, !files.KeepLocal, deleteS3); err != nil {
		return failedDelete(c, "Failed to delete backup.", err)
	}
	if err := c.Audit("api.database.backup_deleted", apiwrite.M(
		"team_id", c.P.TeamID, "database_uuid", database.UUID(), "backup_uuid", backup.UUID, "delete_s3", deleteS3, "executions_deleted", executions,
	)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Backup configuration and all executions deleted.")
}

func DeleteExecution(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, database, backup, err := owned(c, true)
	if err != nil {
		return nil, err
	}
	execution, err := models.Load[models.ScheduledDatabaseBackupExecution](c.Ctx, "scheduled_database_backup_id=$1 AND uuid=$2", backup.ID, c.Param("execution_uuid"))
	if err != nil {
		return nil, err
	}
	if execution == nil {
		return nil, apiwrite.NotFound("Backup execution")
	}
	deleteS3 := in.Boolean("delete_s3", false)
	files, err := filesOf(c, database)
	if err != nil {
		return nil, err
	}
	if err := files.DeleteExecution(c.Ctx, execution.ID, deleteS3); err != nil {
		return failedDelete(c, "Failed to delete backup execution.", err)
	}
	if err := c.Audit("api.database.backup_execution_deleted", apiwrite.M(
		"team_id", c.P.TeamID, "database_uuid", database.UUID(), "backup_uuid", backup.UUID, "execution_uuid", execution.UUID, "delete_s3", deleteS3,
	)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Backup execution deleted.")
}

func failedDelete(c *apiwrite.Call, message string, err error) (*apiwrite.Response, error) {
	if c.Ctx.Err() != nil {
		return nil, err
	}
	return apiwrite.Message(500, message)
}

// filesOf reads what the deletion needs and commits, because the deletion runs SSH and has its own transactions. The local files
// stay on a server that does not work.
func filesOf(c *apiwrite.Call, database *apiwrite.Resource) (*backupschedules.Files, error) {
	id, err := databaseops.ServerID(c.Unit, database.Record)
	if err != nil {
		return nil, err
	}
	server, err := serverstate.Load(c.Ctx, c.Tx, id)
	if err != nil {
		return nil, err
	}
	files := &backupschedules.Files{Deps: live.ForCall(c), KeepLocal: true}
	if (&serverstate.Env{}).Functional(server) {
		files.Server, files.KeepLocal = server.Server, false
	}
	c.SlowReply(10 * time.Minute)
	return files, c.Commit()
}
