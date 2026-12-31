package clusterapps

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/backupschedules"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodebackup"
	"app/internal/noderestore"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/internal/workload"
	"app/models"
)

const (
	backupsPerPage = 10
	pollBackups    = 5000 // Milliseconds, while a backup, a restore or an import runs.
)

// schedule is a backup schedule of the workload: of its dumps or of one of its volumes. The other field is nil.
type schedule struct {
	database *models.ScheduledDatabaseBackup
	volume   *models.ScheduledVolumeBackup
}

func (s schedule) columns() *models.BackupScheduleColumns {
	if s.database != nil {
		return &s.database.BackupScheduleColumns
	}
	return &s.volume.BackupScheduleColumns
}

// run is one execution of a schedule.
type run struct {
	id                           int64
	uuid, status                 string
	size                         int64
	database, file, sum, message *string
	created, updated, finished   *time.Time
	uploaded                     *bool
	deleted                      bool
}

func databaseRun(e *models.ScheduledDatabaseBackupExecution) run {
	size, _ := strconv.ParseInt(phpvalue.OrEmpty(e.Size), 10, 64)
	return run{e.ID, e.UUID, e.Status, size, e.DatabaseName, e.Filename, e.SHA256, e.Message, e.CreatedAt, e.UpdatedAt, e.FinishedAt, e.S3Uploaded, e.S3StorageDeleted}
}

func volumeRun(e *models.ScheduledVolumeBackupExecution) run {
	return run{e.ID, e.UUID, e.Status, e.Size, nil, e.Filename, e.SHA256, e.Message, e.CreatedAt, e.UpdatedAt, e.FinishedAt, e.S3Uploaded, e.S3StorageDeleted}
}

func (p *page) findSchedule(uuid string) (s schedule, err error) {
	if p.isDatabase() {
		if s.database, err = nodebackup.FindDatabaseSchedule(p.unit, p.workload, uuid); err != nil || s.database != nil {
			return s, err
		}
	}
	if s.volume, err = nodebackup.FindVolumeSchedule(p.unit, p.workload, uuid); err == nil && s.volume == nil {
		err = webauth.Missing("ScheduledVolumeBackup")
	}
	return s, err
}

func (p *page) backups() (inertia.Props, error) {
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	deletes, err := p.may(clusternode.Delete)
	if err != nil {
		return nil, err
	}
	var shown schedule
	uuid := p.params["backup_uuid"]
	if uuid != "" {
		if shown, err = p.findSchedule(uuid); err != nil {
			return nil, err
		}
	}
	callouts, transferring, restoring := []inertia.Props{}, false, false
	if p.isDatabase() && shown.volume == nil {
		if callouts, transferring, restoring, err = p.transfers(); err != nil {
			return nil, err
		}
	}
	var databases, volumes, details any
	if uuid != "" {
		props, running, err := p.schedulePage(shown, restoring)
		if err != nil {
			return nil, err
		}
		details, transferring = props, transferring || running
	} else {
		if p.isDatabase() {
			if databases, err = p.databaseSchedules(update); err != nil {
				return nil, err
			}
		}
		if volumes, err = p.volumeSchedules(update); err != nil {
			return nil, err
		}
	}
	var poll any
	if transferring {
		poll = pollBackups
	}
	return inertia.P("pollInterval", poll, "isDatabase", p.isDatabase(), "canUpdate", update, "canDelete", deletes, "callouts", callouts,
		"databases", databases, "volumes", volumes, "schedule", details,
		"urls", inertia.P("index", p.link(backupsRoute), "s3Storages", p.Path("storage.index"))), nil
}

// transfers are the messages about the last import and the last restore of the database.
func (p *page) transfers() (callouts []inertia.Props, active, restoring bool, err error) {
	callouts = []inertia.Props{}
	cache, err := p.unit.Cache()
	if err != nil {
		return nil, false, false, err
	}
	imported, err := noderestore.ReadImportState(p.unit.Ctx, cache, p.workload.ID)
	if err != nil {
		return nil, false, false, err
	}
	restored, err := noderestore.ReadRestoreState(p.unit.Ctx, cache, p.workload.ID)
	if err != nil {
		return nil, false, false, err
	}
	add := func(state, label, subject, transferred string, done, total int64, updatedAt, failure string) bool {
		if state == "" {
			return false
		}
		title, kind, active := label+" failed", "danger", false
		switch state {
		case "queued":
			title, kind, active = label+" queued", "info", true
		case "running":
			title, kind, active = label+" in progress", "warning", true
		case "succeeded":
			title, kind = label+" finished", "success"
		}
		text := subject
		if active && total > 0 {
			text += fmt.Sprintf(" · %s of %s %s", phpvalue.FormatBytes(float64(done)), phpvalue.FormatBytes(float64(total)), transferred)
		}
		if at, err := time.Parse(time.RFC3339, updatedAt); err == nil {
			text += " · " + phptime.Ago(at, p.unit.Now())
		}
		var reason any
		if failure != "" {
			reason = failure
		}
		callouts = append(callouts, inertia.P("type", kind, "title", title, "text", text, "error", reason))
		return active
	}
	importing := add(imported.State, "Import", or(imported.File, "The file"), "sent to the server", imported.BytesDone, imported.BytesTotal, imported.UpdatedAt, imported.Error)
	restoring = add(restored.State, "Restore", "Backup of "+or(restored.Database, "the database"), "downloaded", restored.BytesDone, restored.BytesTotal, restored.UpdatedAt, restored.Error)
	return callouts, importing || restoring, restoring, nil
}

func or(text, fallback string) string {
	if text == "" {
		return fallback
	}
	return text
}

// storageNames are the names of the storages of the team, by ID.
func (p *page) storageNames() (map[int64]string, error) {
	storages, err := models.ListOwned[models.S3Storage](p.unit.Ctx, p.workload.TeamID, "id", "true")
	names := map[int64]string{}
	for _, storage := range storages {
		names[storage.ID] = storage.Name
	}
	return names, err
}

func (p *page) storageOptions(current *int64) ([]inertia.Props, any, error) {
	storages, err := nodebackup.Storages(p.unit, p.workload.TeamID, current)
	if err != nil {
		return nil, nil, err
	}
	options, first := []inertia.Props{}, any(nil)
	for _, storage := range storages {
		label, value := storage.Name, strconv.FormatInt(storage.ID, 10)
		if !storage.IsUsable {
			label += " (unavailable)"
		} else if first == nil {
			first = value
		}
		options = append(options, inertia.P("value", value, "label", label))
	}
	return options, first, nil
}

func (p *page) databaseSchedules(update bool) (inertia.Props, error) {
	engine := workload.Engine(p.workload)
	schedules, err := nodebackup.DatabaseSchedules(p.unit, p.workload)
	if err != nil {
		return nil, err
	}
	names, err := p.storageNames()
	if err != nil {
		return nil, err
	}
	slices.Reverse(schedules)
	enabled, runs, rows := 0, 0, []inertia.Props{}
	for _, s := range schedules {
		latest, err := models.First[models.ScheduledDatabaseBackupExecution](p.unit.Ctx, "id DESC", "scheduled_database_backup_id=$1", s.ID)
		if err != nil {
			return nil, err
		}
		count, err := models.Count[models.ScheduledDatabaseBackupExecution](p.unit.Ctx, "scheduled_database_backup_id=$1", s.ID)
		if err != nil {
			return nil, err
		}
		if s.Enabled {
			enabled++
		}
		runs += count
		label, kind := "Never run", "neutral"
		var lastRun any
		if latest != nil {
			label, kind = runStatus(latest.Status)
			if latest.FinishedAt != nil {
				lastRun = phptime.Ago(*latest.FinishedAt, p.unit.Now())
			}
		}
		content := "All databases"
		if !s.DumpAll && engine != nil && engine.DatabaseKey != "" {
			content = or(phpvalue.OrEmpty(s.DatabasesToBackup), "Initial database")
		}
		rows = append(rows, inertia.P("uuid", s.UUID, "href", p.link(backupRoute, "backup_uuid", s.UUID), "frequency", s.Frequency, "content", content,
			"enabled", s.Enabled, "statusLabel", label, "statusType", kind, "lastRun", lastRun, "s3", storageName(names, s.S3StorageID), "executions", count))
	}
	supports := engine != nil && engine.Dumps
	var create, imports any
	if update && supports {
		options, first, err := p.storageOptions(nil)
		if err != nil {
			return nil, err
		}
		create = inertia.P("url", p.link(backupsRoute+".create-database"), "volumes", nil, "s3Options", options, "s3StorageId", first)
		if imports, err = p.importDialog(engine.Type, engine.Label, engine.DatabaseKey != ""); err != nil {
			return nil, err
		}
	}
	return inertia.P("supportsDumps", supports, "enabled", enabled, "executions", runs, "schedules", rows, "create", create, "import", imports), nil
}

func storageName(names map[int64]string, id *int64) any {
	if id != nil {
		if name, ok := names[*id]; ok {
			return name
		}
	}
	return nil
}

func runStatus(status string) (label, kind string) {
	switch status {
	case "running":
		return "In progress", "warning"
	case "success":
		return "Success", "success"
	case "failed":
		return "Failed", "error"
	}
	return apiwrite.Headline(status), "neutral"
}

var importFiles = map[string]string{
	"postgresql": "An SQL file (.sql, .sql.gz) or an archive of pg_dump --format=custom (.dump), plain or gzip.",
	"mysql":      "An SQL file of mysqldump or mariadb-dump (.sql, .sql.gz, .sql.zst).",
	"mariadb":    "An SQL file of mysqldump or mariadb-dump (.sql, .sql.gz, .sql.zst).",
	"mongodb":    "An archive of mongodump --archive (.archive, .archive.gz).",
}

func (p *page) importDialog(engine, label string, hasDatabases bool) (inertia.Props, error) {
	cache, err := p.unit.Cache()
	if err != nil {
		return nil, err
	}
	active, err := noderestore.ImportActive(p.unit.Ctx, cache, p.workload.ID)
	if err != nil {
		return nil, err
	}
	imports, err := noderestore.NodeSupports(p.unit.Ctx, p.workload, noderestore.Capability)
	if err != nil {
		return nil, err
	}
	hostFiles, err := noderestore.NodeSupports(p.unit.Ctx, p.workload, noderestore.HostFileCapability)
	if err != nil {
		return nil, err
	}
	staged, err := noderestore.StagedUpload(p.workload, nil)
	if err != nil {
		return nil, err
	}
	var upload any
	if staged != nil {
		format := "Archive"
		if staged.Format == "sql" {
			format = "SQL"
		}
		summary := phpvalue.FormatBytes(float64(staged.Size)) + " · " + format
		if staged.Compression != "none" {
			summary += " · " + staged.Compression
		}
		upload = inertia.P("filename", staged.Filename, "summary", summary)
	}
	storages, err := models.ListOwned[models.S3Storage](p.unit.Ctx, p.workload.TeamID, "name, id", "is_usable AND type='s3'")
	if err != nil {
		return nil, err
	}
	options := []inertia.Props{}
	for _, storage := range storages {
		name := storage.Name
		if description := phpvalue.OrEmpty(storage.Description); description != "" {
			name += " - " + description
		}
		options = append(options, inertia.P("value", storage.ID, "label", name))
	}
	url := func(name string) string { return p.link(importRoute + name) }
	return inertia.P("importActive", active, "upload", upload, "nodeSupportsImport", imports, "nodeSupportsHostFile", hostFiles,
		"canUseServerFile", p.teamWide(), "hasDatabases", hasDatabases, "isPostgres", engine == "postgresql", "typeLabel", label,
		"accepted", or(importFiles[engine], "An RDB file (.rdb, .rdb.gz)."), "s3Storages", options,
		"urls", inertia.P("upload", p.Path("upload.cluster-database", "workloadUuid", p.workload.UUID), "uploaded", url("uploaded"), "discard", url("discard"),
			"checkS3", url("check-s3"), "checkServer", url("check-server"), "start", url("start"))), nil
}

// teamWide tells whether the user may use the credentials of the team.
func (p *page) teamWide() bool { return p.access.Allows(clusternode.Write, "", "", "") }

func (p *page) volumeSchedules(update bool) (inertia.Props, error) {
	volumes, err := nodebackup.VolumesOfWorkload(p.unit.Ctx, p.workload.TeamID, p.workload.ID)
	if err != nil {
		return nil, err
	}
	schedules, err := nodebackup.VolumeSchedules(p.unit, p.workload, true)
	if err != nil {
		return nil, err
	}
	names, err := p.storageNames()
	if err != nil {
		return nil, err
	}
	enabled, runs, rows, scheduled := 0, 0, []inertia.Props{}, map[int64]bool{}
	for _, s := range schedules {
		scheduled[s.BackupableID] = true
		volume, err := nodebackup.VolumeScheduleVolume(p.unit, p.workload, s)
		if err != nil {
			return nil, err
		}
		latest, err := models.First[models.ScheduledVolumeBackupExecution](p.unit.Ctx, "id DESC", "scheduled_volume_backup_id=$1", s.ID)
		if err != nil {
			return nil, err
		}
		count, err := models.Count[models.ScheduledVolumeBackupExecution](p.unit.Ctx, "scheduled_volume_backup_id=$1", s.ID)
		if err != nil {
			return nil, err
		}
		label, kind, status := "Waiting", "neutral", "waiting"
		if s.Enabled {
			enabled++
		} else {
			label, status = "Disabled", "disabled"
		}
		runs += count
		lastRun, lastRunAt := "Never", int64(0)
		if latest != nil {
			label, kind = runStatus(latest.Status)
			switch {
			case latest.FinishedAt != nil:
				lastRun, lastRunAt = phptime.Ago(*latest.FinishedAt, p.unit.Now()), latest.FinishedAt.Unix()
			case latest.Status == "running":
				lastRun, lastRunAt = "Running now", math.MaxInt64
			}
			status = map[string]string{"running": "in progress"}[latest.Status]
			status = or(status, latest.Status)
		}
		s3Names, tooltip := []string{}, "S3 storage: Unavailable"
		if name, ok := storageName(names, s.S3StorageID).(string); ok {
			s3Names, tooltip = append(s3Names, name), "S3 storage: "+name
		}
		rows = append(rows, inertia.P("key", s.UUID, "uuid", s.UUID, "kind", "storage", "name", volumeName(volume), "type", "Volume", "frequency", s.Frequency,
			"enabled", s.Enabled, "status", status, "statusLabel", label, "statusType", kind, "lastRunAt", lastRunAt, "lastRun", lastRun,
			"saveS3", true, "s3Names", s3Names, "s3Tooltip", tooltip, "executions", count, "canBackup", false, "backupTitle", nil,
			"href", p.link(backupRoute, "backup_uuid", s.UUID)))
	}
	options := []inertia.Props{}
	for _, volume := range volumes {
		if scheduled[volume.ID] {
			continue
		}
		label := volume.Name + " (" + phpvalue.OrEmpty(volume.MountPath) + ")"
		if volume.NodeStackID != nil {
			label += ", shared"
		}
		options = append(options, inertia.P("value", volume.UUID, "label", label))
	}
	var add, create any
	if len(volumes) == 0 {
		add = p.link(storageRoute)
	}
	if update && len(options) > 0 {
		storages, first, err := p.storageOptions(nil)
		if err != nil {
			return nil, err
		}
		create = inertia.P("url", p.link(backupsRoute+".create-volume"), "volumes", options, "s3Options", storages, "s3StorageId", first)
	}
	return inertia.P("enabled", enabled, "executions", runs, "schedules", rows, "addStorageUrl", add, "create", create), nil
}

func volumeName(volume *models.NodeVolume) string {
	if volume == nil {
		return "Unknown storage"
	}
	return volume.Name
}

// schedulePage is one schedule with a page of its executions.
func (p *page) schedulePage(s schedule, restoring bool) (inertia.Props, bool, error) {
	columns := s.columns()
	runs, pages, err := p.runs(s)
	if err != nil {
		return nil, false, err
	}
	engine := workload.Engine(p.workload)
	options, _, err := p.storageOptions(columns.S3StorageID)
	if err != nil {
		return nil, false, err
	}
	zone, err := models.Value[models.InstanceSettings, string](p.unit.Ctx, "instance_timezone", "id=0")
	if err != nil {
		return nil, false, err
	}
	kind, title, confirmation := "database", columns.Frequency, p.workload.Name
	var form inertia.Props
	var target, restore any
	var node *models.Node
	needed := nodebackup.DumpCapabilities
	common := func(amount, days int64, size string) inertia.Props {
		storage := ""
		if columns.S3StorageID != nil {
			storage = strconv.FormatInt(*columns.S3StorageID, 10)
		}
		return inertia.P("frequency", columns.Frequency, "s3StorageId", storage, "retentionAmountS3", amount, "retentionDaysS3", days,
			"retentionMaxStorageS3", apiwrite.Float(size), "timeout", columns.Timeout, "missingBackupNotificationDays", columns.MissingBackupNotificationDays)
	}
	if d := s.database; d != nil {
		form = common(d.DatabaseBackupRetentionAmountS3, d.DatabaseBackupRetentionDaysS3, d.DatabaseBackupRetentionMaxStorageS3).
			With("databasesToBackup", phpvalue.OrEmpty(d.DatabasesToBackup)).With("dumpAll", d.DumpAll)
		restore = p.link(backupAction("executions.restore"), "backup_uuid", d.UUID)
		if node, err = nodebackup.FirstNode(p.unit.Ctx, p.workload.ID); err != nil {
			return nil, false, err
		}
	} else {
		v := s.volume
		volume, err := nodebackup.VolumeScheduleVolume(p.unit, p.workload, v)
		if err != nil {
			return nil, false, err
		}
		needed = nodebackup.VolumeCapabilities
		path, server := "", "not created yet"
		if volume != nil {
			path = phpvalue.OrEmpty(volume.MountPath)
			if node, err = nodebackup.VolumeNode(p.unit.Ctx, volume); err != nil {
				return nil, false, err
			}
		}
		if node != nil {
			server = node.Name
		}
		kind, title, confirmation = "volume", volumeName(volume), volumeName(volume)
		target = inertia.P("type", "Volume", "summary", title+" · "+path+" · "+server)
		form = common(v.RetentionAmountS3, v.RetentionDaysS3, v.RetentionMaxStorageS3).With("stopDuringBackup", v.StopDuringBackup)
	}
	rows, running := []inertia.Props{}, false
	for _, r := range runs {
		row, err := p.runRow(r, s.database != nil, restoring)
		if err != nil {
			return nil, false, err
		}
		running = running || r.status == "running"
		rows = append(rows, row)
	}
	url := func(name string) string { return p.link(backupAction(name), "backup_uuid", columns.UUID) }
	return inertia.P("kind", kind, "uuid", columns.UUID, "title", title, "deleteConfirmation", confirmation, "databaseName", p.workload.Name,
		"enabled", columns.Enabled, "nodeSupportsBackups", node != nil && nodebackup.EnsureCapabilities(node, needed) == nil,
		"hasDatabases", engine != nil && engine.DatabaseKey != "", "target", target, "form", form, "timezone", or(zone, "UTC"), "s3Options", options,
		"executions", pages.With("rows", rows),
		"urls", inertia.P("save", url("save"), "toggle", url("toggle"), "run", url("run"), "delete", url("delete"), "deleteExecution", url("executions.delete"), "restore", restore)), running, nil
}

func backupAction(action string) string { return "project.cluster-application.backup." + action }

func (p *page) runs(s schedule) (list []run, pages inertia.Props, err error) {
	id, total := s.columns().ID, 0
	if s.database != nil {
		total, err = models.Count[models.ScheduledDatabaseBackupExecution](p.unit.Ctx, "scheduled_database_backup_id=$1", id)
	} else {
		total, err = models.Count[models.ScheduledVolumeBackupExecution](p.unit.Ctx, "scheduled_volume_backup_id=$1", id)
	}
	if err != nil {
		return nil, nil, err
	}
	last := max(1, (total+backupsPerPage-1)/backupsPerPage)
	current, _ := strconv.Atoi(p.query.Get("page"))
	current = min(max(1, current), last)
	order := fmt.Sprintf("created_at DESC, id DESC LIMIT %d OFFSET %d", backupsPerPage, (current-1)*backupsPerPage)
	if s.database != nil {
		rows, err := models.List[models.ScheduledDatabaseBackupExecution](p.unit.Ctx, order, "scheduled_database_backup_id=$1", id)
		if err != nil {
			return nil, nil, err
		}
		for _, row := range rows {
			list = append(list, databaseRun(row))
		}
	} else {
		rows, err := models.List[models.ScheduledVolumeBackupExecution](p.unit.Ctx, order, "scheduled_volume_backup_id=$1", id)
		if err != nil {
			return nil, nil, err
		}
		for _, row := range rows {
			list = append(list, volumeRun(row))
		}
	}
	from := (current-1)*backupsPerPage + 1
	if total == 0 {
		from = 0
	}
	return list, inertia.P("total", total, "page", current, "lastPage", last, "from", from, "to", (current-1)*backupsPerPage+len(list)), nil
}

func (p *page) runRow(r run, dump, restoring bool) (inertia.Props, error) {
	running := r.status == "running"
	inS3 := r.status == "success" && r.uploaded != nil && *r.uploaded && !r.deleted
	label, kind := runStatus(r.status)
	var database, runningFor, finishedAt, finishedAgo any
	if dump {
		database = or(phpvalue.OrEmpty(r.database), "-")
	}
	created := p.unit.Now()
	if r.created != nil {
		created = *r.created
	}
	if running {
		runningFor = phptime.Duration(created, p.unit.Now())
	} else {
		finished := created
		if r.finished != nil {
			finished = *r.finished
		} else if r.updated != nil {
			finished = *r.updated
		}
		finishedAt = finished.UTC().Format(time.DateTime)
		finishedAgo = phptime.Ago(finished, p.unit.Now()) + " · " + phptime.Duration(created, finished)
	}
	size := "-"
	if r.size > 0 {
		size = phpvalue.FormatBytes(float64(r.size))
	}
	replicas := []inertia.Props{}
	if !dump {
		stored, err := models.List[models.VolumeBackupS3Replica](p.unit.Ctx, "id", "execution_id=$1", r.id)
		if err != nil {
			return nil, err
		}
		names, err := p.storageNames()
		if err != nil {
			return nil, err
		}
		for _, replica := range stored {
			var status any
			name, ok := storageName(names, replica.S3StorageID).(string)
			if !ok {
				name = "Removed S3 storage"
			}
			kind := "neutral"
			switch {
			case replica.S3StorageDeleted:
				status = "deleted"
			case replica.S3Uploaded == nil && running:
				status = "pending"
			case replica.S3Uploaded == nil:
				status = "not uploaded"
			case *replica.S3Uploaded:
				kind = "success"
			default:
				status, kind = "failed", "error"
			}
			replicas = append(replicas, inertia.P("id", replica.ID, "label", name, "status", status, "type", kind))
		}
	}
	return inertia.P("id", r.id, "running", running, "statusLabel", label, "statusType", kind, "database", database, "filename", r.file,
		"sha256", r.sum, "runningFor", runningFor, "finishedAt", finishedAt, "finishedAgo", finishedAgo, "size", size, "replicas", replicas,
		"canRestore", dump && inS3 && phpvalue.OrEmpty(r.sum) != "" && !restoring, "inS3", inS3, "confirmationText", or(phpvalue.OrEmpty(r.file), r.uuid),
		"message", r.message), nil
}

// The changes.

// told is the text of an error that the user can act on.
func told(err error) (string, bool) {
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return refusal.Message, true
	}
	if refusal, ok := errors.AsType[*noderestore.Error](err); ok {
		return refusal.Message, true
	}
	return "", false
}

// refused answers with the reason of a refusal, and gives any other error back. A user without the access gets a 403.
func (p *page) refused(err error, fields map[string]string) (*webauth.Response, error) {
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok && refusal.Denied {
		return nil, webauth.Forbidden
	}
	if invalid, ok := errors.AsType[*nodebackup.ValidationError](err); ok {
		errs := apiwrite.NewErrors()
		invalid.Errors.All(func(name, message string) { errs.Add(or(fields[name], name), message) })
		return nil, webauth.Errors(errs)
	}
	if text, ok := told(err); ok {
		return resources.Error(p.Context, phpvalue.EscapeHTML(text))
	}
	return nil, err
}

func (p *page) success(text string) (*webauth.Response, error) {
	return resources.Toasts(p.Context, inertia.P(), resources.Toast{Type: "success", Title: "Success", Text: text})
}

func (p *page) openSchedule(uuid, text string) (*webauth.Response, error) {
	return resources.Toasts(p.Context, inertia.P("redirect", p.link(backupRoute, "backup_uuid", uuid)), resources.Toast{Type: "success", Title: "Success", Text: text})
}

// storage is a storage of the team that the user can select, or nil.
func (p *page) selectedStorage(value any, current *int64) (*models.S3Storage, error) {
	storages, err := nodebackup.Storages(p.unit, p.workload.TeamID, current)
	if err != nil {
		return nil, err
	}
	id := apiwrite.Int(value)
	if at := slices.IndexFunc(storages, func(s *models.S3Storage) bool { return s.ID == id }); at >= 0 {
		return storages[at], nil
	}
	return nil, nil
}

func (p *page) mayUseStorages() (bool, error) { return p.teamWide(), nil }

var CreateDatabaseBackup = opened(func(p *page) (*webauth.Response, error) { return p.createSchedule(false) })

var CreateVolumeBackup = opened(func(p *page) (*webauth.Response, error) { return p.createSchedule(true) })

func (p *page) createSchedule(ofVolume bool) (*webauth.Response, error) {
	if err := p.need(clusternode.Write); err != nil {
		return nil, err
	}
	if !ofVolume && !p.isDatabase() {
		return nil, webauth.NotFound
	}
	rules := []apiwrite.FieldRules{apiwrite.F("newFrequency", "required|string"), apiwrite.F("newS3StorageId", "required|integer")}
	if ofVolume {
		rules = append(rules, apiwrite.F("newVolumeUuid", "required|string"))
	}
	in := p.Form()
	if errs := in.Validate(nil, rules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	fields := map[string]string{"frequency": "newFrequency", "s3_storage": "newS3StorageId", "volume": "newVolumeUuid"}
	storage, err := p.selectedStorage(in.Get("newS3StorageId"), nil)
	if err != nil {
		return nil, err
	}
	if !ofVolume {
		backup, err := nodebackup.CreateDatabaseSchedule(p.unit, p.workload, in.Text("newFrequency"), storage, "ui", p.mayUseStorages)
		if err != nil {
			return p.refused(err, fields)
		}
		return p.openSchedule(backup.UUID, "Backup schedule created.")
	}
	volume, err := nodebackup.VolumeOfWorkload(p.unit.Ctx, p.workload.TeamID, p.workload.ID, in.Text("newVolumeUuid"))
	if err != nil {
		return nil, err
	}
	backup, err := nodebackup.CreateVolumeSchedule(p.unit, p.workload, volume, in.Text("newFrequency"), storage, "ui", p.mayUseStorages)
	if err != nil {
		return p.refused(err, fields)
	}
	return p.openSchedule(backup.UUID, "Storage backup schedule created.")
}

// onSchedule runs fn for the schedule of the route.
func onSchedule(level string, fn func(*page, schedule) (*webauth.Response, error)) webauth.Handler {
	return opened(func(p *page) (*webauth.Response, error) {
		if err := p.need(level); err != nil {
			return nil, err
		}
		s, err := p.findSchedule(p.Params["backup_uuid"])
		if err != nil {
			return nil, err
		}
		return fn(p, s)
	})
}

var SaveBackup = onSchedule(clusternode.Write, func(p *page, s schedule) (*webauth.Response, error) {
	in := p.Form()
	rules := []apiwrite.FieldRules{
		apiwrite.F("frequency", "required|string"), apiwrite.F("s3StorageId", "required|integer"), apiwrite.F("retentionAmountS3", "required|integer|min:0|max:10000"),
		apiwrite.F("retentionDaysS3", "required|integer|min:0"), apiwrite.F("retentionMaxStorageS3", "required|numeric|min:0"),
		apiwrite.F("timeout", "required|integer|min:60|max:36000"), apiwrite.F("missingBackupNotificationDays", "required|integer|min:0|max:365"),
	}
	if s.database != nil {
		rules = append(rules, apiwrite.F("dumpAll", "required|boolean"))
	} else {
		rules = append(rules, apiwrite.F("stopDuringBackup", "required|boolean"))
	}
	if errs := in.Validate(nil, rules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	storage, err := p.selectedStorage(in.Get("s3StorageId"), s.columns().S3StorageID)
	if err != nil {
		return nil, err
	}
	values := apiwrite.M("frequency", in.Get("frequency"), "timeout", in.Get("timeout"), "missing_backup_notification_days", in.Get("missingBackupNotificationDays"))
	prefix := ""
	if s.database != nil {
		prefix = "database_backup_"
		values.Set("dump_all", in.Get("dumpAll"))
		values.Set("databases_to_backup", in.Get("databasesToBackup"))
	} else {
		values.Set("stop_during_backup", in.Get("stopDuringBackup"))
	}
	values.Set(prefix+"retention_amount_s3", in.Get("retentionAmountS3"))
	values.Set(prefix+"retention_days_s3", in.Get("retentionDaysS3"))
	values.Set(prefix+"retention_max_storage_s3", in.Get("retentionMaxStorageS3"))
	fields := map[string]string{"s3_storage": "s3StorageId", "stop_during_backup": "stopDuringBackup", "databases_to_backup": "databasesToBackup"}
	if s.database != nil {
		if err := nodebackup.UpdateDatabaseSchedule(p.unit, p.workload, s.database, values, storage, "ui", p.mayUseStorages); err != nil {
			return p.refused(err, fields)
		}
		return p.success("Backup schedule saved.")
	}
	if err := nodebackup.UpdateVolumeSchedule(p.unit, p.workload, s.volume, values, storage, "ui", p.mayUseStorages); err != nil {
		return p.refused(err, fields)
	}
	return p.success("Storage backup schedule saved.")
})

var ToggleBackup = onSchedule(clusternode.Write, func(p *page, s schedule) (*webauth.Response, error) {
	enabled := !s.columns().Enabled
	var record *apiwrite.Record
	var err error
	label := "Backups"
	if s.database != nil {
		record, err = models.Record(p.unit.Ctx, s.database)
	} else {
		label = "Storage backups"
		record, err = models.Record(p.unit.Ctx, s.volume)
	}
	if err != nil {
		return nil, err
	}
	if err := record.Fill(apiwrite.M("enabled", enabled)); err != nil {
		return nil, err
	}
	if err := p.unit.Save(record); err != nil {
		return nil, err
	}
	if enabled {
		return p.success(label + " enabled.")
	}
	return p.success(label + " disabled.")
})

var RunBackup = onSchedule(clusternode.Write, func(p *page, s schedule) (*webauth.Response, error) {
	if s.database != nil {
		if err := nodebackup.RunDatabaseScheduleNow(p.unit, p.workload, s.database, "ui"); err != nil {
			return p.refused(err, nil)
		}
		return p.success("Backup queued.")
	}
	if err := nodebackup.RunVolumeScheduleNow(p.unit, p.workload, s.volume, "ui"); err != nil {
		return p.refused(err, nil)
	}
	return p.success("Storage backup queued.")
})

var RestoreBackup = onSchedule(clusternode.Write, func(p *page, s schedule) (*webauth.Response, error) {
	if s.database == nil {
		return nil, webauth.NotFound
	}
	execution, err := p.confirmedRun(s, false)
	if err != nil {
		return nil, err
	}
	if err := noderestore.QueueRestore(p.unit, p.workload, execution.id, p.User.ID); err != nil {
		if text, ok := told(err); ok {
			return webshell.AnswerToast(p.Context, webshell.Toast("error", text))
		}
		return nil, err
	}
	if err := p.unit.Audit("ui.database.backup_restore_started", apiwrite.M("team_id", p.workload.TeamID, "database_uuid", p.workload.UUID,
		"backup_uuid", s.database.UUID, "execution_uuid", execution.uuid)); err != nil {
		return nil, err
	}
	return webshell.AnswerToast(p.Context, webshell.Toast("success", "Restore queued."))
})

// confirmedRun is the execution that the user selected in a dialog with a password.
func (p *page) confirmedRun(s schedule, deletes bool) (found run, err error) {
	in := p.Form()
	rules := []apiwrite.FieldRules{apiwrite.F("executionId", "required|integer")}
	if deletes {
		rules = append(rules, apiwrite.F("selectedActions", "present|array"), apiwrite.F("selectedActions.*", "string"))
	}
	if errs := in.Validate(nil, rules...); errs.Any() {
		return found, webauth.Errors(errs)
	}
	if err := p.EnsurePassword(p.Input.String("password")); err != nil {
		return found, err
	}
	id := apiwrite.Int(in.Get("executionId"))
	if s.database != nil {
		row, err := models.First[models.ScheduledDatabaseBackupExecution](p.unit.Ctx, "", "id=$1 AND scheduled_database_backup_id=$2", id, s.database.ID)
		if err != nil || row == nil {
			return found, missingRun(err)
		}
		return databaseRun(row), nil
	}
	row, err := models.First[models.ScheduledVolumeBackupExecution](p.unit.Ctx, "", "id=$1 AND scheduled_volume_backup_id=$2", id, s.volume.ID)
	if err != nil || row == nil {
		return found, missingRun(err)
	}
	return volumeRun(row), nil
}

func missingRun(err error) error {
	if err != nil {
		return err
	}
	return webauth.NotFound
}

func (p *page) selected(name string) bool {
	list, _ := p.Form().Get("selectedActions").([]any)
	return slices.Contains(list, any(name))
}

// DeleteBackupRun deletes the files in S3 outside the transaction that checks the request.
func DeleteBackupRun(c *webauth.Context) (*webauth.Response, error) {
	var s schedule
	var execution run
	var copies bool
	_, err := onSchedule(clusternode.Delete, func(p *page, found schedule) (*webauth.Response, error) {
		var err error
		s, copies = found, p.selected("delete_backup_s3")
		execution, err = p.confirmedRun(found, true)
		return nil, err
	})(c)
	if err != nil {
		return nil, err
	}
	fail := func(text string) (*webauth.Response, error) {
		return webshell.AnswerToast(c, webshell.Toast("error", text))
	}
	reads := c.Acting().Context(c)
	if s.database != nil {
		var row *models.ScheduledDatabaseBackupExecution
		if row, err = models.FirstOrFail[models.ScheduledDatabaseBackupExecution](reads, "", "id=$1", execution.id); err == nil {
			err = nodebackup.DeleteDatabaseRun(c, webshell.Jobs(c), row, copies)
		}
	} else {
		var row *models.ScheduledVolumeBackupExecution
		if row, err = models.FirstOrFail[models.ScheduledVolumeBackupExecution](reads, "", "id=$1", execution.id); err == nil {
			err = nodebackup.DeleteVolumeRun(c, webshell.Jobs(c), row, copies)
		}
	}
	if refusal, ok := errors.AsType[backupschedules.Refusal](err); ok {
		return fail(string(refusal))
	}
	if err != nil {
		return fail("Failed to delete backup: " + err.Error())
	}
	return webshell.AnswerToast(c, webshell.Toast("success", "Backup deleted."))
}

// DeleteBackup deletes a schedule, and the files in S3 outside the transaction that checks the request.
func DeleteBackup(c *webauth.Context) (*webauth.Response, error) {
	var s schedule
	var loaded *page
	var copies bool
	_, err := onSchedule(clusternode.Delete, func(p *page, found schedule) (*webauth.Response, error) {
		loaded, s, copies = p, found, p.selected("delete_associated_backups_s3")
		if errs := p.Form().Validate(nil, apiwrite.F("selectedActions", "present|array"), apiwrite.F("selectedActions.*", "string")); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		return nil, p.EnsurePassword(p.Input.String("password"))
	})(c)
	if err != nil {
		return nil, err
	}
	text := "Backup schedule deleted."
	if s.database != nil {
		err = nodebackup.DeleteDatabaseSchedule(c, webshell.Jobs(c), loaded.workload, s.database, copies, "ui")
	} else {
		text = "Storage backup schedule deleted."
		err = nodebackup.DeleteVolumeSchedule(c, webshell.Jobs(c), loaded.workload, s.volume, copies, "ui")
	}
	if err != nil {
		return webshell.AnswerToast(c, webshell.Toast("error", "Could not delete the backup schedule: "+err.Error()))
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", loaded.link(backupsRoute), "toast", webshell.Toast("success", text)))
}
