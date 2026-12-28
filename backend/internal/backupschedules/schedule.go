// Package backupschedules ports the actions of App\Actions\Database for the backup schedules of a database, which the
// pages share. The caller authorizes first.
package backupschedules

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/databases"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/models"
)

// Schedule is a scheduled_database_backups row with its database.
type Schedule struct {
	*models.ScheduledDatabaseBackup
	Database *apiwrite.Record
	// Team owns the database. HasTeam is false for a database outside an environment.
	Team    int64
	HasTeam bool
	// Server is the server of the database, or 0 without one. The local server has the ID 0, so check HasServer.
	Server    int64
	HasServer bool
}

// Refusal is an exception with a message for the user.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// InvalidStorage is the validation error of the field s3_storage_ids.
type InvalidStorage string

func (e InvalidStorage) Error() string { return string(e) }

// InvalidForm is the validation error of several fields. As a Refusal it is their summary.
type InvalidForm struct{ Errors *apiwrite.Errors }

func (e InvalidForm) Error() string { return summary(e.Errors) }
func (e InvalidForm) Unwrap() error { return Refusal(summary(e.Errors)) }

func (s *Schedule) destinations() Destinations {
	return Destinations{s.RecordKind(), s.ID, s.S3StorageID}
}

// Available is availableS3StorageIds(): the usable storages of the team and the current destinations.
func (s *Schedule) Available(u *apiwrite.Unit) (available []*models.S3Storage, selected []int64, err error) {
	list, err := s.destinations().Selected(u)
	if err != nil {
		return nil, nil, err
	}
	selected = StorageIDs(list)
	if !s.HasTeam {
		return nil, selected, nil
	}
	available, err = models.List[models.S3Storage](u.Ctx, "id", "team_id=$1 AND (is_usable OR id=ANY($2))", s.Team, selected)
	return available, selected, err
}

// Props is DatabaseBackupScheduleForm::props(). timezone is that of the server, status that of the database.
func (s *Schedule) Props(u *apiwrite.Unit, timezone, status string, manage, remove, downloads bool) (inertia.Props, error) {
	available, selected, err := s.Available(u)
	if err != nil {
		return nil, err
	}
	if len(selected) == 0 && len(available) > 0 {
		selected = StorageIDs(available[:1])
	}
	options := []inertia.Props{}
	// The database sorts the names, because its collation is not that of Go.
	sorted, err := models.List[models.S3Storage](u.Ctx, "name", "id=ANY($1)", StorageIDs(available))
	if err != nil {
		return nil, err
	}
	for _, storage := range sorted {
		label := storage.Name
		if !storage.IsUsable {
			label += " (unavailable)"
		}
		options = append(options, inertia.P("value", storage.ID, "label", label))
	}
	return inertia.P(
		"uuid", s.UUID, "enabled", s.Enabled, "frequency", s.Frequency, "timezone", timezone,
		"database_backup_retention_amount_locally", s.DatabaseBackupRetentionAmountLocally,
		"database_backup_retention_days_locally", s.DatabaseBackupRetentionDaysLocally,
		"database_backup_retention_max_storage_locally", decimal(s.DatabaseBackupRetentionMaxStorageLocally),
		"database_backup_retention_amount_s3", s.DatabaseBackupRetentionAmountS3,
		"database_backup_retention_days_s3", s.DatabaseBackupRetentionDaysS3,
		"database_backup_retention_max_storage_s3", decimal(s.DatabaseBackupRetentionMaxStorageS3),
		"save_s3", s.SaveS3, "disable_local_backup", s.DisableLocalBackup,
		"s3_storage_ids", selected, "databases_to_backup", s.DatabasesToBackup, "dump_all", s.DumpAll,
		"timeout", s.Timeout, "missing_backup_notification_days", s.MissingBackupNotificationDays,
		"s3Storages", options, "canManageBackups", manage, "canDelete", remove, "isRunning", strings.HasPrefix(status, "running"), "s3Downloads", downloads,
	), nil
}

func decimal(value any) float64 {
	number, _ := strconv.ParseFloat(strings.TrimSpace(apiwrite.String(value)), 64)
	return number
}

var fields = []string{
	"enabled", "frequency", "database_backup_retention_amount_locally", "database_backup_retention_days_locally", "database_backup_retention_max_storage_locally",
	"database_backup_retention_amount_s3", "database_backup_retention_days_s3", "database_backup_retention_max_storage_s3", "save_s3", "disable_local_backup",
	"s3_storage_ids", "databases_to_backup", "dump_all", "timeout", "missing_backup_notification_days",
}

// Input is DatabaseBackupScheduleForm::input(): the fields of the form with the types of the rules.
func Input(form apiwrite.Input) *apiwrite.Map {
	input := apiwrite.M()
	for _, field := range fields {
		if form.Has(field) {
			input.Set(field, form.Get(field))
		}
	}
	list := []any{}
	switch v := form.Get("s3_storage_ids").(type) {
	case []any:
		list = v
	case *apiwrite.Map:
		for _, key := range v.Keys() {
			list = append(list, v.Get(key))
		}
	}
	input.Set("s3_storage_ids", list)
	for _, field := range []string{"enabled", "save_s3", "disable_local_backup", "dump_all"} {
		input.Set(field, strictBool(form.Get(field)))
	}
	return input
}

// strictBool is filter_var($value, FILTER_VALIDATE_BOOLEAN, FILTER_NULL_ON_FAILURE).
func strictBool(value any) any {
	switch value.(type) {
	case []any, *apiwrite.Map:
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(apiwrite.String(value))) {
	case "1", "true", "on", "yes":
		return true
	case "", "0", "false", "off", "no":
		return false
	}
	return nil
}

// selectable are the submitted storages that the schedule can use. all is false when it cannot use one of them.
func selectable(input *apiwrite.Map, available []int64) (out []int64, all bool) {
	out, all = []int64{}, true
	list, _ := input.Get("s3_storage_ids").([]any)
	for _, value := range list {
		var id int64
		switch v := value.(type) {
		case int64:
			id = v
		case string:
			parsed, err := strconv.ParseInt(v, 10, 64)
			if err != nil || strings.Trim(v, "0123456789") != "" {
				all = false
				continue
			}
			id = parsed
		default:
			all = false
			continue
		}
		if !slices.Contains(available, id) {
			all = false
		} else if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, all
}

// SwitchStorage changes the form as BackupEdit::toggleS3() does: S3 on or off, with the other fields.
func (s *Schedule) SwitchStorage(u *apiwrite.Unit, input *apiwrite.Map) error {
	available, _, err := s.Available(u)
	if err != nil {
		return err
	}
	on := !apiwrite.Bool(input.Get("save_s3"))
	if storages, _ := selectable(input, StorageIDs(available)); on && len(storages) == 0 {
		return Refusal("Select a usable S3 storage before enabling S3 backups.")
	}
	input.Set("save_s3", on)
	input.Set("disable_local_backup", on && apiwrite.Bool(input.Get("disable_local_backup")))
	return nil
}

var rules = []apiwrite.FieldRules{
	apiwrite.F("enabled", "required|boolean"), apiwrite.F("frequency", "required|string"),
	apiwrite.F("database_backup_retention_amount_locally", "required|integer|min:0"), apiwrite.F("database_backup_retention_days_locally", "required|integer|min:0"),
	apiwrite.F("database_backup_retention_max_storage_locally", "required|numeric|min:0"),
	apiwrite.F("database_backup_retention_amount_s3", "required|integer|min:0"), apiwrite.F("database_backup_retention_days_s3", "required|integer|min:0"),
	apiwrite.F("database_backup_retention_max_storage_s3", "required|numeric|min:0"),
	apiwrite.F("save_s3", "required|boolean"), apiwrite.F("disable_local_backup", "required|boolean"), apiwrite.F("s3_storage_ids", "array"),
	apiwrite.F("databases_to_backup", "nullable|string"), apiwrite.F("dump_all", "required|boolean"), apiwrite.F("timeout", "required|integer|min:60|max:36000"),
	apiwrite.F("missing_backup_notification_days", "required|integer|min:0|max:365"),
}

// summary is ValidationException::getMessage().
func summary(errs *apiwrite.Errors) string {
	count := 0
	errs.All(func(string, string) { count++ })
	switch count {
	case 1:
		return errs.First()
	case 2:
		return errs.First() + " (and 1 more error)"
	}
	return errs.First() + " (and " + strconv.Itoa(count-1) + " more errors)"
}

// Save is SaveDatabaseBackupSchedule: it gives the names of the changed fields. teamWide tells whether the user can write
// in the whole team, which a new storage needs. After an error the schedule has its stored values.
func (s *Schedule) Save(u *apiwrite.Unit, input *apiwrite.Map, teamWide func() (bool, error)) (changed []string, err error) {
	changed, err = s.save(u, input, teamWide)
	if err != nil {
		err = errors.Join(err, models.Refresh(u.Ctx, s.ScheduledDatabaseBackup))
	}
	return changed, err
}

func (s *Schedule) save(u *apiwrite.Unit, input *apiwrite.Map, teamWide func() (bool, error)) ([]string, error) {
	if names, ok := input.Get("databases_to_backup").(string); ok && strings.TrimSpace(names) != "" {
		if err := databases.CheckDatabaseNames(names); err != nil {
			return nil, Refusal(err.Error())
		}
	}
	available, _, err := s.Available(u)
	if err != nil {
		return nil, err
	}
	toS3, noLocal := apiwrite.Bool(input.Get("save_s3")), apiwrite.Bool(input.Get("disable_local_backup"))
	storages, all := selectable(input, StorageIDs(available))
	if len(available) == 0 {
		toS3 = false
	} else if toS3 && len(storages) == 0 {
		return nil, InvalidStorage("Select at least one usable S3 storage.")
	} else if toS3 && !all {
		return nil, InvalidStorage(UnusableStorage)
	}
	noLocal = noLocal && toS3
	if frequency, ok := input.Get("frequency").(string); ok && !apiwrite.ValidateCron(frequency) {
		return nil, Refusal("Invalid Cron / Human expression")
	}
	form := apiwrite.M()
	for _, key := range input.Keys() {
		form.Set(key, input.Get(key))
	}
	form.Set("save_s3", toS3)
	form.Set("disable_local_backup", noLocal)
	form.Set("s3_storage_ids", []any{})
	if errs := (apiwrite.Input{Map: form}).Validate(nil, rules...); errs.Any() {
		return nil, InvalidForm{errs}
	}

	values := apiwrite.M("enabled", apiwrite.Bool(form.Get("enabled")), "frequency", form.Get("frequency"))
	for _, place := range []string{"locally", "s3"} {
		for _, kind := range []string{"amount", "days"} {
			field := "database_backup_retention_" + kind + "_" + place
			values.Set(field, apiwrite.Int(form.Get(field)))
		}
		field := "database_backup_retention_max_storage_" + place
		values.Set(field, decimal(form.Get(field)))
	}
	values.Set("save_s3", toS3)
	values.Set("disable_local_backup", noLocal)
	values.Set("databases_to_backup", form.Get("databases_to_backup"))
	values.Set("dump_all", apiwrite.Bool(form.Get("dump_all")))
	values.Set("timeout", apiwrite.Int(form.Get("timeout")))
	values.Set("missing_backup_notification_days", apiwrite.Int(form.Get("missing_backup_notification_days")))

	destinations := s.destinations()
	stored, err := destinations.Stored(u)
	if err != nil {
		return nil, err
	}
	if destinations.NeedTeam(stored, storages, toS3 && !s.SaveS3) {
		allowed, err := teamWide()
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, Refusal("You need write access on the whole team to add an S3 storage to this backup.")
		}
	}
	changed, err := update(u, s.ScheduledDatabaseBackup, values)
	if err != nil {
		return nil, err
	}
	primary, err := destinations.sync(u, stored, storages)
	if err != nil {
		return nil, err
	}
	if err := models.Update(u.Ctx, s.ScheduledDatabaseBackup, primary); err != nil {
		return nil, err
	}
	sorted := slices.Clone(storages)
	slices.Sort(sorted)
	if !slices.Equal(stored, sorted) {
		changed = append(changed, "s3_storages")
	}
	return changed, nil
}

// update saves the values, and gives the names of the changed fields.
func update[T models.Model](u *apiwrite.Unit, row *T, values *apiwrite.Map) ([]string, error) {
	rec, err := models.Record(u.Ctx, row)
	if err != nil {
		return nil, err
	}
	if err := rec.Fill(values); err != nil {
		return nil, err
	}
	changed := rec.ChangedFields()
	return changed, u.Save(rec)
}

// AuditContext has the fields of every audit event of a schedule.
func (s *Schedule) AuditContext(more ...any) *apiwrite.Map {
	var team any
	if s.HasTeam {
		team = s.Team
	}
	return apiwrite.M(append([]any{"team_id", team, "database_uuid", s.Database.UUID(), "database_name", s.Database.Get("name"), "backup_uuid", s.UUID}, more...)...)
}

// Toggle is ToggleDatabaseBackupSchedule: it gives the new state.
func (s *Schedule) Toggle(u *apiwrite.Unit) (bool, error) {
	enabled := !s.Enabled
	changed, err := update(u, s.ScheduledDatabaseBackup, apiwrite.M("enabled", enabled))
	if err != nil {
		return false, err
	}
	return enabled, u.Audit("ui.database.backup_schedule_updated", s.AuditContext("changed_fields", changed))
}

// Start queues a backup now. The job skips a database that does not run, so Start gives false for it. status is that of the
// database. The instance database, with the ID 0, always counts as running.
func Start(u *apiwrite.Unit, database *apiwrite.Record, status string, schedule int64) bool {
	if database.ID() != 0 && !strings.HasPrefix(status, "running") {
		return false
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\DatabaseBackupJob`, Args: handoff.Args{"backup": handoff.Model("ScheduledDatabaseBackup", schedule)}})
	return true
}

// Queue is QueueDatabaseBackup.
func (s *Schedule) Queue(u *apiwrite.Unit, status string) error {
	if !Start(u, s.Database, status, s.ID) {
		return Refusal("The database must be running to start a backup.")
	}
	return u.Audit("ui.database.backup_started", s.AuditContext())
}

// Create is CreateDatabaseBackupSchedule for a standalone database or a service database of the type Odoo or another one.
func Create(u *apiwrite.Unit, database *apiwrite.Record, team int64, frequency string, odoo bool) (*Schedule, error) {
	values := apiwrite.M("enabled", true, "frequency", frequency, "save_s3", false, "s3_storage_id", nil, "database_id", database.ID(), "database_type", database.Model.Class, "team_id", team)
	if database.Model.Type != "service_database" {
		if _, column := databases.BackupColumn(database); column != "" {
			values.Set("databases_to_backup", database.Get(column))
		}
	} else if odoo {
		values.Set("dump_all", true)
	}
	backup, err := models.Create[models.ScheduledDatabaseBackup](u.Ctx, values)
	if err != nil {
		return nil, err
	}
	s := &Schedule{ScheduledDatabaseBackup: backup, Database: database, Team: team, HasTeam: true}
	return s, u.Audit("ui.database.backup_schedule_created", s.AuditContext("frequency", s.Frequency, "save_s3", s.SaveS3))
}

const liveCopy = "EXISTS(SELECT 1 FROM database_backup_s3_replicas r WHERE r.execution_id=scheduled_database_backup_executions.id AND " + backupstorage.LiveCopy + ")"

// Clean is CleanupDatabaseExecutionHistory: it deletes the failed executions of a database.
func Clean(u *apiwrite.Unit, database *apiwrite.Record) error {
	_, err := models.DeleteWhere[models.ScheduledDatabaseBackupExecution](u.Ctx, "status='failed' AND "+Executions, database.Model.Class, database.ID())
	return err
}

// CleanDeleted deletes the executions without a local file or a copy, and gives their number.
func CleanDeleted(u *apiwrite.Unit, database *apiwrite.Record) (int64, error) {
	return models.DeleteWhere[models.ScheduledDatabaseBackupExecution](u.Ctx, "local_storage_deleted AND NOT "+liveCopy+" AND "+Executions, database.Model.Class, database.ID())
}

// Executions is the condition for the executions of all schedules of a database: $1 is its class, $2 its ID.
const Executions = "scheduled_database_backup_id IN (SELECT id FROM scheduled_database_backups WHERE database_type=$1 AND database_id=$2)"

// Files deletes the files of backups. Its functions run commands on a server, so call them outside a transaction.
type Files struct {
	Deps *live.Deps
	// Server is nil when it is unavailable.
	Server *remote.Server
	// KeepLocal leaves the file of an execution on the server.
	KeepLocal bool
	// Cache has the lock of a running volume backup.
	Cache remote.Cache
}

// DeleteExecution is DeleteDatabaseBackupExecution.
func (f *Files) DeleteExecution(ctx context.Context, execution int64, copies bool) error {
	row, err := models.FirstOrFail[models.ScheduledDatabaseBackupExecution](f.Deps.Write.Context(ctx), "", "id=$1", execution)
	if err != nil {
		return err
	}
	if name := phpvalue.OrEmpty(row.Filename); apiwrite.Bool(name) && !row.LocalStorageDeleted && !f.KeepLocal {
		if f.Server == nil {
			return Refusal("The backup server is unavailable.")
		}
		if err := backupstorage.DeleteLocal(ctx, f.Deps, f.Server, true, name); err != nil {
			return err
		}
	}
	if copies {
		if err := backupstorage.Database.DeleteCopies(ctx, f.Deps, execution); err != nil {
			return err
		}
	}
	return remove[models.ScheduledDatabaseBackupExecution](ctx, f.Deps, execution)
}

// DeleteSchedule is DeleteScheduledDatabaseBackup.
func (f *Files) DeleteSchedule(ctx context.Context, schedule int64, local, copies bool) error {
	if local {
		names, err := models.Pluck[models.ScheduledDatabaseBackupExecution, string](f.Deps.Write.Context(ctx), "filename", "created_at DESC,id", "scheduled_database_backup_id=$1 AND NOT local_storage_deleted AND coalesce(filename,'') NOT IN ('','0')", schedule)
		if err != nil {
			return err
		}
		if len(names) > 0 {
			if f.Server == nil {
				return Refusal("The server is unavailable, so local backup files cannot be deleted.")
			}
			if err := backupstorage.DeleteLocal(ctx, f.Deps, f.Server, true, names...); err != nil {
				return err
			}
		}
	}
	if copies {
		list, err := models.Pluck[models.ScheduledDatabaseBackupExecution, int64](f.Deps.Write.Context(ctx), "id", "created_at DESC,id", "scheduled_database_backup_id=$1 AND "+liveCopy, schedule)
		if err != nil {
			return err
		}
		for _, id := range list {
			if err := backupstorage.Database.DeleteCopies(ctx, f.Deps, id); err != nil {
				return err
			}
		}
	}
	return remove[models.ScheduledDatabaseBackup](ctx, f.Deps, schedule)
}

func remove[T models.Model](ctx context.Context, d *live.Deps, id int64) error {
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		row, err := models.Lock[T](u.Ctx, id)
		if err != nil || row == nil {
			return err
		}
		return models.Delete(u.Ctx, row)
	})
}
