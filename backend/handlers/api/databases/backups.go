package databases

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/databaseops"
	"app/internal/databases"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/serverstate"
	"app/models"
)

const useTeamCredentials = "You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages."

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
		if found, err := models.Exists[models.S3Storage](c.Ctx, "uuid=$1", uuid); err != nil || !found {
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
func backupRequest(c *apiwrite.Call, frequency, ability string) (in apiwrite.Input, database *apiwrite.Resource, now bool, err error) {
	if in, err = c.Body(); err != nil {
		return in, nil, false, err
	}
	if errs := validateBackup(c, in, frequency); errs.Any() {
		return in, nil, false, apiwrite.Invalid(errs)
	}
	if database, err = c.FindRouted("database"); err != nil {
		return in, nil, false, err
	}
	if err = c.Authorize(ability, database); err != nil {
		return in, nil, false, err
	}
	now = apiwrite.Bool(in.Get("backup_now"))
	if now && !canDeploy(c) {
		err = apiwrite.FailMessage(403, missingDeploy+". A backup that runs now copies the database on the server, so it needs a token with the deploy permission.")
	}
	return in, database, now, err
}

func checkFrequency(in apiwrite.Input) error {
	if apiwrite.ValidateCron(in.Text("frequency")) {
		return nil
	}
	return apiwrite.InvalidField("frequency", "Invalid cron expression or frequency format.")
}

// requestedStorages is requestedBackupS3Storages(): the ids of the selected
// storages, the primary one first. selected is false when the request selects none.
func requestedStorages(c *apiwrite.Call, in apiwrite.Input) (ids []int64, selected bool, err error) {
	hasList, primary := in.Has("s3_storage_uuids"), in.Get("s3_storage_uuid")
	if !hasList && apiwrite.Blank(primary) {
		return nil, false, nil
	}
	items := []any{primary}
	if hasList {
		items, _ = in.Get("s3_storage_uuids").([]any)
		if fields, ok := in.Get("s3_storage_uuids").(*apiwrite.Map); ok {
			for _, key := range fields.Keys() {
				items = append(items, fields.Get(key))
			}
		}
	}
	uuids := make([]string, len(items))
	for i, item := range items {
		uuids[i] = apiwrite.String(item)
	}
	first := apiwrite.String(primary)
	if primary == nil && len(uuids) > 0 {
		first = uuids[0]
	}
	if strings.TrimSpace(first) != "" && !slices.Contains(uuids, first) {
		return nil, true, apiwrite.InvalidField("s3_storage_uuid", "The s3_storage_uuid must be one of the s3_storage_uuids.")
	}
	storages, err := models.List[models.S3Storage](c.Ctx, "name", "team_id=$1 AND uuid=ANY($2)", c.P.TeamID, uuids)
	if err != nil {
		return nil, true, err
	}
	if len(storages) != len(uuids) {
		field := "s3_storage_uuid"
		if hasList {
			field = "s3_storage_uuids"
		}
		return nil, true, apiwrite.InvalidField(field, "The selected S3 storage is invalid for this team.")
	}
	for _, storage := range storages {
		if storage.UUID == first {
			ids = append([]int64{storage.ID}, ids...)
		} else {
			ids = append(ids, storage.ID)
		}
	}
	return ids, true, nil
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

// syncStorages is the pivot part of syncS3Storages(). The schedule already has its primary storage.
func syncStorages(c *apiwrite.Call, backup *models.ScheduledDatabaseBackup, storages []int64) error {
	if _, err := c.Tx.ExecContext(c.Ctx, `DELETE FROM scheduled_database_backup_s3_storage WHERE scheduled_database_backup_id=$1 AND NOT s3_storage_id=ANY($2)`,
		backup.ID, append([]int64{}, storages...)); err != nil {
		return err
	}
	for _, id := range storages {
		if _, err := c.Tx.ExecContext(c.Ctx, `INSERT INTO scheduled_database_backup_s3_storage (scheduled_database_backup_id, s3_storage_id, created_at, updated_at)
 SELECT $1, $2, $3, $3 WHERE NOT EXISTS (SELECT 1 FROM scheduled_database_backup_s3_storage WHERE scheduled_database_backup_id=$1 AND s3_storage_id=$2)`,
			backup.ID, id, c.Now().Format(time.DateTime)); err != nil {
			return err
		}
	}
	return nil
}

// notRunning follows the message of a saved schedule whose backup cannot run now.
const notRunning = " The backup did not start, because the database is not running."

// runBackup queues a backup now. The job skips a database that is not running, so started is false for it. The database
// of Coolify, with the ID 0, always counts as running.
func runBackup(c *apiwrite.Call, database *apiwrite.Resource, backup *models.ScheduledDatabaseBackup) (started bool) {
	if database.ID() != 0 && !strings.HasPrefix(database.Text("status"), "running") {
		return false
	}
	c.Dispatch(handoff.Job{Class: `App\Jobs\DatabaseBackupJob`, Args: handoff.Args{"backup": handoff.Model("ScheduledDatabaseBackup", backup.ID)}})
	return true
}

func CreateBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, database, now, err := backupRequest(c, newFrequency, "manageBackups")
	if err != nil {
		return nil, err
	}
	e := databases.EngineOf(database.Record)
	if !e.Backups {
		return nil, apiwrite.FailMessage(422, "Scheduled backups are not supported for this database type.")
	}
	if err := checkFrequency(in); err != nil {
		return nil, err
	}
	storages, selected, err := requestedStorages(c, in)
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
		if err := c.AuthorizeTeam("write", useTeamCredentials); err != nil {
			return nil, err
		}
	}
	backup, err := models.Create[models.ScheduledDatabaseBackup](c.Ctx, columns)
	if err != nil {
		return nil, err
	}
	if err := syncStorages(c, backup, storages); err != nil {
		return nil, err
	}
	message := "Backup configuration created successfully."
	if now {
		if now = runBackup(c, database, backup); !now {
			message += notRunning
		}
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
func findBackup(c *apiwrite.Call, in apiwrite.Input, database *apiwrite.Resource, missing string) (*models.ScheduledDatabaseBackup, error) {
	backup, err := models.Load[models.ScheduledDatabaseBackup](c.Ctx, "team_id=$1 AND database_id=$2 AND database_type=$3 AND uuid=$4",
		c.P.TeamID, database.ID(), database.Model.Class, parameter(c, in, "scheduled_backup_uuid"))
	if err == nil && backup == nil {
		err = apiwrite.FailMessage(404, missing)
	}
	return backup, err
}

// parameter is $request->name: a field of the request replaces the one in the route.
func parameter(c *apiwrite.Call, in apiwrite.Input, name string) string {
	if in.Has(name) {
		return in.Text(name)
	}
	return c.Param(name)
}

func UpdateBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, database, now, err := backupRequest(c, "string", "update")
	if err != nil {
		return nil, err
	}
	removeUnnecessaryFields(in)
	if !apiwrite.Blank(in.Get("frequency")) {
		if err := checkFrequency(in); err != nil {
			return nil, err
		}
	}
	storages, selected, err := requestedStorages(c, in)
	if err != nil {
		return nil, err
	}
	backup, err := findBackup(c, in, database, "Backup config not found.")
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
	if selected {
		current, stored, err := storagesOf(c, backup)
		if err != nil {
			return nil, err
		}
		// An older client sends only s3_storage_uuid. When it is already a destination, the other destinations stay.
		if !in.Has("s3_storage_uuids") && slices.Contains(current, storages[0]) {
			storages = current
		}
		// A change that turns S3 backups on counts every storage as new.
		if saveToS3 && !had {
			stored = nil
		}
		if slices.ContainsFunc(storages, func(id int64) bool { return !slices.Contains(stored, id) }) {
			if err := c.AuthorizeTeam("write", useTeamCredentials); err != nil {
				return nil, err
			}
		}
	}
	if err := models.Update(c.Ctx, backup, columns); err != nil {
		return nil, err
	}
	if selected {
		if err := syncStorages(c, backup, storages); err != nil {
			return nil, err
		}
	}
	message := "Database backup configuration updated"
	if now {
		if now = runBackup(c, database, backup); !now {
			message += "." + notRunning
		}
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

// storagesOf reads the destinations of a schedule: current is
// selectedS3Storages(), and stored also has the primary storage of its column.
func storagesOf(c *apiwrite.Call, backup *models.ScheduledDatabaseBackup) (current, stored []int64, err error) {
	current, err = models.Pluck[models.S3Storage, int64](c.Ctx, "id", "name", "id IN (SELECT s3_storage_id FROM scheduled_database_backup_s3_storage WHERE scheduled_database_backup_id=$1)", backup.ID)
	if err != nil {
		return nil, nil, err
	}
	stored = slices.Clone(current)
	if primary := backup.S3StorageID; primary != nil && *primary != 0 && !slices.Contains(stored, *primary) {
		stored = append(stored, *primary)
	}
	if len(current) == 0 {
		current = stored
	}
	return current, stored, nil
}

// owned finds the schedule of a DELETE request.
func owned(c *apiwrite.Call) (in apiwrite.Input, database *apiwrite.Resource, backup *models.ScheduledDatabaseBackup, err error) {
	if database, in, err = findFor(c, "delete"); err != nil {
		return in, nil, nil, err
	}
	backup, err = findBackup(c, in, database, "Backup configuration not found.")
	return in, database, backup, err
}

func DeleteBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, database, backup, err := owned(c)
	if err != nil {
		return nil, err
	}
	executions, err := models.List[models.ScheduledDatabaseBackupExecution](c.Ctx, "created_at DESC, id", "scheduled_database_backup_id=$1", backup.ID)
	if err != nil {
		return nil, err
	}
	deleteS3 := in.Boolean("delete_s3", false)
	files, err := filesOf(c, database, deleteS3, executions)
	if err != nil {
		return nil, err
	}
	// PHP rolls back every row after a failure, so the rows change only after the files are gone.
	for _, execution := range executions {
		if err := files.delete(execution, nil); err != nil {
			return failedDelete(c, "Failed to delete backup.", err)
		}
	}
	for _, execution := range executions {
		if err := models.Delete(c.Ctx, execution); err != nil {
			return nil, err
		}
	}
	if err := models.Delete(c.Ctx, backup); err != nil {
		return nil, err
	}
	if err := c.Audit("api.database.backup_deleted", apiwrite.M(
		"team_id", c.P.TeamID, "database_uuid", database.UUID(), "backup_uuid", backup.UUID, "delete_s3", deleteS3, "executions_deleted", len(executions),
	)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Backup configuration and all executions deleted.")
}

func DeleteExecution(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, database, backup, err := owned(c)
	if err != nil {
		return nil, err
	}
	execution, err := models.Load[models.ScheduledDatabaseBackupExecution](c.Ctx, "scheduled_database_backup_id=$1 AND uuid=$2", backup.ID, parameter(c, in, "execution_uuid"))
	if err != nil {
		return nil, err
	}
	if execution == nil {
		return nil, apiwrite.NotFound("Backup execution")
	}
	deleteS3 := in.Boolean("delete_s3", false)
	files, err := filesOf(c, database, deleteS3, []*models.ScheduledDatabaseBackupExecution{execution})
	if err != nil {
		return nil, err
	}
	// Here, PHP keeps the copies that it deleted before a failure.
	mark := func(copy *models.DatabaseBackupS3Replica) error {
		return errors.Join(models.Update(c.Ctx, copy, apiwrite.M("s3_storage_deleted", true)), c.Commit())
	}
	failed := files.delete(execution, mark)
	if deleteS3 {
		if err := summarize(c, execution); err != nil {
			return nil, err
		}
	}
	if failed != nil {
		return failedDelete(c, "Failed to delete backup execution.", failed)
	}
	if err := models.Delete(c.Ctx, execution); err != nil {
		return nil, err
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

// backupFiles deletes the files of executions, on the server and in the storages.
type backupFiles struct {
	c      *apiwrite.Call
	server *serverstate.Server // Without a value, the local files stay.
	copies map[int64][]*models.DatabaseBackupS3Replica
}

const liveCopies = "s3_uploaded AND NOT s3_storage_deleted"

// filesOf reads what the deletion needs and commits, because the deletion runs SSH.
func filesOf(c *apiwrite.Call, database *apiwrite.Resource, deleteS3 bool, executions []*models.ScheduledDatabaseBackupExecution) (*backupFiles, error) {
	id, err := databaseops.ServerID(c.Unit, database.Record)
	if err != nil {
		return nil, err
	}
	server, err := serverstate.Load(c.Ctx, c.Tx, id)
	if err != nil {
		return nil, err
	}
	files := &backupFiles{c: c, copies: map[int64][]*models.DatabaseBackupS3Replica{}}
	if (&serverstate.Env{}).Functional(server) {
		files.server = server
	}
	for _, execution := range executions {
		if !deleteS3 {
			break
		}
		if files.copies[execution.ID], err = models.List[models.DatabaseBackupS3Replica](c.Ctx, "id", "execution_id=$1 AND "+liveCopies, execution.ID); err != nil {
			return nil, err
		}
	}
	c.SlowReply(10 * time.Minute)
	return files, c.Commit()
}

// delete removes the files of one execution. mark runs after each deleted copy.
func (f *backupFiles) delete(execution *models.ScheduledDatabaseBackupExecution, mark func(*models.DatabaseBackupS3Replica) error) error {
	name := ""
	if execution.Filename != nil {
		name = *execution.Filename
	}
	if f.server != nil && apiwrite.Bool(name) && !execution.LocalStorageDeleted {
		if err := backupstorage.DeleteLocal(f.c.Ctx, &live.Deps{Remote: f.c.Remote}, f.server.Server, true, name); err != nil {
			return err
		}
	}
	for _, copy := range f.copies[execution.ID] {
		if copy.S3StorageID == nil {
			return errors.New("the storage of a copy does not exist")
		}
		if strings.TrimSpace(name) != "" {
			if err := f.deleteObject(f.c.Ctx, *copy.S3StorageID, name); err != nil {
				return err
			}
		}
		if mark != nil {
			if err := mark(copy); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *backupFiles) deleteObject(ctx context.Context, storage int64, name string) error {
	d := &live.Deps{DB: f.c.Effects.Writer, HTTP: f.c.HTTP, Write: f.c.Service, Now: f.c.Now}
	storages, err := backupstorage.Load(ctx, d, "id", "id=$1", storage)
	if err != nil {
		return err
	}
	if len(storages) == 0 {
		return errors.New("the storage of a copy does not exist")
	}
	return storages[0].DeleteObjects(ctx, d, []string{name})
}

// summarize is refreshS3Summary().
func summarize(c *apiwrite.Call, execution *models.ScheduledDatabaseBackupExecution) error {
	copies, err := models.List[models.DatabaseBackupS3Replica](c.Ctx, "id", "execution_id=$1", execution.ID)
	if err != nil || len(copies) == 0 {
		return err
	}
	uploaded, deleted := 0, 0
	for _, copy := range copies {
		if copy.S3Uploaded != nil && *copy.S3Uploaded {
			uploaded++
			if copy.S3StorageDeleted {
				deleted++
			}
		}
	}
	summary := apiwrite.M("s3_uploaded", uploaded == len(copies), "s3_storage_deleted", uploaded > 0 && deleted == uploaded)
	return errors.Join(models.Update(c.Ctx, execution, summary), c.Commit())
}
