package nodebackup

import (
	"context"
	"errors"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/backupschedules"
	"app/internal/clusternode"
	"app/internal/handoff"
	"app/internal/live"
	wk "app/internal/workload"
	"app/models"
)

// ValidationError is the ValidationException of the schedule actions.
type ValidationError struct{ Errors *apiwrite.Errors }

func (e *ValidationError) Error() string { return e.Errors.Summary() }

// ErrStorage is the validation error of an unusable or foreign storage.
var ErrStorage = errors.New("Select a usable S3 storage of the team.")

func validation(field, message string) error {
	errs := apiwrite.NewErrors()
	errs.Add(field, message)
	return &ValidationError{errs}
}

var databaseMessages = apiwrite.Messages{"databases_to_backup.regex": "Enter database names separated by commas. A name has letters, digits, `_`, and `-`."}

var databaseRules = []apiwrite.FieldRules{
	apiwrite.F("frequency", "required", "string"),
	apiwrite.F("enabled", "sometimes", "boolean"),
	apiwrite.F("databases_to_backup", "nullable", "string", "max:2000", `regex:/^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}(\s*,\s*[A-Za-z0-9_][A-Za-z0-9_-]{0,63})*$/`),
	apiwrite.F("dump_all", "required", "boolean"),
	apiwrite.F("database_backup_retention_amount_s3", "required", "integer", "min:0", "max:10000"),
	apiwrite.F("database_backup_retention_days_s3", "required", "integer", "min:0"),
	apiwrite.F("database_backup_retention_max_storage_s3", "required", "numeric", "min:0"),
	apiwrite.F("timeout", "required", "integer", "min:60", "max:36000"),
	apiwrite.F("missing_backup_notification_days", "required", "integer", "min:0", "max:365"),
}

var volumeRules = []apiwrite.FieldRules{
	apiwrite.F("frequency", "required", "string"),
	apiwrite.F("enabled", "sometimes", "boolean"),
	apiwrite.F("stop_during_backup", "required", "boolean"),
	apiwrite.F("retention_amount_s3", "required", "integer", "min:0", "max:10000"),
	apiwrite.F("retention_days_s3", "required", "integer", "min:0"),
	apiwrite.F("retention_max_storage_s3", "required", "numeric", "min:0"),
	apiwrite.F("timeout", "required", "integer", "min:60", "max:36000"),
	apiwrite.F("missing_backup_notification_days", "required", "integer", "min:0", "max:365"),
}

// Storages is the usable S3 storages of the team, and the current one while it is unusable.
func Storages(u *apiwrite.Unit, team int64, currentID *int64) ([]*models.S3Storage, error) {
	if currentID == nil {
		return models.ListOwned[models.S3Storage](u.Ctx, team, "name, id", "is_usable")
	}
	return models.ListOwned[models.S3Storage](u.Ctx, team, "name, id", "(is_usable OR id=$2)", *currentID)
}

func containsStorage(storages []*models.S3Storage, s3 *models.S3Storage) bool {
	return s3 != nil && slices.ContainsFunc(storages, func(storage *models.S3Storage) bool { return storage.ID == s3.ID })
}

func teamAllowed(teamWide func() (bool, error)) error {
	allowed, err := teamWide()
	if err != nil {
		return err
	}
	if !allowed {
		return &wk.Refusal{Message: TeamCredentialsMessage, Denied: true}
	}
	return nil
}

// storageInUse is authorizeStorage(): a storage that a schedule of the workload uses is not a new team credential.
func storageInUseDatabase(u *apiwrite.Unit, workload *models.NodeWorkload, storageID int64) (bool, error) {
	return models.ExistsOwned[models.ScheduledDatabaseBackup](u.Ctx, workload.TeamID,
		"database_type=$2 AND database_id=$3 AND s3_storage_id=$4", NodeWorkloadClass(), workload.ID, storageID)
}

func storageInUseVolume(u *apiwrite.Unit, workload *models.NodeWorkload, storageID int64) (bool, error) {
	return models.ExistsOwned[models.ScheduledVolumeBackup](u.Ctx, workload.TeamID,
		"backupable_type=$2 AND backupable_id IN (SELECT v.id FROM node_volumes v WHERE (v.node_workload_id=$3 OR EXISTS (SELECT 1 FROM node_volume_mounts m WHERE m.node_volume_id=v.id AND m.node_workload_id=$3))) AND s3_storage_id=$4",
		NodeVolumeClass(), workload.ID, storageID)
}

func setDestinations(u *apiwrite.Unit, kind string, scheduleID int64, primary *int64, storageID int64) error {
	d := backupschedules.Destinations{Kind: kind, ID: scheduleID, Primary: primary}
	stored, err := d.Stored(u)
	if err != nil {
		return err
	}
	return d.Replace(u, stored, []int64{storageID})
}

// DatabaseSchedules lists the schedules of a cluster database, the oldest first.
func DatabaseSchedules(u *apiwrite.Unit, workload *models.NodeWorkload) ([]*models.ScheduledDatabaseBackup, error) {
	return models.ListOwned[models.ScheduledDatabaseBackup](u.Ctx, workload.TeamID, "id",
		"database_type=$2 AND database_id=$3", NodeWorkloadClass(), workload.ID)
}

// FindDatabaseSchedule finds a schedule of a cluster database by UUID.
func FindDatabaseSchedule(u *apiwrite.Unit, workload *models.NodeWorkload, uuid string) (*models.ScheduledDatabaseBackup, error) {
	return models.FirstOwned[models.ScheduledDatabaseBackup](u.Ctx, workload.TeamID, "",
		"database_type=$2 AND database_id=$3 AND uuid=$4", NodeWorkloadClass(), workload.ID, uuid)
}

// CreateDatabaseSchedule is ManageNodeDatabaseBackups::createSchedule().
func CreateDatabaseSchedule(u *apiwrite.Unit, workload *models.NodeWorkload, frequency string, s3 *models.S3Storage, source string, teamWide func() (bool, error)) (*models.ScheduledDatabaseBackup, error) {
	enabled, err := clusternode.Enabled(u.Ctx)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, &wk.Refusal{Message: "Nodes are turned off. Turn them on in Settings > Advanced to add a backup schedule."}
	}
	engine := wk.Engine(workload)
	if engine == nil || !engine.Dumps {
		return nil, &wk.Refusal{Message: DumpUnavailableMessage}
	}
	if !apiwrite.ValidateCron(frequency) {
		return nil, validation("frequency", "The frequency must be a valid cron or human expression.")
	}
	storages, err := Storages(u, workload.TeamID, nil)
	if err != nil {
		return nil, err
	}
	if !containsStorage(storages, s3) {
		return nil, validation("s3_storage", ErrStorage.Error())
	}
	if used, err := storageInUseDatabase(u, workload, s3.ID); err != nil {
		return nil, err
	} else if !used {
		if err := teamAllowed(teamWide); err != nil {
			return nil, err
		}
	}
	values := apiwrite.M("team_id", workload.TeamID, "database_type", NodeWorkloadClass(), "database_id", workload.ID,
		"frequency", frequency, "enabled", true, "save_s3", true, "disable_local_backup", true, "s3_storage_id", s3.ID,
		"databases_to_backup", nil, "dump_all", false,
		"database_backup_retention_amount_locally", int64(0), "database_backup_retention_days_locally", int64(0), "database_backup_retention_max_storage_locally", float64(0),
		"database_backup_retention_amount_s3", int64(7))
	if engine.DatabaseKey != "" {
		value, err := DatabaseCredential(u, workload, engine.DatabaseKey)
		if err != nil {
			return nil, err
		}
		if value != nil {
			values.Set("databases_to_backup", *value)
		}
	}
	backup, err := models.Create[models.ScheduledDatabaseBackup](u.Ctx, values)
	if err != nil {
		return nil, err
	}
	if err := setDestinations(u, "scheduled_database_backup", backup.ID, backup.S3StorageID, s3.ID); err != nil {
		return nil, err
	}
	if err := u.Audit(source+".database.backup_schedule_created", apiwrite.M("team_id", workload.TeamID, "database_uuid", workload.UUID,
		"database_name", workload.Name, "backup_uuid", backup.UUID, "frequency", backup.Frequency, "save_s3", true)); err != nil {
		return nil, err
	}
	return backup, nil
}

// UpdateDatabaseSchedule is ManageNodeDatabaseBackups::updateSchedule(). input has the schedule fields in snake_case.
func UpdateDatabaseSchedule(u *apiwrite.Unit, workload *models.NodeWorkload, backup *models.ScheduledDatabaseBackup, input *apiwrite.Map, s3 *models.S3Storage, source string, teamWide func() (bool, error)) error {
	in := apiwrite.Input{Map: input}
	if errs := in.Validate(databaseMessages, databaseRules...); errs.Any() {
		return &ValidationError{errs}
	}
	frequency := in.Text("frequency")
	if !apiwrite.ValidateCron(frequency) {
		return validation("frequency", "The frequency must be a valid cron or human expression.")
	}
	storages, err := Storages(u, workload.TeamID, backup.S3StorageID)
	if err != nil {
		return err
	}
	if !containsStorage(storages, s3) {
		return validation("s3_storage", ErrStorage.Error())
	}
	if used, err := storageInUseDatabase(u, workload, s3.ID); err != nil {
		return err
	} else if !used {
		if err := teamAllowed(teamWide); err != nil {
			return err
		}
	}
	values := apiwrite.M("frequency", frequency)
	if input.Has("enabled") {
		values.Set("enabled", in.Boolean("enabled", false))
	}
	var databases any
	if text := in.Text("databases_to_backup"); strings.TrimSpace(text) != "" {
		databases = text
	}
	values.Set("databases_to_backup", databases)
	values.Set("dump_all", in.Boolean("dump_all", false))
	values.Set("s3_storage_id", s3.ID)
	values.Set("database_backup_retention_amount_s3", apiwrite.Int(input.Get("database_backup_retention_amount_s3")))
	values.Set("database_backup_retention_days_s3", apiwrite.Int(input.Get("database_backup_retention_days_s3")))
	values.Set("database_backup_retention_max_storage_s3", apiwrite.Float(input.Get("database_backup_retention_max_storage_s3")))
	values.Set("timeout", apiwrite.Int(input.Get("timeout")))
	values.Set("missing_backup_notification_days", apiwrite.Int(input.Get("missing_backup_notification_days")))

	rec, err := models.Record(u.Ctx, backup)
	if err != nil {
		return err
	}
	if err := rec.Fill(values); err != nil {
		return err
	}
	changed := rec.ChangedFields()
	if err := u.Save(rec); err != nil {
		return err
	}
	if err := setDestinations(u, "scheduled_database_backup", backup.ID, backup.S3StorageID, s3.ID); err != nil {
		return err
	}
	if len(changed) > 0 {
		if err := u.Audit(source+".database.backup_schedule_updated", apiwrite.M("team_id", workload.TeamID, "database_uuid", workload.UUID,
			"backup_uuid", backup.UUID, "changed_fields", changed)); err != nil {
			return err
		}
	}
	return nil
}

// DeleteDatabaseSchedule deletes a schedule of a cluster database and its runs. With deleteS3 it deletes the files in S3 first.
// Call it after the request committed, because the deletion sends requests to the storage.
func DeleteDatabaseSchedule(ctx context.Context, d *live.Deps, workload *models.NodeWorkload, backup *models.ScheduledDatabaseBackup, deleteS3 bool, source string) error {
	files := &backupschedules.Files{Deps: d}
	if err := files.DeleteSchedule(ctx, backup.ID, false, deleteS3); err != nil {
		return err
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		return u.Audit(source+".database.backup_schedule_deleted", apiwrite.M("team_id", workload.TeamID, "database_uuid", workload.UUID,
			"database_name", workload.Name, "backup_uuid", backup.UUID))
	})
}

// RunDatabaseScheduleNow queues a dump backup of a cluster database now.
func RunDatabaseScheduleNow(u *apiwrite.Unit, workload *models.NodeWorkload, backup *models.ScheduledDatabaseBackup, source string) error {
	w, err := DumpWorkload(u.Ctx, backup)
	if err != nil {
		return err
	}
	node, err := DataNode(u.Ctx, w.ID)
	if err != nil {
		return err
	}
	if node == nil {
		return &wk.Refusal{Message: NoDatabaseServerMessage}
	}
	if err := EnsureCapabilities(node, DumpCapabilities); err != nil {
		return err
	}
	if _, err := DatabaseStorageOf(u.Ctx, backup.S3StorageID, w.TeamID); err != nil {
		return err
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\DatabaseBackupJob`, Args: handoff.Args{"backup": handoff.Model("ScheduledDatabaseBackup", backup.ID)}})
	return u.Audit(source+".database.backup_started", apiwrite.M("team_id", w.TeamID, "database_uuid", w.UUID, "database_name", w.Name, "backup_uuid", backup.UUID))
}

// VolumesOfWorkload is ManageNodeVolumeBackups::volumesOf(): own volumes that are not detached and shared stack volumes.
func VolumesOfWorkload(ctx context.Context, team int64, workloadID int64) ([]*models.NodeVolume, error) {
	own, err := models.ListOwned[models.NodeVolume](ctx, team, "mount_path, id", "node_workload_id=$2 AND detached_at IS NULL", workloadID)
	if err != nil {
		return nil, err
	}
	list := append([]*models.NodeVolume{}, own...)
	mounts, err := models.List[models.NodeVolumeMount](ctx, "id", "node_workload_id=$1", workloadID)
	if err != nil {
		return nil, err
	}
	for _, mount := range mounts {
		volume, err := models.FirstOwned[models.NodeVolume](ctx, team, "", "id=$2", mount.NodeVolumeID)
		if err != nil {
			return nil, err
		}
		if volume == nil || slices.ContainsFunc(list, func(item *models.NodeVolume) bool { return item.ID == volume.ID }) {
			continue
		}
		copy := *volume
		path := mount.MountPath
		copy.MountPath = &path
		list = append(list, &copy)
	}
	slices.SortStableFunc(list, func(a, b *models.NodeVolume) int {
		ap, bp := "", ""
		if a.MountPath != nil {
			ap = *a.MountPath
		}
		if b.MountPath != nil {
			bp = *b.MountPath
		}
		return strings.Compare(ap, bp)
	})
	return list, nil
}

// VolumeOfWorkload finds a volume of the workload by UUID.
func VolumeOfWorkload(ctx context.Context, team int64, workloadID int64, uuid string) (*models.NodeVolume, error) {
	volumes, err := VolumesOfWorkload(ctx, team, workloadID)
	if err != nil {
		return nil, err
	}
	for _, volume := range volumes {
		if volume.UUID == uuid {
			return volume, nil
		}
	}
	return nil, nil
}

// VolumeSchedules lists the schedules of the volumes of a workload.
func VolumeSchedules(u *apiwrite.Unit, workload *models.NodeWorkload, newest bool) ([]*models.ScheduledVolumeBackup, error) {
	order := "id"
	if newest {
		order = "id DESC"
	}
	return models.ListOwned[models.ScheduledVolumeBackup](u.Ctx, workload.TeamID, order,
		"backupable_type=$2 AND backupable_id IN (SELECT v.id FROM node_volumes v WHERE (v.node_workload_id=$3 OR EXISTS (SELECT 1 FROM node_volume_mounts m WHERE m.node_volume_id=v.id AND m.node_workload_id=$3)))",
		NodeVolumeClass(), workload.ID)
}

// FindVolumeSchedule finds a volume schedule of the workload by UUID.
func FindVolumeSchedule(u *apiwrite.Unit, workload *models.NodeWorkload, uuid string) (*models.ScheduledVolumeBackup, error) {
	return models.FirstOwned[models.ScheduledVolumeBackup](u.Ctx, workload.TeamID, "",
		"backupable_type=$2 AND uuid=$3 AND backupable_id IN (SELECT v.id FROM node_volumes v WHERE (v.node_workload_id=$4 OR EXISTS (SELECT 1 FROM node_volume_mounts m WHERE m.node_volume_id=v.id AND m.node_workload_id=$4)))",
		NodeVolumeClass(), uuid, workload.ID)
}

// VolumeScheduleVolume loads the NodeVolume of a schedule in the team of the workload.
func VolumeScheduleVolume(u *apiwrite.Unit, workload *models.NodeWorkload, backup *models.ScheduledVolumeBackup) (*models.NodeVolume, error) {
	return models.FirstOwned[models.NodeVolume](u.Ctx, workload.TeamID, "", "id=$2", backup.BackupableID)
}

// CreateVolumeSchedule is ManageNodeVolumeBackups::createSchedule().
func CreateVolumeSchedule(u *apiwrite.Unit, workload *models.NodeWorkload, volume *models.NodeVolume, frequency string, s3 *models.S3Storage, source string, teamWide func() (bool, error)) (*models.ScheduledVolumeBackup, error) {
	enabled, err := clusternode.Enabled(u.Ctx)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, &wk.Refusal{Message: "Nodes are turned off. Turn them on in Settings > Advanced to add a backup schedule."}
	}
	if !apiwrite.ValidateCron(frequency) {
		return nil, validation("frequency", "The frequency must be a valid cron or human expression.")
	}
	if volume == nil {
		return nil, validation("volume", "Select a volume of this application without a backup schedule.")
	}
	volumes, err := VolumesOfWorkload(u.Ctx, workload.TeamID, workload.ID)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(volumes, func(item *models.NodeVolume) bool { return item.ID == volume.ID }) {
		return nil, validation("volume", "Select a volume of this application without a backup schedule.")
	}
	exists, err := models.ExistsOwned[models.ScheduledVolumeBackup](u.Ctx, workload.TeamID, "backupable_type=$2 AND backupable_id=$3", NodeVolumeClass(), volume.ID)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, validation("volume", "Select a volume of this application without a backup schedule.")
	}
	storages, err := Storages(u, workload.TeamID, nil)
	if err != nil {
		return nil, err
	}
	if !containsStorage(storages, s3) {
		return nil, validation("s3_storage", ErrStorage.Error())
	}
	if used, err := storageInUseVolume(u, workload, s3.ID); err != nil {
		return nil, err
	} else if !used {
		if err := teamAllowed(teamWide); err != nil {
			return nil, err
		}
	}
	backup, err := models.Create[models.ScheduledVolumeBackup](u.Ctx, apiwrite.M(
		"team_id", workload.TeamID, "backupable_type", NodeVolumeClass(), "backupable_id", volume.ID, "s3_storage_id", s3.ID,
		"frequency", frequency, "enabled", true, "save_s3", true, "disable_local_backup", true,
		"retention_amount_locally", int64(0), "retention_days_locally", int64(0), "retention_max_storage_locally", float64(0),
	))
	if err != nil {
		return nil, err
	}
	if err := setDestinations(u, "scheduled_volume_backup", backup.ID, backup.S3StorageID, s3.ID); err != nil {
		return nil, err
	}
	if err := u.Audit(source+".volume_backup.schedule_set", apiwrite.M("team_id", workload.TeamID, "resource_type", "cluster-application",
		"resource_uuid", workload.UUID, "resource_name", workload.Name, "storage_uuid", volume.UUID, "backup_uuid", backup.UUID, "created", true)); err != nil {
		return nil, err
	}
	return backup, nil
}

// UpdateVolumeSchedule is ManageNodeVolumeBackups::updateSchedule().
func UpdateVolumeSchedule(u *apiwrite.Unit, workload *models.NodeWorkload, backup *models.ScheduledVolumeBackup, input *apiwrite.Map, s3 *models.S3Storage, source string, teamWide func() (bool, error)) error {
	in := apiwrite.Input{Map: input}
	if errs := in.Validate(nil, volumeRules...); errs.Any() {
		return &ValidationError{errs}
	}
	frequency := in.Text("frequency")
	if !apiwrite.ValidateCron(frequency) {
		return validation("frequency", "The frequency must be a valid cron or human expression.")
	}
	volume, err := VolumeScheduleVolume(u, workload, backup)
	if err != nil {
		return err
	}
	if in.Boolean("stop_during_backup", false) && volume != nil && volume.NodeStackID != nil {
		return validation("stop_during_backup", SharedStopMessage)
	}
	storages, err := Storages(u, workload.TeamID, backup.S3StorageID)
	if err != nil {
		return err
	}
	if !containsStorage(storages, s3) {
		return validation("s3_storage", ErrStorage.Error())
	}
	if used, err := storageInUseVolume(u, workload, s3.ID); err != nil {
		return err
	} else if !used {
		if err := teamAllowed(teamWide); err != nil {
			return err
		}
	}
	values := apiwrite.M("frequency", frequency)
	if input.Has("enabled") {
		values.Set("enabled", in.Boolean("enabled", false))
	}
	values.Set("stop_during_backup", in.Boolean("stop_during_backup", false))
	values.Set("s3_storage_id", s3.ID)
	values.Set("retention_amount_s3", apiwrite.Int(input.Get("retention_amount_s3")))
	values.Set("retention_days_s3", apiwrite.Int(input.Get("retention_days_s3")))
	values.Set("retention_max_storage_s3", apiwrite.Float(input.Get("retention_max_storage_s3")))
	values.Set("timeout", apiwrite.Int(input.Get("timeout")))
	values.Set("missing_backup_notification_days", apiwrite.Int(input.Get("missing_backup_notification_days")))
	rec, err := models.Record(u.Ctx, backup)
	if err != nil {
		return err
	}
	if err := rec.Fill(values); err != nil {
		return err
	}
	changed := rec.ChangedFields()
	if err := u.Save(rec); err != nil {
		return err
	}
	if err := setDestinations(u, "scheduled_volume_backup", backup.ID, backup.S3StorageID, s3.ID); err != nil {
		return err
	}
	if len(changed) > 0 {
		if err := u.Audit(source+".volume_backup.schedule_set", apiwrite.M("team_id", workload.TeamID, "resource_type", "cluster-application",
			"resource_uuid", workload.UUID, "backup_uuid", backup.UUID, "created", false, "changed_fields", changed)); err != nil {
			return err
		}
	}
	return nil
}

// DeleteVolumeSchedule deletes a volume backup schedule. Call it after the request committed, because it sends requests to the storage.
func DeleteVolumeSchedule(ctx context.Context, d *live.Deps, workload *models.NodeWorkload, backup *models.ScheduledVolumeBackup, deleteS3 bool, source string) error {
	files := &backupschedules.Files{Deps: d, Cache: d.Cache()}
	if err := files.DeleteVolumeSchedule(ctx, &backupschedules.Volume{ScheduledVolumeBackup: backup}, false, deleteS3); err != nil {
		return err
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		return u.Audit(source+".volume_backup.schedule_deleted", apiwrite.M("team_id", workload.TeamID, "resource_uuid", workload.UUID, "backup_uuid", backup.UUID))
	})
}

// RunVolumeScheduleNow queues a volume backup of a cluster volume now.
func RunVolumeScheduleNow(u *apiwrite.Unit, workload *models.NodeWorkload, backup *models.ScheduledVolumeBackup, source string) error {
	volume, err := VolumeScheduleVolume(u, workload, backup)
	if err != nil {
		return err
	}
	if volume == nil || volume.NodeID == nil {
		return &wk.Refusal{Message: NoVolumeDataMessage}
	}
	node, err := models.First[models.Node](u.Ctx, "", "id=$1", *volume.NodeID)
	if err != nil {
		return err
	}
	if node == nil {
		return &wk.Refusal{Message: NoVolumeDataMessage}
	}
	if err := EnsureCapabilities(node, VolumeCapabilities); err != nil {
		return err
	}
	if _, err := DatabaseStorageOf(u.Ctx, backup.S3StorageID, workload.TeamID); err != nil {
		return err
	}
	u.Dispatch(handoff.Job{Class: `App\Jobs\VolumeBackupJob`, Args: handoff.Args{"backup": handoff.Model("ScheduledVolumeBackup", backup.ID)}})
	return u.Audit(source+".volume_backup.started", apiwrite.M("team_id", workload.TeamID, "resource_uuid", workload.UUID, "resource_name", workload.Name, "backup_uuid", backup.UUID))
}
