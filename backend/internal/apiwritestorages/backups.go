package apiwritestorages

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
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

func (t *target) backup(s *storage) (*apiwrite.Record, error) {
	backups, err := t.call.List("scheduled_volume_backup", "id", "backupable_type=$1 AND backupable_id=$2", s.Model.Class, s.ID())
	if err != nil || len(backups) == 0 {
		return nil, err
	}
	return backups[0], nil
}

func (t *target) auditBackup(action string, s *storage, backup *apiwrite.Record, more ...any) error {
	return t.call.Audit("api.volume_backup."+action, apiwrite.M(append([]any{
		"team_id", t.call.P.TeamID, "resource_type", t.kind, "resource_uuid", t.UUID(), "storage_uuid", s.UUID(), "backup_uuid", backup.UUID(),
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
		s3, err := t.validateBackup(in, s)
		if err != nil {
			return nil, err
		}
		backup, err := t.backup(s)
		if err != nil {
			return nil, err
		}
		isNew := backup == nil
		if isNew {
			backup = c.New("scheduled_volume_backup")
			if err := backup.Fill(apiwrite.M("backupable_id", s.ID(), "backupable_type", s.Model.Class)); err != nil {
				return nil, err
			}
		}
		selected, err := t.selectedS3(backup)
		if err != nil {
			return nil, err
		}
		if err := t.authorizeS3(in, backup, selected, s3); err != nil {
			return nil, err
		}
		if err := backup.Fill(t.schedule(in, s3)); err != nil {
			return nil, err
		}
		if err := c.Save(backup); err != nil {
			return nil, err
		}
		if err := t.syncS3(backup, selected, s3); err != nil {
			return nil, err
		}
		if err := t.auditBackup("schedule_set", s, backup); err != nil {
			return nil, err
		}
		status, message := 200, "Storage backup schedule updated."
		if isNew {
			status, message = 201, "Storage backup schedule created."
		}
		return apiwrite.JSON(status, showBackup(message, s, backup, s3))
	}
}

// validateBackup checks the request, and gives the S3 storages with the primary one first.
func (t *target) validateBackup(in apiwrite.Input, s *storage) ([]*apiwrite.Record, error) {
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
	var s3 []*apiwrite.Record
	if saveToS3 && !errs.Has("s3_storage_uuid") && !errs.Has("s3_storage_uuids") && !slices.ContainsFunc(listItems(in), errs.Has) {
		var err error
		if s3, err = t.requestedS3(in, errs); err != nil {
			return nil, err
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

func listValues(value any) []any {
	list, _ := value.([]any)
	if fields, ok := value.(*apiwrite.Map); ok {
		for _, key := range fields.Keys() {
			list = append(list, fields.Get(key))
		}
	}
	return list
}

func (t *target) requestedS3(in apiwrite.Input, errs *apiwrite.Errors) ([]*apiwrite.Record, error) {
	hasList := in.Has("s3_storage_uuids")
	items := []any{in.Get("s3_storage_uuid")}
	if hasList {
		items = listValues(in.Get("s3_storage_uuids"))
	}
	var uuids []string
	for _, item := range items {
		if uuid := apiwrite.String(item); apiwrite.Bool(item) && !slices.Contains(uuids, uuid) {
			uuids = append(uuids, uuid)
		}
	}
	primary := in.Text("s3_storage_uuid")
	if in.Get("s3_storage_uuid") == nil && len(uuids) > 0 {
		primary = uuids[0]
	}
	var s3 []*apiwrite.Record
	if len(uuids) > 0 {
		var err error
		if s3, err = t.call.List("s3_storage", "id", "team_id=$1 AND is_usable AND uuid=ANY($2)", t.call.P.TeamID, uuids); err != nil {
			return nil, err
		}
	}
	slices.SortStableFunc(s3, func(a, b *apiwrite.Record) int {
		switch primary {
		case a.UUID():
			return -1
		case b.UUID():
			return 1
		}
		return 0
	})
	field := "s3_storage_uuid"
	if hasList {
		field = "s3_storage_uuids"
	}
	if hasList && strings.TrimSpace(primary) != "" && !slices.Contains(uuids, primary) {
		errs.Add("s3_storage_uuid", "The s3_storage_uuid must be one of the s3_storage_uuids.")
	} else if len(uuids) == 0 || len(s3) != len(uuids) {
		errs.Add(field, "Select a usable S3 storage owned by your team.")
	}
	return s3, nil
}

func (t *target) selectedS3(backup *apiwrite.Record) ([]int64, error) {
	return selectedS3(t.call.Unit, backup)
}

// selectedS3 reads the ids of the S3 storages of the schedule.
func selectedS3(u *apiwrite.Unit, backup *apiwrite.Record) ([]int64, error) {
	if backup.ID() == 0 {
		return nil, nil
	}
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT s3_storage_id FROM scheduled_volume_backup_s3_storage WHERE scheduled_volume_backup_id=$1 ORDER BY id`, backup.ID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// authorizeS3 needs write access on the whole team for a storage that is not a destination yet. A change that turns
// the S3 backups on counts every storage as new, see newS3StorageIds().
func (t *target) authorizeS3(in apiwrite.Input, backup *apiwrite.Record, selected []int64, s3 []*apiwrite.Record) error {
	var current []int64
	if !in.Boolean("save_s3", false) || apiwrite.Bool(backup.Raw("save_s3")) {
		current = append(slices.Clone(selected), apiwrite.Int(backup.Raw("s3_storage_id")))
	}
	for _, storage := range s3 {
		if !slices.Contains(current, storage.ID()) && !t.call.P.Allows("write", "", "", "") {
			return apiwrite.Denied("You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages.")
		}
	}
	return nil
}

func (t *target) schedule(in apiwrite.Input, s3 []*apiwrite.Record) *apiwrite.Map {
	saveToS3 := in.Boolean("save_s3", false)
	var primary any
	if len(s3) > 0 {
		primary = s3[0].ID()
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

func (t *target) syncS3(backup *apiwrite.Record, selected []int64, s3 []*apiwrite.Record) error {
	ids := make([]int64, len(s3))
	for i, storage := range s3 {
		ids[i] = storage.ID()
	}
	return syncS3(t.call.Unit, backup, selected, ids)
}

// SyncS3 is syncS3Storages(). The first storage is the primary one, and the schedule already has it.
func SyncS3(u *apiwrite.Unit, backup *apiwrite.Record, ids []int64) error {
	selected, err := selectedS3(u, backup)
	if err != nil {
		return err
	}
	return syncS3(u, backup, selected, ids)
}

func syncS3(u *apiwrite.Unit, backup *apiwrite.Record, selected, ids []int64) error {
	if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM scheduled_volume_backup_s3_storage WHERE scheduled_volume_backup_id=$1 AND NOT s3_storage_id=ANY($2)`, backup.ID(), ids); err != nil {
		return err
	}
	for _, id := range ids {
		if slices.Contains(selected, id) {
			continue
		}
		if _, err := u.Tx.ExecContext(u.Ctx, `INSERT INTO scheduled_volume_backup_s3_storage (scheduled_volume_backup_id, s3_storage_id, created_at, updated_at) VALUES ($1, $2, $3, $3)`,
			backup.ID(), id, u.Now().Format("2006-01-02 15:04:05")); err != nil {
			return err
		}
	}
	return nil
}

func showBackup(message string, s *storage, backup *apiwrite.Record, s3 []*apiwrite.Record) *apiwrite.Map {
	out := apiwrite.M("message", message, "uuid", backup.UUID(), "storage_uuid", s.UUID(), "storage_type", "persistent")
	if s.isFile() {
		out.Set("storage_type", "directory")
	}
	uuids := []string{}
	var primary any
	for _, storage := range s3 {
		uuids = append(uuids, storage.UUID())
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
		if err := t.deleteBackup(backup); err != nil {
			if reason := conflict(""); errors.As(err, &reason) {
				err = apiwrite.FailMessage(409, string(reason))
			}
			return nil, err
		}
		if err := t.auditBackup("schedule_deleted", s, backup); err != nil {
			return nil, err
		}
		return apiwrite.Message(200, "Storage backup schedule and archives deleted.")
	}
}

func (t *target) scheduled() (*storage, *apiwrite.Record, error) {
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
		c.Dispatch(handoff.Job{Class: `App\Jobs\VolumeBackupJob`, Args: handoff.Args{"backup": handoff.Model("ScheduledVolumeBackup", backup.ID()), "executionUuid": execution}})
		if err := t.auditBackup("run", s, backup, "execution_uuid", execution); err != nil {
			return nil, err
		}
		return apiwrite.JSON(200, apiwrite.M("message", "Storage backup queued.", "uuid", backup.UUID(), "execution_uuid", execution))
	}
}
