package apiwritedatabases

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/databaseops"
	"app/internal/dockerconf"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/outbound"
	"app/internal/serverstate"
)

const useTeamCredentials = "You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages."

var backupFields = []string{
	"save_s3", "enabled", "dump_all", "frequency", "databases_to_backup",
	"database_backup_retention_amount_locally", "database_backup_retention_days_locally", "database_backup_retention_max_storage_locally",
	"database_backup_retention_amount_s3", "database_backup_retention_days_s3", "database_backup_retention_max_storage_s3",
	"s3_storage_uuid", "s3_storage_uuids", "timeout", "missing_backup_notification_days", "disable_local_backup",
}

func validateBackup(c *apiwrite.Call, in apiwrite.Input, frequency string) *apiwrite.Errors {
	exists := func(_ *apiwrite.Validation, _ string, value any) []string {
		uuid, ok := value.(string)
		if !ok {
			return nil // Laravel skips "exists" after another rule failed.
		}
		if found, err := c.Exists("s3_storages WHERE uuid=$1", uuid); err != nil || !found {
			return []string{"The selected :attribute is invalid."}
		}
		return nil
	}
	rules := []apiwrite.FieldRules{apiwrite.F("frequency", frequency)}
	for _, field := range []string{"enabled", "save_s3", "disable_local_backup", "dump_all"} {
		rules = append(rules, apiwrite.F(field, "boolean"))
	}
	rules = append(rules,
		apiwrite.F("backup_now", "boolean|nullable"),
		apiwrite.F("s3_storage_uuid", "string", apiwrite.RuleFunc(exists), "nullable"),
		apiwrite.F("s3_storage_uuids", "array"),
		apiwrite.F("s3_storage_uuids.*", "string|distinct"),
		apiwrite.F("databases_to_backup", "string|nullable"),
	)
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

// backupRequest reads the parts that a new and a changed schedule share. The
// fields of the request replace the UUIDs in the route, as in find().
func backupRequest(c *apiwrite.Call, frequency, ability string) (in apiwrite.Input, database *apiwrite.Resource, now bool, err error) {
	if in, err = c.Body(); err != nil {
		return in, nil, false, err
	}
	if errs := validateBackup(c, in, frequency); errs.Any() {
		return in, nil, false, apiwrite.Invalid(errs)
	}
	if database, err = find(c, in); err != nil {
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
	storages, err := c.List("s3_storage", "name", "team_id=$1 AND uuid=ANY($2)", c.P.TeamID, uuids)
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
		if storage.UUID() == first {
			ids = append([]int64{storage.ID()}, ids...)
		} else {
			ids = append(ids, storage.ID())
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
	if !apiwrite.Bool(value) {
		return nil
	}
	check := func(name, context string) error {
		if err := dockerconf.ShellSafePath(name, context); err != nil {
			return apiwrite.InvalidField("databases_to_backup", err.Error())
		}
		return nil
	}
	for entry := range strings.SplitSeq(apiwrite.String(value), "|") {
		entry = strings.Trim(entry, " \n\r\t\v\x00")
		names, context := entry, "database name"
		if database, collections, ok := strings.Cut(entry, ":"); ok {
			if err := check(database, context); err != nil {
				return err
			}
			names, context = collections, "collection name"
		}
		for name := range strings.SplitSeq(names, ",") {
			if err := check(strings.Trim(name, " \n\r\t\v\x00"), context); err != nil {
				return err
			}
		}
	}
	return nil
}

// syncStorages is the pivot part of syncS3Storages(). The schedule already has its primary storage.
func syncStorages(c *apiwrite.Call, backup *apiwrite.Record, storages []int64) error {
	if _, err := c.Tx.ExecContext(c.Ctx, `DELETE FROM scheduled_database_backup_s3_storage WHERE scheduled_database_backup_id=$1 AND NOT s3_storage_id=ANY($2)`,
		backup.ID(), append([]int64{}, storages...)); err != nil {
		return err
	}
	for _, id := range storages {
		if _, err := c.Tx.ExecContext(c.Ctx, `INSERT INTO scheduled_database_backup_s3_storage (scheduled_database_backup_id, s3_storage_id, created_at, updated_at)
 SELECT $1, $2, $3, $3 WHERE NOT EXISTS (SELECT 1 FROM scheduled_database_backup_s3_storage WHERE scheduled_database_backup_id=$1 AND s3_storage_id=$2)`,
			backup.ID(), id, c.Now().Format(time.DateTime)); err != nil {
			return err
		}
	}
	return nil
}

func runBackup(c *apiwrite.Call, backup *apiwrite.Record) {
	c.Dispatch(handoff.Job{Class: `App\Jobs\DatabaseBackupJob`, Args: handoff.Args{"backup": handoff.Model("ScheduledDatabaseBackup", backup.ID())}})
}

func CreateBackup(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, database, now, err := backupRequest(c, "required|string", "manageBackups")
	if err != nil {
		return nil, err
	}
	e := engineOf(database.Record)
	if !e.backups {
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
	if !apiwrite.Bool(columns.Get("databases_to_backup")) && e.databaseName != "" {
		columns.Set("databases_to_backup", database.Get(e.databaseName))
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
	backup, err := c.Create("scheduled_database_backup", columns)
	if err != nil {
		return nil, err
	}
	if err := syncStorages(c, backup, storages); err != nil {
		return nil, err
	}
	if now {
		runBackup(c, backup)
	}
	if err := c.Audit("api.database.backup_created", apiwrite.M(
		"team_id", c.P.TeamID, "database_uuid", database.UUID(), "backup_uuid", backup.UUID(), "frequency", backup.Get("frequency"),
		"save_s3", apiwrite.Bool(backup.Get("save_s3")), "backup_now", now,
	)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", backup.UUID(), "message", "Backup configuration created successfully."))
}

// findBackup finds the schedule in the team of the token, and only below the database.
func findBackup(c *apiwrite.Call, in apiwrite.Input, database *apiwrite.Resource, missing string) (*apiwrite.Record, error) {
	backup, err := c.Load("scheduled_database_backup", "team_id=$1 AND database_id=$2 AND database_type=$3 AND uuid=$4",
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
	had := apiwrite.Bool(backup.Get("save_s3"))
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
	if err := backup.Fill(columns); err != nil {
		return nil, err
	}
	if err := c.Save(backup); err != nil {
		return nil, err
	}
	if selected {
		if err := syncStorages(c, backup, storages); err != nil {
			return nil, err
		}
	}
	if now {
		runBackup(c, backup)
	}
	changed := []any{}
	for _, field := range backupFields {
		if in.Has(field) {
			changed = append(changed, field)
		}
	}
	if err := c.Audit("api.database.backup_updated", apiwrite.M(
		"team_id", c.P.TeamID, "backup_uuid", backup.UUID(), "database_id", backup.Get("database_id"), "changed_fields", changed, "backup_now", now,
	)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Database backup configuration updated")
}

// storagesOf reads the destinations of a schedule: current is
// selectedS3Storages(), and stored also has the primary storage of its column.
func storagesOf(c *apiwrite.Call, backup *apiwrite.Record) (current, stored []int64, err error) {
	primary := apiwrite.Int(backup.Raw("s3_storage_id"))
	storages, err := c.List("s3_storage", "name", "id IN (SELECT s3_storage_id FROM scheduled_database_backup_s3_storage WHERE scheduled_database_backup_id=$1)", backup.ID())
	if err != nil {
		return nil, nil, err
	}
	for _, storage := range storages {
		current = append(current, storage.ID())
	}
	stored = slices.Clone(current)
	if primary != 0 && !slices.Contains(stored, primary) {
		stored = append(stored, primary)
	}
	if len(current) == 0 {
		current = stored
	}
	return current, stored, nil
}

// owned finds the schedule of a DELETE request.
func owned(c *apiwrite.Call) (in apiwrite.Input, database *apiwrite.Resource, backup *apiwrite.Record, err error) {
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
	executions, err := c.List("scheduled_database_backup_execution", "created_at DESC, id", "scheduled_database_backup_id=$1", backup.ID())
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
	for _, rec := range append(executions, backup) {
		if err := c.Delete(rec); err != nil {
			return nil, err
		}
	}
	if err := c.Audit("api.database.backup_deleted", apiwrite.M(
		"team_id", c.P.TeamID, "database_uuid", database.UUID(), "backup_uuid", backup.UUID(), "delete_s3", deleteS3, "executions_deleted", len(executions),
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
	execution, err := c.Load("scheduled_database_backup_execution", "scheduled_database_backup_id=$1 AND uuid=$2", backup.ID(), parameter(c, in, "execution_uuid"))
	if err != nil {
		return nil, err
	}
	if execution == nil {
		return nil, apiwrite.NotFound("Backup execution")
	}
	deleteS3 := in.Boolean("delete_s3", false)
	files, err := filesOf(c, database, deleteS3, []*apiwrite.Record{execution})
	if err != nil {
		return nil, err
	}
	// Here, PHP keeps the copies that it deleted before a failure.
	mark := func(copy *apiwrite.Record) error {
		if err := copy.Set("s3_storage_deleted", true); err != nil {
			return err
		}
		return errors.Join(c.Save(copy), c.Commit())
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
	if err := c.Delete(execution); err != nil {
		return nil, err
	}
	if err := c.Audit("api.database.backup_execution_deleted", apiwrite.M(
		"team_id", c.P.TeamID, "database_uuid", database.UUID(), "backup_uuid", backup.UUID(), "execution_uuid", execution.UUID(), "delete_s3", deleteS3,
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
	copies map[int64][]*apiwrite.Record
}

const liveCopies = "s3_uploaded AND NOT s3_storage_deleted"

// filesOf reads what the deletion needs and commits, because the deletion runs SSH.
func filesOf(c *apiwrite.Call, database *apiwrite.Resource, deleteS3 bool, executions []*apiwrite.Record) (*backupFiles, error) {
	id, err := databaseops.ServerID(c.Unit, database.Record)
	if err != nil {
		return nil, err
	}
	server, err := serverstate.Load(c.Ctx, c.Tx, id)
	if err != nil {
		return nil, err
	}
	files := &backupFiles{c: c, copies: map[int64][]*apiwrite.Record{}}
	if (&serverstate.Env{}).Functional(server) {
		files.server = server
	}
	for _, execution := range executions {
		if !deleteS3 {
			break
		}
		if files.copies[execution.ID()], err = c.List("database_backup_s3_replica", "id", "execution_id=$1 AND "+liveCopies, execution.ID()); err != nil {
			return nil, err
		}
		for _, copy := range files.copies[execution.ID()] {
			other, err := c.Exists("s3_storages WHERE id=$1 AND type<>'s3'", copy.Raw("s3_storage_id"))
			if err != nil {
				return nil, err
			}
			if other {
				return nil, apiwrite.FailMessage(501, "Go cannot delete backup files from SFTP, FTPS and WebDAV storages yet.")
			}
		}
	}
	c.SlowReply(10 * time.Minute)
	return files, c.Commit()
}

// delete removes the files of one execution. mark runs after each deleted copy.
func (f *backupFiles) delete(execution *apiwrite.Record, mark func(*apiwrite.Record) error) error {
	name := execution.Text("filename")
	if f.server != nil && apiwrite.Bool(name) && !apiwrite.Bool(execution.Raw("local_storage_deleted")) {
		if err := backupstorage.DeleteLocal(f.c.Ctx, &live.Deps{Remote: f.c.Remote}, f.server.Server, true, name); err != nil {
			return err
		}
	}
	for _, copy := range f.copies[execution.ID()] {
		if copy.Raw("s3_storage_id") == nil {
			return errors.New("the storage of a copy does not exist")
		}
		if strings.TrimSpace(name) != "" {
			if err := f.deleteObject(f.c.Ctx, f.c.Effects.Writer, apiwrite.Int(copy.Raw("s3_storage_id")), name); err != nil {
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

func (f *backupFiles) deleteObject(ctx context.Context, db *sql.DB, storage int64, name string) error {
	s3, err := outbound.LoadStorage(ctx, db, f.c.Crypt, storage)
	if err != nil {
		return err
	}
	_, err = f.c.HTTP.S3(ctx, s3, "DeleteObject", strings.TrimLeft(name, "/"), nil, nil)
	return err
}

// summarize is refreshS3Summary().
func summarize(c *apiwrite.Call, execution *apiwrite.Record) error {
	copies, err := c.List("database_backup_s3_replica", "id", "execution_id=$1", execution.ID())
	if err != nil || len(copies) == 0 {
		return err
	}
	uploaded, deleted := 0, 0
	for _, copy := range copies {
		if apiwrite.Bool(copy.Raw("s3_uploaded")) {
			uploaded++
			if apiwrite.Bool(copy.Raw("s3_storage_deleted")) {
				deleted++
			}
		}
	}
	if err := execution.Fill(apiwrite.M("s3_uploaded", uploaded == len(copies), "s3_storage_deleted", uploaded > 0 && deleted == uploaded)); err != nil {
		return err
	}
	return errors.Join(c.Save(execution), c.Commit())
}
