package s3storages

import (
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// schedule is a kind of backup schedule. uses finds the schedules b that write to the storage $1.
type schedule struct {
	kind, model      string
	pivot, key, uses sqltext.SQL
}

var (
	database = schedule{"scheduled_database_backup", "ScheduledDatabaseBackup", "scheduled_database_backup_s3_storage", "scheduled_database_backup_id",
		"(b.s3_storage_id=$1 OR EXISTS (SELECT 1 FROM scheduled_database_backup_s3_storage p WHERE p.scheduled_database_backup_id=b.id AND p.s3_storage_id=$1))"}
	volume = schedule{"scheduled_volume_backup", "ScheduledVolumeBackup", "scheduled_volume_backup_s3_storage", "scheduled_volume_backup_id",
		"(b.s3_storage_id=$1 OR EXISTS (SELECT 1 FROM scheduled_volume_backup_s3_storage p WHERE p.scheduled_volume_backup_id=b.id AND p.s3_storage_id=$1))"}
)

// where is a condition for the schedules that write to the storage $1.
func (s schedule) where(more sqltext.SQL) sqltext.SQL {
	return "id IN (SELECT b.id FROM " + sqltext.Name(s.kind) + "s b WHERE " + s.uses + ") AND " + more
}

// related is the record of a relation, or nil when it is deleted.
func related(u *apiwrite.Unit, kind string, id any) (*apiwrite.Record, error) {
	if id == nil {
		return nil, nil
	}
	return u.Load(kind, "id=$1", id)
}

// morphed is related for a relation with a class name.
func morphed(u *apiwrite.Unit, class string, id any, kinds ...string) (*apiwrite.Record, error) {
	for _, kind := range kinds {
		if apiwrite.ModelOf(kind).Class == class {
			return related(u, kind, id)
		}
	}
	return nil, nil
}

var databaseKinds = append([]string{"service_database"}, apiwrite.Databases...)

// databaseLink is the backup page of a database, or nil. more has the parameters of a page that opens one schedule.
func databaseLink(c *webauth.Context, u *apiwrite.Unit, record *apiwrite.Record) (link any, hasSchedulePage bool, err error) {
	if record == nil {
		return nil, false, nil
	}
	owner, route, name := record, "project.database.backup.index", "database_uuid"
	switch {
	case record.Model.Type == "service_database" && record.Raw("application_id") != nil:
		route, name = "project.application.backup.index", "application_uuid"
		owner, err = related(u, "application", record.Raw("application_id"))
	case record.Model.Type == "service_database":
		route, name = "project.service.configuration", "service_uuid"
		owner, err = related(u, "service", record.Raw("service_id"))
	case record.Model.Type == "standalone_postgresql" && record.ID() == 0:
		return c.RouteURL("settings.backup"), false, nil
	}
	if err != nil || owner == nil {
		return nil, false, err
	}
	environment, err := models.Load[models.Environment](u.Ctx, "id=$1", owner.Raw("environment_id"))
	if err != nil || environment == nil {
		return nil, false, err
	}
	project, err := models.Load[models.Project](u.Ctx, "id=$1", environment.ProjectID)
	if err != nil || project == nil {
		return nil, false, err
	}
	return c.RouteURL(route, "project_uuid", project.UUID, "environment_uuid", environment.UUID, name, owner.UUID()), owner == record, nil
}

// backupSchedules are the schedules that write to the storage, the ones of a database together.
func backupSchedules(c *webauth.Context, u *apiwrite.Unit, storage *models.S3Storage) (inertia.Props, error) {
	backups, err := models.List[models.ScheduledDatabaseBackup](u.Ctx, "ctid", database.where("save_s3"), storage.ID)
	if err != nil {
		return nil, err
	}
	groups, order := map[string][]*models.ScheduledDatabaseBackup{}, []string{}
	for _, backup := range backups {
		key := backup.DatabaseType + "-" + strconv.FormatInt(backup.DatabaseID, 10)
		if groups[key] == nil {
			order = append(order, key)
		}
		groups[key] = append(groups[key], backup)
	}
	rows := []inertia.Props{}
	for _, key := range order {
		first := groups[key][0]
		record, err := morphed(u, first.DatabaseType, first.DatabaseID, databaseKinds...)
		if err != nil {
			return nil, err
		}
		name := "Deleted database"
		if record != nil {
			name = record.Text("name")
		}
		link, hasSchedulePage, err := databaseLink(c, u, record)
		if err != nil {
			return nil, err
		}
		for _, backup := range groups[key] {
			var frequency any
			if hasSchedulePage {
				frequency = link.(string) + "?schedule=" + backup.UUID
			}
			rows = append(rows, inertia.P("kind", "database", "id", backup.ID, "name", name, "subtitle", nil, "link", link, "frequency", backup.Frequency, "frequencyLink", frequency,
				"enabled", backup.Enabled, "search", []string{phpvalue.ASCIILower(name), phpvalue.ASCIILower(backup.Frequency)}))
		}
	}
	volumeBackups, err := models.List[models.ScheduledVolumeBackup](u.Ctx, "ctid", volume.where("save_s3"), storage.ID)
	if err != nil {
		return nil, err
	}
	for _, backup := range volumeBackups {
		target, resource, err := volumeTarget(u, backup.BackupableType, backup.BackupableID)
		if err != nil {
			return nil, err
		}
		name, kind := "Unknown storage", "Volume"
		if target != nil {
			if name = target.Text("name"); target.Model.Type == "local_file_volume" {
				name, kind = target.Text("fs_path"), "Directory"
			}
		}
		owner := ""
		if resource != nil {
			if owner = resource.Text("human_name"); resource.Get("human_name") == nil {
				owner = resource.Text("name")
			}
		}
		subtitle := kind
		if apiwrite.Bool(owner) {
			subtitle += " · " + owner
		}
		rows = append(rows, inertia.P("kind", "volume", "id", backup.ID, "name", name, "subtitle", subtitle, "link", nil, "frequency", backup.Frequency, "frequencyLink", nil,
			"enabled", backup.Enabled, "search", []string{phpvalue.ASCIILower(name), phpvalue.ASCIILower(kind), phpvalue.ASCIILower(owner), phpvalue.ASCIILower(backup.Frequency)}))
	}
	options := []inertia.Props{}
	storages, err := models.ListOwned[models.S3Storage](u.Ctx, storage.TeamID, "name", "true")
	for _, option := range storages {
		label := option.Name
		if !option.IsUsable {
			label += " (unusable)"
		}
		options = append(options, inertia.P("value", option.ID, "label", label, "disabled", !option.IsUsable))
	}
	return inertia.P("rows", rows, "storageId", storage.ID, "storageOptions", options), err
}

// volumeTarget is the volume or the directory of a schedule, and the resource that has it.
func volumeTarget(u *apiwrite.Unit, class string, id any) (target, resource *apiwrite.Record, err error) {
	target, err = morphed(u, class, id, "local_file_volume", "local_persistent_volume")
	if err != nil || target == nil {
		return nil, nil, err
	}
	resource, err = morphed(u, target.Text("resource_type"), target.Raw("resource_id"), append([]string{"application", "service", "service_application"}, databaseKinds...)...)
	return target, resource, err
}

// openSchedule runs fn with the schedule that the form names.
func openSchedule(c *webauth.Context, more []apiwrite.FieldRules, fn func(u *apiwrite.Unit, in apiwrite.Input, storage *models.S3Storage, backup *apiwrite.Record) error) error {
	return openToChange(c, func(u *apiwrite.Unit, storage *models.S3Storage) error {
		in := c.Form()
		if errs := in.Validate(nil, append([]apiwrite.FieldRules{apiwrite.F("kind", "required", "in:database,volume"), apiwrite.F("backupId", "required", "integer")}, more...)...); errs.Any() {
			return webauth.Errors(errs)
		}
		kind := database
		if in.Text("kind") == "volume" {
			kind = volume
		}
		backups, err := u.List(kind.kind, "ctid", kind.where("id=$2"), storage.ID, apiwrite.Int(in.Get("backupId")))
		if err != nil {
			return err
		}
		if len(backups) == 0 {
			return webauth.Missing(kind.model)
		}
		return fn(u, in, storage, backups[0])
	})
}

func MoveBackup(c *webauth.Context) (*webauth.Response, error) {
	var message [][]any
	err := openSchedule(c, []apiwrite.FieldRules{apiwrite.F("newStorageId", "nullable", "integer")}, func(u *apiwrite.Unit, in apiwrite.Input, storage *models.S3Storage, backup *apiwrite.Record) error {
		id := apiwrite.Int(in.Get("newStorageId"))
		if !apiwrite.Bool(in.Get("newStorageId")) || id == storage.ID {
			message = toasts("error", "No change.", "The backup is already using this storage.")
			return nil
		}
		target, err := models.LoadOwned[models.S3Storage](u.Ctx, storage.TeamID, "id=$2", id)
		if err != nil {
			return err
		}
		if target == nil {
			message = toasts("error", nil, "Storage not found.")
			return nil
		}
		message = toasts("success", "Backup moved.", "Moved to "+phpvalue.EscapeHTML(target.Name)+".")
		return replace(u, storage, backup, target.ID)
	})
	if err != nil {
		return nil, err
	}
	return c.JSON(200, inertia.P("toasts", message))
}

func RemoveBackup(c *webauth.Context) (*webauth.Response, error) {
	text := "S3 backup has been disabled for this schedule."
	err := openSchedule(c, nil, func(u *apiwrite.Unit, _ apiwrite.Input, storage *models.S3Storage, backup *apiwrite.Record) error {
		err := replace(u, storage, backup, 0)
		if apiwrite.Bool(backup.Get("save_s3")) {
			text = "This storage was removed from the schedule destinations."
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return webshell.AnswerToast(c, webshell.TitledToast("success", "Storage removed.", text))
}

// replace is ReplaceBackupS3Storage: next takes the place of the storage in the destinations of the schedule. 0 removes
// the storage, and S3 backups turn off when no destination remains.
func replace(u *apiwrite.Unit, storage *models.S3Storage, backup *apiwrite.Record, next int64) error {
	kind := database
	if backup.Model.Type == volume.kind {
		kind = volume
	}
	stored, err := destinations(u, kind, backup.ID())
	if err != nil {
		return err
	}
	primary := apiwrite.Int(backup.Raw("s3_storage_id"))
	selected := slices.Clone(stored)
	if len(selected) == 0 && backup.Raw("s3_storage_id") != nil {
		selected = []int64{primary}
	}
	slices.SortStableFunc(selected, func(a, b int64) int {
		switch {
		case a == primary && b != primary:
			return -1
		case b == primary && a != primary:
			return 1
		}
		return 0
	})
	wanted := []int64{}
	for _, id := range selected {
		if id == storage.ID {
			id = next
		}
		if id != 0 && !slices.Contains(wanted, id) {
			wanted = append(wanted, id)
		}
	}
	if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM "+kind.pivot+" WHERE "+kind.key+"=$1 AND NOT s3_storage_id=ANY($2)", backup.ID(), wanted); err != nil {
		return err
	}
	for _, id := range wanted {
		if slices.Contains(stored, id) {
			continue
		}
		if _, err := u.Tx.ExecContext(u.Ctx, "INSERT INTO "+kind.pivot+" ("+kind.key+",s3_storage_id,created_at,updated_at) VALUES ($1,$2,$3,$3)", backup.ID(), id, u.Now().Format("2006-01-02 15:04:05")); err != nil {
			return err
		}
	}
	changed := []any{"s3_storages"}
	if !slices.Contains(wanted, primary) {
		var first any
		if len(wanted) > 0 {
			first = wanted[0]
		}
		if backup.Raw("s3_storage_id") != nil || first != nil {
			changed = append(changed, "s3_storage_id")
		}
		if err := backup.Set("s3_storage_id", first); err != nil {
			return err
		}
		if err := u.Save(backup); err != nil {
			return err
		}
	}
	if len(wanted) == 0 && apiwrite.Bool(backup.Get("save_s3")) {
		if err := backup.Set("save_s3", false); err != nil {
			return err
		}
		if err := u.Save(backup); err != nil {
			return err
		}
		changed = append(changed, "save_s3")
	}
	return auditSchedule(u, kind, storage, backup, changed)
}

// destinations are the storages of a schedule by name.
func destinations(u *apiwrite.Unit, kind schedule, backup int64) (ids []int64, err error) {
	rows, err := u.Tx.QueryContext(u.Ctx, "SELECT s.id FROM s3_storages s JOIN "+kind.pivot+" p ON p.s3_storage_id=s.id WHERE p."+kind.key+"=$1 ORDER BY s.name", backup)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func auditSchedule(u *apiwrite.Unit, kind schedule, storage *models.S3Storage, backup *apiwrite.Record, changed []any) error {
	label := func(record *apiwrite.Record) (uuid, name any) {
		if record == nil {
			return nil, nil
		}
		return record.UUID(), record.Get("name")
	}
	if kind == database {
		record, err := morphed(u, backup.Text("database_type"), backup.Raw("database_id"), databaseKinds...)
		if err != nil {
			return err
		}
		uuid, name := label(record)
		return u.Audit("ui.database.backup_schedule_updated", apiwrite.M("team_id", storage.TeamID, "database_uuid", uuid, "database_name", name, "backup_uuid", backup.UUID(), "changed_fields", changed))
	}
	target, resource, err := volumeTarget(u, backup.Text("backupable_type"), backup.Raw("backupable_id"))
	if err == nil && resource != nil && strings.HasPrefix(resource.Model.Type, "service_") {
		resource, err = related(u, "service", resource.Raw("service_id"))
	}
	if err != nil {
		return err
	}
	kindName := "database"
	if resource != nil && (resource.Model.Type == "application" || resource.Model.Type == "service") {
		kindName = resource.Model.Type
	}
	uuid, name := label(resource)
	place, _ := label(target)
	return u.Audit("ui.volume_backup.schedule_set", apiwrite.M("team_id", storage.TeamID, "resource_type", kindName, "resource_uuid", uuid, "resource_name", name,
		"storage_uuid", place, "backup_uuid", backup.UUID(), "changed_fields", changed))
}
