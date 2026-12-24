package backupschedules

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/backupstorage"
	"app/internal/handoff"
	"app/internal/inertia"
)

// Volume is a scheduled_volume_backups row with its target, which is a volume or a directory of Resource. Resource is an
// application or a service.
type Volume struct {
	*apiwrite.Record
	Target   *apiwrite.Record
	Resource *apiwrite.Record
	Team     int64
}

// Parts are the owners of the volumes of a resource: the parts of a service, or the application itself. $1 is the class of the
// resource and $2 its ID.
const Parts = `SELECT $1::text kind,$2::bigint id WHERE $1::text<>'App\Models\Service'
 UNION ALL SELECT 'App\Models\ServiceApplication',id FROM service_applications WHERE $1::text='App\Models\Service' AND service_id=$2 AND deleted_at IS NULL
 UNION ALL SELECT 'App\Models\ServiceDatabase',id FROM service_databases WHERE $1::text='App\Models\Service' AND service_id=$2 AND deleted_at IS NULL`

// OfResource is scopeForApplication() and scopeForService(): the condition for the volume schedules of a resource.
const OfResource = `(backupable_type,backupable_id) IN (
 SELECT 'App\Models\LocalPersistentVolume',v.id FROM local_persistent_volumes v JOIN (` + Parts + `) o ON v.resource_type=o.kind AND v.resource_id=o.id
 UNION ALL SELECT 'App\Models\LocalFileVolume',f.id FROM local_file_volumes f JOIN (` + Parts + `) o ON f.resource_type=o.kind AND f.resource_id=o.id WHERE f.is_directory AND NOT f.is_host_file)`

// Volumes lists the volume schedules of a resource, the newest first.
func Volumes(u *apiwrite.Unit, resource *apiwrite.Record, team int64) ([]*Volume, error) {
	return volumes(u, resource, team, OfResource)
}

// FindVolume finds a schedule of the resource, or nil.
func FindVolume(u *apiwrite.Unit, resource *apiwrite.Record, team int64, uuid string) (*Volume, error) {
	list, err := volumes(u, resource, team, OfResource+" AND uuid=$3", uuid)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

func volumes(u *apiwrite.Unit, resource *apiwrite.Record, team int64, where string, args ...any) ([]*Volume, error) {
	backups, err := u.List("scheduled_volume_backup", "created_at DESC,id", where, append([]any{resource.Model.Class, resource.ID()}, args...)...)
	if err != nil {
		return nil, err
	}
	var list []*Volume
	for _, backup := range backups {
		kind := "local_persistent_volume"
		if backup.Raw("backupable_type") == apiwrite.ModelOf("local_file_volume").Class {
			kind = "local_file_volume"
		}
		target, err := first(u, kind, "id=$1", backup.Raw("backupable_id"))
		if err != nil {
			return nil, err
		}
		if target == nil {
			continue
		}
		list = append(list, &Volume{Record: backup, Target: target, Resource: resource, Team: team})
	}
	return list, nil
}

func first(u *apiwrite.Unit, kind, where string, args ...any) (*apiwrite.Record, error) {
	list, err := u.List(kind, "id", where, args...)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

func isDirectory(target *apiwrite.Record) bool { return target.Model.Type == "local_file_volume" }

// TargetType is $backup->targetType().
func (v *Volume) TargetType() string {
	if isDirectory(v.Target) {
		return "Directory"
	}
	return "Volume"
}

// TargetName is $backup->targetName().
func (v *Volume) TargetName() string {
	if isDirectory(v.Target) {
		return v.Target.Text("fs_path")
	}
	return v.Target.Text("name")
}

// selectable is selectableS3Storages(): the usable storages of the team and the current destinations, by name.
func (v *Volume) selectable(u *apiwrite.Unit) (available []*apiwrite.Record, selected []int64, err error) {
	list, err := Selected(u, v.Record)
	if err != nil {
		return nil, nil, err
	}
	selected = ids(list)
	available, err = u.List("s3_storage", "name", "team_id=$1 AND (is_usable OR id=ANY($2))", v.Team, selected)
	return available, selected, err
}

// Settings is VolumeBackupRows::settings(). timezone is that of the server.
func (v *Volume) Settings(u *apiwrite.Unit, timezone string) (inertia.Props, error) {
	available, selected, err := v.selectable(u)
	if err != nil {
		return nil, err
	}
	if len(selected) == 0 && len(available) > 0 {
		selected = ids(available[:1])
	}
	options := []inertia.Props{}
	for _, storage := range available {
		label := storage.Text("name")
		if !apiwrite.Bool(storage.Raw("is_usable")) {
			label += " (unavailable)"
		}
		options = append(options, inertia.P("value", storage.ID(), "label", label))
	}
	fields := inertia.P("frequency", v.Text("frequency"), "enabled", apiwrite.Bool(v.Raw("enabled")), "saveToS3", apiwrite.Bool(v.Raw("save_s3")),
		"disableLocalBackup", apiwrite.Bool(v.Raw("disable_local_backup")), "stopDuringBackup", apiwrite.Bool(v.Raw("stop_during_backup")), "s3StorageIds", selected)
	for _, place := range []string{"locally", "s3"} {
		suffix := "Locally"
		if place == "s3" {
			suffix = "S3"
		}
		fields = append(fields, inertia.P("retentionAmount"+suffix, apiwrite.Int(v.Raw("retention_amount_"+place)), "retentionDays"+suffix, apiwrite.Int(v.Raw("retention_days_"+place)),
			"retentionMaxStorage"+suffix, decimal(v.Raw("retention_max_storage_"+place)))...)
	}
	return inertia.P("uuid", v.UUID(), "targetType", v.TargetType(), "targetName", v.TargetName(), "timezone", timezone, "s3Storages", options,
		"fields", append(fields, inertia.P("timeout", apiwrite.Int(v.Raw("timeout")), "missingBackupNotificationDays", apiwrite.Int(v.Raw("missing_backup_notification_days")))...)), nil
}

// VolumeRules is SaveVolumeBackupSchedule::RULES.
var VolumeRules = []apiwrite.FieldRules{
	apiwrite.F("frequency", "required|string"), apiwrite.F("enabled", "required|boolean"), apiwrite.F("saveToS3", "required|boolean"),
	apiwrite.F("disableLocalBackup", "required|boolean"), apiwrite.F("stopDuringBackup", "required|boolean"), apiwrite.F("s3StorageIds", "array"),
	apiwrite.F("retentionAmountLocally", "required|integer|min:0|max:10000"), apiwrite.F("retentionDaysLocally", "required|integer|min:0"),
	apiwrite.F("retentionMaxStorageLocally", "required|numeric|min:0"),
	apiwrite.F("retentionAmountS3", "required|integer|min:0|max:10000"), apiwrite.F("retentionDaysS3", "required|integer|min:0"),
	apiwrite.F("retentionMaxStorageS3", "required|numeric|min:0"),
	apiwrite.F("timeout", "required|integer|min:60|max:36000"), apiwrite.F("missingBackupNotificationDays", "required|integer|min:0|max:365"),
}

// VolumeSettings are the settings of a form that follows VolumeRules.
type VolumeSettings struct {
	Form     apiwrite.Input
	ToS3     bool
	NoLocal  bool
	storages []int64
}

// InvalidField is a validation error of one field.
type InvalidField struct{ Field, Message string }

func (e InvalidField) Error() string { return e.Message }

// Storages is selectedS3StorageIds(): the submitted storages that the schedule can use.
func (v *Volume) Storages(u *apiwrite.Unit, form apiwrite.Input) ([]int64, error) {
	available, _, err := v.selectable(u)
	if err != nil {
		return nil, err
	}
	usable, out := ids(available), []int64{}
	for _, value := range formList(form, "s3StorageIds") {
		if id := apiwrite.Int(value); slices.Contains(usable, id) && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

func formList(form apiwrite.Input, field string) (list []any) {
	switch value := form.Get(field).(type) {
	case []any:
		return value
	case *apiwrite.Map:
		for _, key := range value.Keys() {
			list = append(list, value.Get(key))
		}
	}
	return list
}

// Check is validationError(): the checks after the rules.
func (v *Volume) Check(u *apiwrite.Unit, s *VolumeSettings) (err error) {
	if !apiwrite.ValidateCron(s.Form.Text("frequency")) {
		return InvalidField{"frequency", "The frequency must be a valid cron or human expression."}
	}
	if s.storages, err = v.Storages(u, s.Form); err != nil {
		return err
	}
	if s.ToS3 && len(s.storages) == 0 {
		return InvalidField{"s3StorageIds", "Select at least one usable S3 storage owned by your team."}
	}
	return nil
}

// ErrTeamCredentials is the answer of the policy useTeamCredentials.
var ErrTeamCredentials = errors.New("You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages.")

// Save is SaveVolumeBackupSchedule for settings after Check. teamWide tells whether the user can use the credentials of the team,
// which a new storage needs.
func (v *Volume) Save(u *apiwrite.Unit, s *VolumeSettings, teamWide bool) error {
	stored, err := pivot(u, v.Record)
	if err != nil {
		return err
	}
	known := append(slices.Clone(stored), apiwrite.Int(v.Raw("s3_storage_id")))
	if s.ToS3 && !apiwrite.Bool(v.Raw("save_s3")) {
		known = nil
	}
	if !teamWide && slices.ContainsFunc(s.storages, func(id int64) bool { return !slices.Contains(known, id) }) {
		return ErrTeamCredentials
	}
	values := apiwrite.M("team_id", v.Team, "frequency", s.Form.Get("frequency"), "save_s3", s.ToS3, "disable_local_backup", s.NoLocal,
		"stop_during_backup", s.Form.Boolean("stopDuringBackup", false), "timeout", apiwrite.Int(s.Form.Get("timeout")),
		"missing_backup_notification_days", apiwrite.Int(s.Form.Get("missingBackupNotificationDays")))
	for _, place := range []string{"locally", "s3"} {
		suffix := "Locally"
		if place == "s3" {
			suffix = "S3"
		}
		values.Set("retention_amount_"+place, apiwrite.Int(s.Form.Get("retentionAmount"+suffix)))
		values.Set("retention_days_"+place, apiwrite.Int(s.Form.Get("retentionDays"+suffix)))
		values.Set("retention_max_storage_"+place, decimal(s.Form.Get("retentionMaxStorage"+suffix)))
	}
	if err := v.Fill(values); err != nil {
		return err
	}
	changed := v.ChangedFields()
	if err := u.Save(v.Record); err != nil {
		return err
	}
	if err := sync(u, v.Record, stored, s.storages); err != nil {
		return err
	}
	sorted := slices.Clone(s.storages)
	slices.Sort(sorted)
	if !slices.Equal(stored, sorted) {
		changed = append(changed, "s3_storages")
	}
	return v.auditSet(u, false, changed)
}

// Toggle turns the schedule on or off, and gives the new state.
func (v *Volume) Toggle(u *apiwrite.Unit) (bool, error) {
	enabled := !apiwrite.Bool(v.Raw("enabled"))
	if err := v.Set("enabled", enabled); err != nil {
		return false, err
	}
	changed := v.ChangedFields()
	if err := u.Save(v.Record); err != nil {
		return false, err
	}
	return enabled, v.auditSet(u, false, changed)
}

func (v *Volume) auditSet(u *apiwrite.Unit, created bool, changed []string) error {
	if !created && len(changed) == 0 {
		return nil
	}
	context := v.AuditContext("created", created)
	if !created {
		context.Set("changed_fields", changed)
	}
	return u.Audit("ui.volume_backup.schedule_set", context)
}

// AuditContext has the fields of the audit events of a schedule.
func (v *Volume) AuditContext(more ...any) *apiwrite.Map {
	return apiwrite.M(append([]any{"team_id", v.Team, "resource_type", v.Resource.Model.Type, "resource_uuid", v.Resource.UUID(), "resource_name", v.Resource.Get("name"),
		"storage_uuid", v.Target.Get("uuid"), "backup_uuid", v.UUID()}, more...)...)
}

// Target is a volume or a directory that can get a schedule.
type Target struct{ Key, Type, Name string }

// Targets is CreateVolumeBackupSchedule::targets().
func Targets(u *apiwrite.Unit, resource *apiwrite.Record) ([]Target, error) {
	list := []Target{}
	if resource.Model.Type == "application" {
		return targets(u, list, resource, func(target *apiwrite.Record) Target {
			if isDirectory(target) {
				return Target{Type: "Directory", Name: target.Text("fs_path")}
			}
			return Target{Type: "Volume", Name: target.Text("name")}
		})
	}
	for _, kind := range []string{"service_application", "service_database"} {
		parts, err := u.List(kind, "id", "service_id=$1 AND deleted_at IS NULL", resource.ID())
		if err != nil {
			return nil, err
		}
		for _, part := range parts {
			label := apiwrite.Headline(part.Text("name"))
			list, err = targets(u, list, part, func(target *apiwrite.Record) Target {
				if isDirectory(target) {
					return Target{Type: label, Name: target.Text("fs_path") + " (directory)"}
				}
				name := target.Text("name")
				if _, after, found := strings.Cut(name, resource.UUID()+"_"); found {
					name = after
				}
				return Target{Type: label, Name: name}
			})
			if err != nil {
				return nil, err
			}
		}
	}
	return list, nil
}

func targets(u *apiwrite.Unit, list []Target, owner *apiwrite.Record, describe func(*apiwrite.Record) Target) ([]Target, error) {
	for _, kind := range []struct{ prefix, model, order, where string }{
		{"volume:", "local_persistent_volume", "name", ""}, {"directory:", "local_file_volume", "fs_path", " AND is_directory AND NOT is_host_file"},
	} {
		found, err := u.List(kind.model, kind.order, "resource_type=$1 AND resource_id=$2"+kind.where, owner.Model.Class, owner.ID())
		if err != nil {
			return nil, err
		}
		for _, target := range found {
			entry := describe(target)
			entry.Key = kind.prefix + strconv.FormatInt(target.ID(), 10)
			list = append(list, entry)
		}
	}
	return list, nil
}

// OfTarget gives the target of a key of Targets, with its schedule. Record is nil for a target without a schedule. It gives nil for a
// target of another resource.
func OfTarget(u *apiwrite.Unit, resource *apiwrite.Record, team int64, key string) (*Volume, error) {
	name, number, _ := strings.Cut(key, ":")
	id, err := strconv.ParseInt(number, 10, 64)
	kind, where := "local_persistent_volume", ""
	if name == "directory" {
		kind, where = "local_file_volume", " AND is_directory AND NOT is_host_file"
	}
	if err != nil || name != "volume" && name != "directory" {
		return nil, nil
	}
	target, err := first(u, kind, "(resource_type,resource_id) IN ("+Parts+") AND id=$3"+where, resource.Model.Class, resource.ID(), id)
	if err != nil || target == nil {
		return nil, err
	}
	backup, err := first(u, "scheduled_volume_backup", "backupable_type=$1 AND backupable_id=$2", target.Model.Class, target.ID())
	return &Volume{Record: backup, Target: target, Resource: resource, Team: team}, err
}

// Create is CreateVolumeBackupSchedule: a target that has a schedule gets the new frequency.
func (v *Volume) Create(u *apiwrite.Unit, frequency string) (created bool, err error) {
	created = v.Record == nil
	values := apiwrite.M("team_id", v.Team, "frequency", frequency, "enabled", true)
	if created {
		values.Set("backupable_type", v.Target.Model.Class)
		values.Set("backupable_id", v.Target.ID())
		v.Record, err = u.Create("scheduled_volume_backup", values)
		if err != nil {
			return true, err
		}
		return true, v.auditSet(u, true, nil)
	}
	if err := v.Fill(values); err != nil {
		return false, err
	}
	changed := v.ChangedFields()
	if err := u.Save(v.Record); err != nil {
		return false, err
	}
	return false, v.auditSet(u, false, changed)
}

// Queue is QueueVolumeBackup.
func (v *Volume) Queue(u *apiwrite.Unit, audit bool) error {
	u.Dispatch(handoff.Job{Class: `App\Jobs\VolumeBackupJob`, Args: handoff.Args{"backup": handoff.Model("ScheduledVolumeBackup", v.ID())}})
	if !audit {
		return nil
	}
	return u.Audit("ui.volume_backup.started", apiwrite.M("team_id", v.Team, "resource_uuid", v.Resource.UUID(), "resource_name", v.Resource.Get("name"), "backup_uuid", v.UUID()))
}

// Execution finds an execution of the schedule, or nil.
func (v *Volume) Execution(u *apiwrite.Unit, id int64) (*apiwrite.Record, error) {
	return first(u, "scheduled_volume_backup_execution", "scheduled_volume_backup_id=$1 AND id=$2", v.ID(), id)
}

// Recovering tells whether the recovery of an execution is pending.
func Recovering(execution *apiwrite.Record) bool {
	return apiwrite.Bool(execution.Raw("stop_recovery_pending")) || apiwrite.Bool(execution.Raw("s3_cleanup_pending"))
}

// Retry is RetryVolumeBackupRecovery. It gives false for an execution without a pending recovery.
func (v *Volume) Retry(u *apiwrite.Unit, execution *apiwrite.Record) (bool, error) {
	if execution == nil || !Recovering(execution) {
		return false, nil
	}
	if err := execution.Set("recovery_needs_attention", false); err != nil {
		return false, err
	}
	if err := u.Save(execution); err != nil {
		return false, err
	}
	u.ForgetCache("volume-backup-recovery-dispatched:" + strconv.FormatInt(execution.ID(), 10))
	u.Dispatch(handoff.Job{Class: `App\Jobs\VolumeBackupRecoveryJob`, Args: handoff.Args{"execution": handoff.Model("ScheduledVolumeBackupExecution", execution.ID())}})
	return true, u.Audit("ui.volume_backup.recovery_retried", apiwrite.M("team_id", v.Team, "resource_uuid", v.Resource.UUID(), "backup_uuid", v.UUID(), "execution_uuid", execution.UUID()))
}

const (
	settled  = " AND NOT stop_recovery_pending AND NOT s3_cleanup_pending"
	liveFile = "EXISTS(SELECT 1 FROM volume_backup_s3_replicas r WHERE r.execution_id=scheduled_volume_backup_executions.id AND " + backupstorage.LiveCopy + ")"
)

// Clean is CleanupVolumeBackupExecutions: it deletes the failed executions without an archive, and gives their number.
func (v *Volume) Clean(u *apiwrite.Unit) (int64, error) {
	return v.clean(u, "status='failed'"+settled+" AND (filename IS NULL OR local_storage_deleted)")
}

// CleanDeleted deletes the executions whose archives are all gone, and gives their number.
func (v *Volume) CleanDeleted(u *apiwrite.Unit) (int64, error) {
	return v.clean(u, "local_storage_deleted"+settled+" AND (s3_storage_deleted OR s3_uploaded IS NULL OR NOT s3_uploaded) AND NOT "+liveFile)
}

func (v *Volume) clean(u *apiwrite.Unit, where string) (int64, error) {
	result, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM scheduled_volume_backup_executions WHERE scheduled_volume_backup_id=$1 AND "+where, v.ID())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// ErrBusy is DeleteVolumeBackupExecution::BUSY_MESSAGE.
var ErrBusy = errors.New("Wait for the backup and recovery operations to finish before deleting it.")

// DeleteVolumeExecution is DeleteVolumeBackupExecution.
func (f *Files) DeleteVolumeExecution(ctx context.Context, execution *apiwrite.Record, copies bool) error {
	if execution.Text("status") == "running" || Recovering(execution) {
		return ErrBusy
	}
	if name := execution.Text("filename"); !apiwrite.Bool(execution.Raw("local_storage_deleted")) && strings.TrimSpace(name) != "" {
		if f.Server == nil {
			return Refusal("The server is unavailable.")
		}
		if err := backupstorage.DeleteLocal(ctx, f.Deps, f.Server, true, name); err != nil {
			return err
		}
	}
	if copies {
		if err := backupstorage.Volume.DeleteCopies(ctx, f.Deps, execution.ID()); err != nil {
			return err
		}
	}
	return f.remove(ctx, "scheduled_volume_backup_execution", execution.ID())
}

// DeleteVolumeSchedule is DeleteScheduledVolumeBackup. The lock is that of the backup job.
func (f *Files) DeleteVolumeSchedule(ctx context.Context, v *Volume, local, copies bool) error {
	release, ok, err := f.Cache.Lock(ctx, "laravel-queue-overlap:volume-backup-"+strconv.FormatInt(v.ID(), 10), time.Duration(apiwrite.Int(v.Raw("timeout"))+300)*time.Second)
	if err != nil {
		return err
	}
	if !ok {
		return Refusal("Wait for the queued or running storage backup to finish before deleting this schedule.")
	}
	defer release()
	var busy bool
	if err := f.Deps.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM scheduled_volume_backup_executions WHERE scheduled_volume_backup_id=$1 AND (status='running' OR stop_recovery_pending OR s3_cleanup_pending))",
		v.ID()).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return Refusal("Wait for the running storage backup and recovery operations to finish before deleting this schedule.")
	}
	if local {
		names, err := texts(ctx, f.Deps.DB, "SELECT filename FROM scheduled_volume_backup_executions WHERE scheduled_volume_backup_id=$1 AND NOT local_storage_deleted AND coalesce(filename,'') NOT IN ('','0') ORDER BY created_at DESC,id", v.ID())
		if err != nil {
			return err
		}
		if len(names) > 0 {
			if f.Server == nil {
				return Refusal("The server is unavailable, so local backup archives cannot be deleted.")
			}
			if err := backupstorage.DeleteLocal(ctx, f.Deps, f.Server, true, names...); err != nil {
				return err
			}
		}
	}
	if copies {
		list, err := texts(ctx, f.Deps.DB, "SELECT id::text FROM scheduled_volume_backup_executions WHERE scheduled_volume_backup_id=$1 AND "+liveFile+" ORDER BY created_at DESC,id", v.ID())
		if err != nil {
			return err
		}
		for _, id := range list {
			if err := backupstorage.Volume.DeleteCopies(ctx, f.Deps, apiwrite.Int(id)); err != nil {
				return err
			}
		}
	}
	return f.remove(ctx, "scheduled_volume_backup", v.ID())
}
