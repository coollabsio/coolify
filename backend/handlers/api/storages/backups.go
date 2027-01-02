package storages

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/backupschedules"
	"app/internal/handoff"
	"app/models"
)

var (
	errNoBackup    = apiwrite.FailMessage(404, "Storage backup schedule not found.")
	backupBooleans = []string{"enabled", "save_s3", "disable_local_backup", "stop_during_backup"}
	backupFields   = []string{
		"frequency", "enabled", "save_s3", "disable_local_backup", "stop_during_backup",
		"retention_amount_locally", "retention_days_locally", "retention_max_storage_locally",
		"retention_amount_s3", "retention_days_s3", "retention_max_storage_s3", "timeout", "missing_backup_notification_days",
	}
)

func (t *target) backup(s *storage) (*models.ScheduledVolumeBackup, error) {
	return models.First[models.ScheduledVolumeBackup](t.call.Ctx, "id", "backupable_type=$1 AND backupable_id=$2", s.Model.Class, s.ID())
}

func (t *target) auditBackup(action string, s *storage, backup *models.ScheduledVolumeBackup, more ...any) error {
	return t.call.Audit("api.volume_backup."+action, apiwrite.M(append([]any{
		"team_id", t.call.P.TeamID, "resource_type", t.kind, "resource_uuid", t.UUID(), "storage_uuid", s.UUID(), "backup_uuid", backup.UUID,
	}, more...)...))
}

// SetBackup is upsert().
func SetBackup(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		in, err := c.Body()
		if err != nil {
			return nil, err
		}
		t, err := find(c, kind, "manageBackups")
		if err != nil {
			return nil, err
		}
		if in.Boolean("stop_during_backup", false) {
			if err := t.deployOnly("A backup that stops the containers needs a token with the deploy permission."); err != nil {
				return nil, err
			}
		}
		s, err := t.storage("uuid", c.Param("storage_uuid"), volumeKind, fileKind)
		if err != nil {
			return nil, err
		}
		backup, err := t.backup(s)
		if err != nil {
			return nil, err
		}
		destinations := destinationsOf(backup)
		s3, err := t.validateBackup(in, s, destinations)
		if err != nil {
			return nil, err
		}
		stored, err := destinations.Stored(c.Unit)
		if err != nil {
			return nil, err
		}
		storages := backupschedules.StorageIDs(s3)
		if destinations.NeedTeam(stored, storages, in.Boolean("save_s3", false) && (backup == nil || !backup.SaveS3)) {
			if err := c.AuthorizeTeam("write", backupschedules.ErrTeamCredentials.Error()); err != nil {
				return nil, err
			}
		}
		// The reply for a new schedule has only the values that were set, without the defaults of the columns.
		var rec *apiwrite.Record
		isNew := backup == nil
		if isNew {
			rec = c.New("scheduled_volume_backup")
			err = rec.Fill(apiwrite.M("backupable_id", s.ID(), "backupable_type", s.Model.Class))
		} else {
			rec, err = models.Record(c.Ctx, backup)
		}
		if err != nil {
			return nil, err
		}
		if err := rec.Fill(t.schedule(in, s3)); err != nil {
			return nil, err
		}
		if err := c.Save(rec); err != nil {
			return nil, err
		}
		if backup, err = models.Of[models.ScheduledVolumeBackup](rec); err != nil {
			return nil, err
		}
		if err := destinationsOf(backup).Replace(c.Unit, stored, storages); err != nil {
			return nil, err
		}
		if err := t.auditBackup("schedule_set", s, backup); err != nil {
			return nil, err
		}
		status, message := 200, "Storage backup schedule updated."
		if isNew {
			status, message = 201, "Storage backup schedule created."
		}
		return apiwrite.JSON(status, showBackup(message, s, rec, s3))
	}
}

// destinationsOf are the S3 storages of a schedule, which is nil for a storage without one.
func destinationsOf(backup *models.ScheduledVolumeBackup) backupschedules.Destinations {
	d := backupschedules.Destinations{Kind: "scheduled_volume_backup"}
	if backup != nil {
		d.ID, d.Primary = backup.ID, backup.S3StorageID
	}
	return d
}

// validateBackup checks the request, and gives the S3 storages with the primary one first.
func (t *target) validateBackup(in apiwrite.Input, s *storage, destinations backupschedules.Destinations) ([]*models.S3Storage, error) {
	rules := []apiwrite.FieldRules{apiwrite.F("frequency", "required|string|max:255")}
	for _, field := range backupBooleans {
		rules = append(rules, apiwrite.F(field, "boolean"))
	}
	rules = append(rules, apiwrite.F("s3_storage_uuid", "nullable|string"), apiwrite.F("s3_storage_uuids", "array"), apiwrite.F("s3_storage_uuids.*", "string|distinct"))
	for _, place := range []string{"locally", "s3"} {
		rules = append(rules,
			apiwrite.F("retention_amount_"+place, "integer|min:0|max:10000"),
			apiwrite.F("retention_days_"+place, "integer|min:0|max:2147483647"),
			apiwrite.F("retention_max_storage_"+place, "numeric|min:0|max:9999999999"))
	}
	rules = append(rules, apiwrite.F("timeout", "integer|min:60|max:36000"), apiwrite.F("missing_backup_notification_days", "integer|min:0|max:365"))
	errs := in.Validate(apiwrite.APIMessages(nil), rules...).Extra(in, append([]string{"s3_storage_uuid", "s3_storage_uuids"}, backupFields...)...)
	if !errs.Has("frequency") && !apiwrite.ValidateCron(in.Text("frequency")) {
		errs.Add("frequency", "The frequency must be a valid cron or human expression.")
	}
	saveToS3 := in.Boolean("save_s3", false)
	if in.Boolean("disable_local_backup", false) && !saveToS3 {
		errs.Add("disable_local_backup", "Local backups can only be disabled when S3 backups are enabled.")
	}
	var s3 []*models.S3Storage
	if saveToS3 && !errs.Has("s3_storage_uuid") && !errs.Has("s3_storage_uuids") && !slices.ContainsFunc(listItems(in), errs.Has) {
		var err error
		s3, _, err = destinations.Requested(t.call.Unit, t.call.P.TeamID, in, backupschedules.UnusableStorage)
		if invalid, ok := errors.AsType[backupschedules.InvalidField](err); ok {
			errs.Add(invalid.Field, invalid.Message)
		} else if err != nil {
			return nil, err
		} else if len(s3) == 0 {
			field := "s3_storage_uuid"
			if in.Has("s3_storage_uuids") {
				field = "s3_storage_uuids"
			}
			errs.Add(field, backupschedules.UnusableStorage)
		}
	}
	if s.isFile() && (!apiwrite.Bool(s.Raw("is_directory")) || apiwrite.Bool(s.Raw("is_host_file"))) {
		errs.Add("storage_uuid", "Only directory file storages can be backed up.")
	}
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	return s3, nil
}

// listItems are the names of the entries of s3_storage_uuids in the validation errors.
func listItems(in apiwrite.Input) []string {
	var names []string
	switch list := in.Get("s3_storage_uuids").(type) {
	case []any:
		for i := range list {
			names = append(names, "s3_storage_uuids."+strconv.Itoa(i))
		}
	case *apiwrite.Map:
		for _, key := range list.Keys() {
			names = append(names, "s3_storage_uuids."+key)
		}
	}
	return names
}

func (t *target) schedule(in apiwrite.Input, s3 []*models.S3Storage) *apiwrite.Map {
	saveToS3 := in.Boolean("save_s3", false)
	var primary any
	if len(s3) > 0 {
		primary = s3[0].ID
	}
	amount := func(field string) any {
		if in.Has(field) {
			return apiwrite.Int(in.Get(field))
		}
		return int64(7)
	}
	attributes := apiwrite.M(
		"team_id", t.call.P.TeamID, "frequency", in.Text("frequency"), "enabled", in.Boolean("enabled", true), "save_s3", saveToS3,
		"disable_local_backup", saveToS3 && in.Boolean("disable_local_backup", false), "stop_during_backup", in.Boolean("stop_during_backup", false), "s3_storage_id", primary,
		"retention_amount_locally", amount("retention_amount_locally"), "retention_days_locally", apiwrite.Int(in.Get("retention_days_locally")), "retention_max_storage_locally", apiwrite.Float(in.Get("retention_max_storage_locally")),
		"retention_amount_s3", amount("retention_amount_s3"), "retention_days_s3", apiwrite.Int(in.Get("retention_days_s3")), "retention_max_storage_s3", apiwrite.Float(in.Get("retention_max_storage_s3")),
	)
	for _, field := range []string{"timeout", "missing_backup_notification_days"} {
		if in.Has(field) {
			attributes.Set(field, apiwrite.Int(in.Get(field)))
		}
	}
	return attributes
}

func showBackup(message string, s *storage, backup *apiwrite.Record, s3 []*models.S3Storage) *apiwrite.Map {
	out := apiwrite.M("message", message, "uuid", backup.UUID(), "storage_uuid", s.UUID(), "storage_type", "persistent")
	if s.isFile() {
		out.Set("storage_type", "directory")
	}
	uuids := []string{}
	var primary any
	for _, storage := range s3 {
		uuids = append(uuids, storage.UUID)
	}
	if len(uuids) > 0 {
		primary = uuids[0]
	}
	for _, field := range backupFields {
		if field == "retention_amount_locally" {
			out.Set("s3_storage_uuid", primary)
			out.Set("s3_storage_uuids", uuids)
		}
		out.Set(field, backup.Get(field))
	}
	if backup.Raw("missing_backup_notification_days") == nil {
		out.Set("missing_backup_notification_days", int64(0))
	}
	return out
}

// DeleteBackup is destroy().
func DeleteBackup(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		resource, err := c.Find(kind, c.Param("uuid"))
		if err != nil {
			if err.Error() == http.StatusText(http.StatusNotFound) {
				err = apiwrite.NotFound("Resource")
			}
			return nil, err
		}
		if err := c.Authorize("delete", resource); err != nil {
			return nil, err
		}
		t := &target{resource, c, kind}
		s, backup, err := t.scheduled()
		if err != nil {
			return nil, err
		}
		in, err := c.All()
		if err != nil {
			return nil, err
		}
		local, copies := in.Boolean("delete_local_archives", true), in.Boolean("delete_s3_archives", true)
		if err := t.deleteBackup(backup, local, copies); err != nil {
			return nil, err
		}
		if err := t.auditBackup("schedule_deleted", s, backup, "delete_local_archives", local, "delete_s3_archives", copies); err != nil {
			return nil, err
		}
		if local && copies {
			return apiwrite.Message(200, "Storage backup schedule and archives deleted.")
		}
		return apiwrite.Message(200, "Storage backup schedule deleted.")
	}
}

func (t *target) scheduled() (*storage, *models.ScheduledVolumeBackup, error) {
	s, err := t.storage("uuid", t.call.Param("storage_uuid"), volumeKind, fileKind)
	if err != nil {
		return nil, nil, err
	}
	backup, err := t.backup(s)
	if err == nil && backup == nil {
		err = errNoBackup
	}
	return s, backup, err
}

// RunBackup is run().
func RunBackup(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		t, err := find(c, kind, "manageBackups")
		if err != nil {
			return nil, err
		}
		s, backup, err := t.scheduled()
		if err != nil {
			return nil, err
		}
		execution, err := apiwrite.NewPublicID()
		if err != nil {
			return nil, err
		}
		c.Dispatch(handoff.Job{Class: `App\Jobs\VolumeBackupJob`, Args: handoff.Args{"backup": handoff.Model("ScheduledVolumeBackup", backup.ID), "executionUuid": execution}})
		if err := t.auditBackup("run", s, backup, "execution_uuid", execution); err != nil {
			return nil, err
		}
		return apiwrite.JSON(200, apiwrite.M("message", "Storage backup queued.", "uuid", backup.UUID, "execution_uuid", execution))
	}
}
