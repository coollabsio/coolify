// Package backupschedules ports the actions of App\Actions\Database for the backup schedules of a database, which the
// pages share. The caller authorizes first.
package backupschedules

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/apiwritedatabases"
	"app/internal/backupstorage"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/live"
	"app/internal/remote"
)

// Schedule is a scheduled_database_backups row with its database.
type Schedule struct {
	*apiwrite.Record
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

// Selected is selectedS3Storages(): the destinations by name, the primary one first.
func Selected(u *apiwrite.Unit, backup *apiwrite.Record) ([]*apiwrite.Record, error) {
	primary := apiwrite.Int(backup.Raw("s3_storage_id"))
	list, err := u.List("s3_storage", "name,id", "id IN (SELECT s3_storage_id FROM "+backup.Model.Type+"_s3_storage WHERE "+backup.Model.Type+"_id=$1)", backup.ID())
	if err == nil && len(list) == 0 {
		return u.List("s3_storage", "id", "id=$1", primary)
	}
	slices.SortStableFunc(list, func(a, b *apiwrite.Record) int {
		rank := func(r *apiwrite.Record) int {
			if r.ID() == primary {
				return 0
			}
			return 1
		}
		return rank(a) - rank(b)
	})
	return list, err
}

func ids(list []*apiwrite.Record) []int64 {
	out := []int64{}
	for _, record := range list {
		out = append(out, record.ID())
	}
	return out
}

// Available is availableS3StorageIds(): the usable storages of the team and the current destinations.
func (s *Schedule) Available(u *apiwrite.Unit) (available []*apiwrite.Record, selected []int64, err error) {
	list, err := Selected(u, s.Record)
	if err != nil {
		return nil, nil, err
	}
	selected = ids(list)
	if !s.HasTeam {
		return nil, selected, nil
	}
	available, err = u.List("s3_storage", "id", "team_id=$1 AND (is_usable OR id=ANY($2))", s.Team, selected)
	return available, selected, err
}

// Props is DatabaseBackupScheduleForm::props(). timezone is that of the server, status that of the database.
func (s *Schedule) Props(u *apiwrite.Unit, timezone, status string, manage, remove, downloads bool) (inertia.Props, error) {
	available, selected, err := s.Available(u)
	if err != nil {
		return nil, err
	}
	if len(selected) == 0 && len(available) > 0 {
		selected = ids(available[:1])
	}
	options := []inertia.Props{}
	// The database sorts the names, because its collation is not that of Go.
	sorted, err := u.List("s3_storage", "name", "id=ANY($1)", ids(available))
	if err != nil {
		return nil, err
	}
	for _, storage := range sorted {
		label := storage.Text("name")
		if !apiwrite.Bool(storage.Raw("is_usable")) {
			label += " (unavailable)"
		}
		options = append(options, inertia.P("value", storage.ID(), "label", label))
	}
	whole := func(field string) int64 { return apiwrite.Int(s.Raw(field)) }
	return inertia.P(
		"uuid", s.UUID(), "enabled", apiwrite.Bool(s.Raw("enabled")), "frequency", s.Text("frequency"), "timezone", timezone,
		"database_backup_retention_amount_locally", whole("database_backup_retention_amount_locally"),
		"database_backup_retention_days_locally", whole("database_backup_retention_days_locally"),
		"database_backup_retention_max_storage_locally", decimal(s.Raw("database_backup_retention_max_storage_locally")),
		"database_backup_retention_amount_s3", whole("database_backup_retention_amount_s3"),
		"database_backup_retention_days_s3", whole("database_backup_retention_days_s3"),
		"database_backup_retention_max_storage_s3", decimal(s.Raw("database_backup_retention_max_storage_s3")),
		"save_s3", apiwrite.Bool(s.Raw("save_s3")), "disable_local_backup", apiwrite.Bool(s.Raw("disable_local_backup")),
		"s3_storage_ids", selected, "databases_to_backup", s.Get("databases_to_backup"), "dump_all", apiwrite.Bool(s.Raw("dump_all")),
		"timeout", whole("timeout"), "missing_backup_notification_days", whole("missing_backup_notification_days"),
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

// selectable are the submitted storages that the schedule can use.
func selectable(input *apiwrite.Map, available []int64) []int64 {
	out := []int64{}
	list, _ := input.Get("s3_storage_ids").([]any)
	for _, value := range list {
		var id int64
		switch v := value.(type) {
		case int64:
			id = v
		case string:
			parsed, err := strconv.ParseInt(v, 10, 64)
			if err != nil || strings.Trim(v, "0123456789") != "" {
				continue
			}
			id = parsed
		default:
			continue
		}
		if slices.Contains(available, id) && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// SwitchStorage changes the form as BackupEdit::toggleS3() does: S3 on or off, with the other fields.
func (s *Schedule) SwitchStorage(u *apiwrite.Unit, input *apiwrite.Map) error {
	available, _, err := s.Available(u)
	if err != nil {
		return err
	}
	on := !apiwrite.Bool(input.Get("save_s3"))
	if on && len(selectable(input, ids(available))) == 0 {
		return Refusal("Select a usable S3 storage before enabling S3 backups.")
	}
	input.Set("save_s3", on)
	input.Set("disable_local_backup", on && apiwrite.Bool(input.Get("disable_local_backup")))
	return nil
}

var rules = []apiwrite.FieldRules{
	apiwrite.F("enabled", "required|boolean"), apiwrite.F("frequency", "required|string"),
	apiwrite.F("database_backup_retention_amount_locally", "required|integer"), apiwrite.F("database_backup_retention_days_locally", "required|integer"),
	apiwrite.F("database_backup_retention_max_storage_locally", "required|numeric|min:0"),
	apiwrite.F("database_backup_retention_amount_s3", "required|integer"), apiwrite.F("database_backup_retention_days_s3", "required|integer"),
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
// in the whole team, which a new storage needs. After an error the record has its stored values.
func (s *Schedule) Save(u *apiwrite.Unit, input *apiwrite.Map, teamWide func() (bool, error)) (changed []string, err error) {
	changed, err = s.save(u, input, teamWide)
	if err != nil {
		err = errors.Join(err, u.Refresh(s.Record))
	}
	return changed, err
}

func (s *Schedule) save(u *apiwrite.Unit, input *apiwrite.Map, teamWide func() (bool, error)) ([]string, error) {
	if names, ok := input.Get("databases_to_backup").(string); ok && strings.TrimSpace(names) != "" {
		if err := apiwritedatabases.CheckDatabaseNames(names); err != nil {
			return nil, Refusal(err.Error())
		}
	}
	available, _, err := s.Available(u)
	if err != nil {
		return nil, err
	}
	toS3, noLocal := apiwrite.Bool(input.Get("save_s3")), apiwrite.Bool(input.Get("disable_local_backup"))
	storages := selectable(input, ids(available))
	if len(available) == 0 {
		toS3 = false
	} else if toS3 && len(storages) == 0 {
		return nil, InvalidStorage("Select at least one usable S3 storage.")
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

	stored, err := pivot(u, s.Record)
	if err != nil {
		return nil, err
	}
	known := append(slices.Clone(stored), apiwrite.Int(s.Raw("s3_storage_id")))
	if toS3 && !apiwrite.Bool(s.Raw("save_s3")) {
		known = nil
	}
	if slices.ContainsFunc(storages, func(id int64) bool { return !slices.Contains(known, id) }) {
		allowed, err := teamWide()
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, Refusal("You need write access on the whole team to add an S3 storage to this backup.")
		}
	}
	for _, key := range values.Keys() {
		if err := s.Set(key, values.Get(key)); err != nil {
			return nil, err
		}
	}
	changed := s.ChangedFields()
	if err := u.Save(s.Record); err != nil {
		return nil, err
	}
	if err := sync(u, s.Record, stored, storages); err != nil {
		return nil, err
	}
	sorted := slices.Clone(storages)
	slices.Sort(sorted)
	if !slices.Equal(stored, sorted) {
		changed = append(changed, "s3_storages")
	}
	return changed, nil
}

// pivot are the stored destinations by ID.
func pivot(u *apiwrite.Unit, backup *apiwrite.Record) ([]int64, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, "SELECT s3_storage_id FROM "+backup.Model.Type+"_s3_storage WHERE "+backup.Model.Type+"_id=$1 ORDER BY s3_storage_id", backup.ID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		list = append(list, id)
	}
	return list, rows.Err()
}

// sync is syncS3Storages(). The primary destination stays the primary one while it is selected.
func sync(u *apiwrite.Unit, backup *apiwrite.Record, stored, storages []int64) error {
	kind := backup.Model.Type
	if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM "+kind+"_s3_storage WHERE "+kind+"_id=$1 AND NOT s3_storage_id=ANY($2)", backup.ID(), storages); err != nil {
		return err
	}
	for _, id := range storages {
		if slices.Contains(stored, id) {
			continue
		}
		if _, err := u.Tx.ExecContext(u.Ctx, "INSERT INTO "+kind+"_s3_storage ("+kind+"_id,s3_storage_id,created_at,updated_at) VALUES ($1,$2,$3,$3)",
			backup.ID(), id, u.Now().UTC().Format(time.DateTime)); err != nil {
			return err
		}
	}
	if primary := backup.Raw("s3_storage_id"); primary == nil || !slices.Contains(storages, apiwrite.Int(primary)) {
		var next any
		if len(storages) > 0 {
			next = storages[0]
		}
		if err := backup.Set("s3_storage_id", next); err != nil {
			return err
		}
	}
	return u.Save(backup)
}

// AuditContext has the fields of every audit event of a schedule.
func (s *Schedule) AuditContext(more ...any) *apiwrite.Map {
	var team any
	if s.HasTeam {
		team = s.Team
	}
	return apiwrite.M(append([]any{"team_id", team, "database_uuid", s.Database.UUID(), "database_name", s.Database.Get("name"), "backup_uuid", s.UUID()}, more...)...)
}

// Toggle is ToggleDatabaseBackupSchedule: it gives the new state.
func (s *Schedule) Toggle(u *apiwrite.Unit) (bool, error) {
	enabled := !apiwrite.Bool(s.Raw("enabled"))
	if err := s.Set("enabled", enabled); err != nil {
		return false, err
	}
	changed := s.ChangedFields()
	if err := u.Save(s.Record); err != nil {
		return false, err
	}
	return enabled, u.Audit("ui.database.backup_schedule_updated", s.AuditContext("changed_fields", changed))
}

// Queue is QueueDatabaseBackup. status is that of the database. The instance database always counts as running.
func (s *Schedule) Queue(u *apiwrite.Unit, status string) error {
	if s.Database.ID() != 0 && !strings.HasPrefix(status, "running") {
		return Refusal("The database must be running to start a backup.")
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\DatabaseBackupJob`, Args: handoff.Args{"backup": handoff.Model("ScheduledDatabaseBackup", s.ID())}})
	return u.Audit("ui.database.backup_started", s.AuditContext())
}

// Create is CreateDatabaseBackupSchedule for a standalone database or a service database of the type Odoo or another one.
func Create(u *apiwrite.Unit, database *apiwrite.Record, team int64, frequency string, odoo bool) (*Schedule, error) {
	values := apiwrite.M("enabled", true, "frequency", frequency, "save_s3", false, "s3_storage_id", nil, "database_id", database.ID(), "database_type", database.Model.Class, "team_id", team)
	if database.Model.Type != "service_database" {
		if _, column := apiwritedatabases.BackupColumn(database); column != "" {
			values.Set("databases_to_backup", database.Get(column))
		}
	} else if odoo {
		values.Set("dump_all", true)
	}
	backup, err := u.Create("scheduled_database_backup", values)
	if err != nil {
		return nil, err
	}
	s := &Schedule{Record: backup, Database: database, Team: team, HasTeam: true}
	return s, u.Audit("ui.database.backup_schedule_created", s.AuditContext("frequency", backup.Get("frequency"), "save_s3", apiwrite.Bool(backup.Get("save_s3"))))
}

const liveCopy = "EXISTS(SELECT 1 FROM database_backup_s3_replicas r WHERE r.execution_id=scheduled_database_backup_executions.id AND " + backupstorage.LiveCopy + ")"

// Clean is CleanupDatabaseExecutionHistory: it deletes the failed executions of a database.
func Clean(u *apiwrite.Unit, database *apiwrite.Record) error {
	_, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM scheduled_database_backup_executions WHERE status='failed' AND "+Executions, database.Model.Class, database.ID())
	return err
}

// CleanDeleted deletes the executions without a local file or a copy, and gives their number.
func CleanDeleted(u *apiwrite.Unit, database *apiwrite.Record) (int64, error) {
	result, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM scheduled_database_backup_executions WHERE local_storage_deleted AND NOT "+liveCopy+" AND "+Executions, database.Model.Class, database.ID())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// Executions is the condition for the executions of all schedules of a database: $1 is its class, $2 its ID.
const Executions = "scheduled_database_backup_id IN (SELECT id FROM scheduled_database_backups WHERE database_type=$1 AND database_id=$2)"

// Files deletes the files of backups. Its functions run commands on a server, so call them outside a transaction.
type Files struct {
	Deps *live.Deps
	// Server is nil when it is unavailable.
	Server *remote.Server
	// Cache has the lock of a running volume backup.
	Cache remote.Cache
}

// DeleteExecution is DeleteDatabaseBackupExecution.
func (f *Files) DeleteExecution(ctx context.Context, execution int64, copies bool) error {
	var name sql.NullString
	var gone sql.NullBool
	if err := f.Deps.DB.QueryRowContext(ctx, "SELECT filename,local_storage_deleted FROM scheduled_database_backup_executions WHERE id=$1", execution).Scan(&name, &gone); err != nil {
		return err
	}
	if apiwrite.Bool(name.String) && !gone.Bool {
		if f.Server == nil {
			return Refusal("The backup server is unavailable.")
		}
		if err := backupstorage.DeleteLocal(ctx, f.Deps, f.Server, true, name.String); err != nil {
			return err
		}
	}
	if copies {
		if err := backupstorage.Database.DeleteCopies(ctx, f.Deps, execution); err != nil {
			return err
		}
	}
	return f.remove(ctx, "scheduled_database_backup_execution", execution)
}

// DeleteSchedule is DeleteScheduledDatabaseBackup.
func (f *Files) DeleteSchedule(ctx context.Context, schedule int64, local, copies bool) error {
	if local {
		names, err := texts(ctx, f.Deps.DB, "SELECT filename FROM scheduled_database_backup_executions WHERE scheduled_database_backup_id=$1 AND NOT local_storage_deleted AND coalesce(filename,'') NOT IN ('','0') ORDER BY created_at DESC,id", schedule)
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
		list, err := texts(ctx, f.Deps.DB, "SELECT id::text FROM scheduled_database_backup_executions WHERE scheduled_database_backup_id=$1 AND "+liveCopy+" ORDER BY created_at DESC,id", schedule)
		if err != nil {
			return err
		}
		for _, id := range list {
			if err := backupstorage.Database.DeleteCopies(ctx, f.Deps, apiwrite.Int(id)); err != nil {
				return err
			}
		}
	}
	return f.remove(ctx, "scheduled_database_backup", schedule)
}

func (f *Files) remove(ctx context.Context, kind string, id int64) error {
	return f.Deps.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		record, err := u.Load(kind, "id=$1", id)
		if err != nil || record == nil {
			return err
		}
		return u.Delete(record)
	})
}

func texts(ctx context.Context, db *sql.DB, query string, args ...any) (list []string, err error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return nil, err
		}
		list = append(list, text)
	}
	return list, rows.Err()
}
