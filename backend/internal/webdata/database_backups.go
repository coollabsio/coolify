package webdata

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/apiwritedatabases"
	"app/internal/backupschedules"
	"app/internal/backupstorage"
	"app/internal/compose"
	"app/internal/databaseops"
	"app/internal/dockerconf"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/live"
	"app/internal/phptime"
	"app/internal/redaction"
	"app/internal/remote"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webresource"
)

const databaseBackupsPage = "project.database.backup.index"

func registerDatabaseBackups(app *webauth.App, jobs func(*webauth.Context) *live.Deps) {
	app.Handle(databaseBackupsPage, showDatabaseBackups)
	schedule := func(ability string, fn func(*scheduleCall) (*webauth.Response, error)) webauth.Handler {
		return onDatabase(ability, func(p *databasePage) (*webauth.Response, error) {
			s, err := findSchedule(p, p.Context.Params["backup_uuid"])
			if err != nil {
				return nil, err
			}
			if s == nil {
				return nil, webauth.NotFound
			}
			return fn(&scheduleCall{p, s})
		})
	}
	for name, handler := range map[string]webauth.Handler{
		"executions":                 onDatabase("view", listExecutions),
		"executions.download-status": onDatabase("manageBackups", func(p *databasePage) (*webauth.Response, error) { return preparedDownload(p.Context) }),
		"executions.download":        downloadExecution,
		"executions.delete":          deleteExecution(jobs),
		"executions.cleanup-failed":  onDatabase("delete", cleanFailed),
		"executions.cleanup-deleted": onDatabase("delete", cleanDeleted),
		"schedules.create":           onDatabase("manageBackups", createSchedule),
		"custom-type":                onDatabase("update", saveCustomType),
		"schedules.save":             schedule("manageBackups", saveSchedule),
		"schedules.toggle":           schedule("manageBackups", toggleSchedule),
		"schedules.toggle-s3":        schedule("manageBackups", toggleStorage),
		"schedules.now":              schedule("manageBackups", backupNow),
		"schedules.delete":           deleteSchedule(jobs),
	} {
		app.Handle("database.backups."+name, handler)
	}
}

// databasePage is a database with backups on its page. The page of a database of a service or of a Compose application is that
// of the service or application, and its policy decides.
type databasePage struct {
	*webresource.Page
	database *apiwrite.Record
}

func ofService(database *apiwrite.Record) bool { return database.Model.Type == "service_database" }

// openDatabase finds a database in a team of the user, so that the page works after the user changed the team in another tab.
func openDatabase(c *webauth.Context, u *apiwrite.Unit, ability string) (*databasePage, error) {
	uuid := c.Params["uuid"]
	p, err := webresource.OpenUUID(c, u, "database", uuid)
	if missing, ok := errors.AsType[*webauth.Abort](err); ok && missing.Status == http.StatusNotFound {
		part, err := webplace.First(u, "service_database", "id", "uuid=$1 AND deleted_at IS NULL", uuid)
		if err != nil {
			return nil, err
		}
		if part == nil {
			return nil, webauth.NotFound
		}
		return openPart(c, u, part, ability)
	}
	if err != nil {
		return nil, err
	}
	return &databasePage{p, p.Record}, p.Authorize(ability)
}

func openPart(c *webauth.Context, u *apiwrite.Unit, part *apiwrite.Record, ability string) (*databasePage, error) {
	kind, id := "service", part.Raw("service_id")
	if part.Raw("application_id") != nil {
		kind, id = "application", part.Raw("application_id")
	}
	owner, err := webplace.First(u, kind, "id", "id=$1 AND deleted_at IS NULL", id)
	if err != nil {
		return nil, err
	}
	if owner == nil {
		return nil, webauth.NotFound
	}
	p, err := webresource.OpenUUID(c, u, kind, owner.UUID())
	if missing, ok := errors.AsType[*webauth.Abort](err); ok && missing.Status == http.StatusNotFound {
		return nil, webauth.NotFound
	}
	if err != nil {
		return nil, err
	}
	// The policy of the database drops the reason of the policy of its owner.
	allowed, err := p.Can(ability)
	if err == nil && !allowed {
		err = webauth.Forbidden
	}
	return &databasePage{p, part}, err
}

// state is $database->status.
func (p *databasePage) state() (string, error) {
	if ofService(p.database) {
		return p.database.Text("status"), nil
	}
	return p.Status()
}

// supported is $database->isBackupSolutionAvailable().
func (p *databasePage) supported() bool {
	if !ofService(p.database) {
		supported, _ := apiwritedatabases.BackupColumn(p.database)
		return supported
	}
	kind := partType(p.database)
	return !apiwrite.Blank(p.database.Raw("custom_type")) ||
		slices.ContainsFunc([]string{"mysql", "postgres", "postgis", "mariadb", "mongo", "cassandra"}, func(name string) bool { return strings.Contains(kind, name) })
}

// partType is ServiceDatabase::databaseType().
func partType(part *apiwrite.Record) string {
	if custom := part.Raw("custom_type"); !apiwrite.Blank(custom) {
		return "standalone-" + apiwrite.String(custom)
	}
	return compose.DatabaseTypeOfImage(part.Text("image"))
}

// partEngine is ServiceDatabase::backupEngineOfType(), or "".
func partEngine(part *apiwrite.Record) string {
	kind := partType(part)
	for _, engine := range []string{"postgres", "mysql", "mariadb", "cassandra", "mongo"} {
		if strings.Contains(kind, engine) {
			return engine
		}
	}
	return ""
}

// partName is the name of a service database for the user.
func partName(part *apiwrite.Record) string {
	if name := part.Raw("human_name"); apiwrite.Bool(name) {
		return apiwrite.String(name)
	}
	return part.Text("name")
}

// backupsRoute is the page with the schedules of the database.
func (p *databasePage) backupsRoute() string {
	switch p.Type {
	case "service":
		return serviceBackupsPage
	case "application":
		return applicationBackupsPage
	}
	return databaseBackupsPage
}

func inTransaction(c *webauth.Context, fn func(*apiwrite.Unit) (*webauth.Response, error)) (response *webauth.Response, err error) {
	err = c.Write(func(u *apiwrite.Unit) (err error) {
		response, err = fn(u)
		return err
	})
	if reason, ok := errors.AsType[webresource.Unported](err); ok {
		return webauth.Unported(string(reason)), nil
	}
	return response, err
}

func onDatabase(ability string, fn func(*databasePage) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		return inTransaction(c, func(u *apiwrite.Unit) (*webauth.Response, error) {
			p, err := openDatabase(c, u, ability)
			if err != nil {
				return nil, err
			}
			return fn(p)
		})
	}
}

type scheduleCall struct {
	*databasePage
	schedule *backupschedules.Schedule
}

func findSchedule(p *databasePage, uuid string) (*backupschedules.Schedule, error) {
	list, err := p.Unit.List("scheduled_database_backup", "id", "uuid=$1 AND database_type=$2 AND database_id=$3", uuid, p.database.Model.Class, p.database.ID())
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &backupschedules.Schedule{Record: list[0], Database: p.database, Team: p.TeamID, HasTeam: true}, nil
}

// showDatabaseBackups sends the user to the dashboard for a missing project or database, and to the configuration page for a
// database without backups.
func showDatabaseBackups(c *webauth.Context) (*webauth.Response, error) {
	return inTransaction(c, func(u *apiwrite.Unit) (*webauth.Response, error) {
		p, err := webresource.Open(c, u)
		if missing, ok := errors.AsType[*webauth.Abort](err); ok && missing.Status == http.StatusNotFound {
			if strings.Contains(missing.Message, `App\Models\Environment`) {
				return nil, webauth.NotFound
			}
			return c.Redirect(c.RouteURL("dashboard")), nil
		}
		if err != nil {
			return nil, err
		}
		if supported, _ := apiwritedatabases.BackupColumn(p.Record); !supported {
			return c.Redirect(c.RouteURL("project.database.configuration", p.Place.Parameters()...)), nil
		}
		if err := p.Authorize("view"); err != nil {
			return nil, err
		}
		return renderBackups(&databasePage{p, p.Record}, c.Query("schedule"), nil)
	})
}

func renderBackups(p *databasePage, selected string, problems inertia.Props) (*webauth.Response, error) {
	link := func(name string, more ...string) string {
		return p.Path("database.backups."+name, append([]string{"uuid", p.database.UUID()}, more...)...)
	}
	return p.Render("Resource/DatabaseBackups", inertia.P(
		"title", shortened(p.database.Text("name"))+" > Backups | Coolify",
		"layout", inertia.Lazy(func() (any, error) { return webresource.Layout(p.Page, databaseBackupsPage) }),
		"navContext", webresource.NavContext(p.Page),
		"breadcrumbs", inertia.Lazy(func() (any, error) { return webresource.Breadcrumbs(p.Page) }),
		"database", inertia.Lazy(func() (any, error) {
			status, err := p.state()
			return inertia.P("name", p.database.Text("name"), "uuid", p.database.UUID(), "isRunning", strings.HasPrefix(status, "running"),
				"needsCustomType", apiwrite.Bool(p.database.Raw("is_migrated")) && strings.TrimSpace(p.database.Text("custom_type")) == ""), err
		}),
		"can", inertia.Lazy(func() (any, error) { return abilities(p.Page, "update", "manageBackups", "delete") }),
		"schedules", inertia.Lazy(func() (any, error) { return scheduleRows(p) }),
		"executions", inertia.Lazy(func() (any, error) { return executionPage(p, false) }),
		"import", inertia.Lazy(func() (any, error) {
			return inertia.P("url", p.Path("database.import.state", "kind", "database", "uuid", p.database.UUID())), nil
		}),
		"backup", inertia.Lazy(func() (any, error) { return scheduleDialog(p, selected) }),
		"urls", inertia.Lazy(func() (any, error) {
			return inertia.P("create", link("schedules.create"), "customType", link("custom-type"), "backupNow", link("schedules.now", "backup_uuid", "__backup__"),
				"executions", link("executions"), "deleteExecution", link("executions.delete"), "download", link("executions.download"),
				"downloadStatus", link("executions.download-status"), "cleanupFailed", link("executions.cleanup-failed"), "cleanupDeleted", link("executions.cleanup-deleted")), nil
		}),
		"errors", append(inertia.Props{}, problems...),
	))
}

func abilities(p *webresource.Page, names ...string) (inertia.Props, error) {
	props := inertia.Props{}
	for _, name := range names {
		allowed, err := p.Can(name)
		if err != nil {
			return nil, err
		}
		props = props.With(name, allowed)
	}
	return props, nil
}

var storageTypes = map[string]string{"s3": "S3", "sftp": "SFTP", "ftps": "FTPS", "webdav": "WebDAV"}

// storageLabel is the name of a storage with its bucket or type.
func storageLabel(name, kind, bucket string) string {
	if kind == "s3" {
		return name + " (bucket: " + bucket + ")"
	}
	return name + " (" + storageTypes[kind] + ")"
}

func scheduleRows(p *databasePage) ([]inertia.Props, error) {
	// PHP asks for no order. This one keeps the place of a schedule after an update.
	schedules, err := p.Unit.List("scheduled_database_backup", "id", "database_type=$1 AND database_id=$2", p.database.Model.Class, p.database.ID())
	if err != nil {
		return nil, err
	}
	rows := []inertia.Props{}
	for _, schedule := range schedules {
		var count int64
		var status sql.NullString
		var finished sql.NullTime
		err := p.Unit.Tx.QueryRowContext(p, `SELECT (SELECT count(*) FROM scheduled_database_backup_executions WHERE scheduled_database_backup_id=$1),e.status,e.finished_at
 FROM (SELECT 1) one LEFT JOIN LATERAL (SELECT status,finished_at FROM scheduled_database_backup_executions WHERE scheduled_database_backup_id=$1 ORDER BY created_at DESC LIMIT 1) e ON true`,
			schedule.ID()).Scan(&count, &status, &finished)
		if err != nil {
			return nil, err
		}
		storages, err := p.Unit.List("s3_storage", "id", "id IN (SELECT s3_storage_id FROM scheduled_database_backup_s3_storage WHERE scheduled_database_backup_id=$1)", schedule.ID())
		if err != nil {
			return nil, err
		}
		if len(storages) == 0 {
			if storages, err = p.Unit.List("s3_storage", "id", "id=$1", schedule.Raw("s3_storage_id")); err != nil {
				return nil, err
			}
		}
		names, labels := []string{}, []string{}
		for _, storage := range storages {
			names = append(names, storage.Text("name"))
			labels = append(labels, storageLabel(storage.Text("name"), storage.Text("type"), storage.Text("bucket")))
		}
		enabled, toStorage := apiwrite.Bool(schedule.Raw("enabled")), apiwrite.Bool(schedule.Raw("save_s3"))
		label, kind := "Disabled", "neutral"
		if enabled {
			label = "Waiting"
		}
		last := "Never"
		switch status.String {
		case "running":
			label, kind, last = "In progress", "warning", "Running now"
		case "success":
			label, kind = "Success", "success"
		case "failed":
			label, kind = "Failed", "error"
		}
		if finished.Valid {
			last = phptime.Ago(finished.Time, p.App.Now())
		}
		var tooltip any
		if toStorage && len(labels) > 0 {
			tooltip = "S3 storage: " + strings.Join(labels, ", ")
		}
		rows = append(rows, inertia.P("uuid", schedule.UUID(), "frequency", schedule.Text("frequency"), "enabled", enabled, "hasLatest", apiwrite.Bool(status.String),
			"statusLabel", label, "statusType", kind, "s3", inertia.P("enabled", toStorage, "names", names, "tooltip", tooltip), "lastRun", last, "executionsCount", count))
	}
	return rows, nil
}

// serverTimezone is the time zone of the server of the database.
func serverTimezone(p *webresource.Page) (zone string, found bool, err error) {
	host, err := p.Host()
	if err != nil || host == nil {
		return "", false, err
	}
	var stored sql.NullString
	err = p.Unit.Tx.QueryRowContext(p, "SELECT server_timezone FROM server_settings WHERE server_id=$1", host.ID).Scan(&stored)
	if noRows(err) {
		return "", false, nil
	}
	return stored.String, stored.Valid, err
}

func scheduleDialog(p *databasePage, uuid string) (any, error) {
	if uuid == "" {
		return nil, nil
	}
	s, err := findSchedule(p, uuid)
	if err != nil || s == nil {
		return nil, err
	}
	zone, found, err := serverTimezone(p.Page)
	if err != nil {
		return nil, err
	}
	if !found {
		zone = "Instance timezone"
	}
	status, err := p.state()
	if err != nil {
		return nil, err
	}
	manage, err := p.Can("manageBackups")
	if err != nil {
		return nil, err
	}
	remove, err := p.Can("delete")
	if err != nil {
		return nil, err
	}
	storage, err := downloadStorage(p.Context)
	if err != nil {
		return nil, err
	}
	props, err := s.Props(p.Unit, zone, status, manage, remove, storage != 0)
	if err != nil {
		return nil, err
	}
	link := func(name string) string {
		return p.Path("database.backups.schedules."+name, "uuid", p.database.UUID(), "backup_uuid", s.UUID())
	}
	return append(props, inertia.P("selection", selection(p.database), "deleteCheckboxes", []inertia.Props{
		inertia.P("id", "delete_associated_backups_locally", "label", "All backups will be permanently deleted from local storage."),
		inertia.P("id", "delete_associated_backups_s3", "label", "All backups will be permanently deleted (associated with this backup job) from every S3 storage of this schedule."),
	}, "urls", inertia.P("schedule", link("save"), "toggle", link("toggle"), "toggleS3", link("toggle-s3"), "backupNow", link("now"), "delete", link("delete"),
		"storages", p.Path("storage.index")))...), nil
}

// selection tells how the user names the databases of the backup.
func selection(database *apiwrite.Record) any {
	input := func(label, helper string) inertia.Props {
		return inertia.P("kind", "input", "label", label, "helper", helper)
	}
	list := func(helper string) inertia.Props {
		return inertia.P("kind", "list", "label", "Databases to back up", "helper", helper)
	}
	if ofService(database) {
		switch partEngine(database) {
		case "postgres", "mysql", "mariadb":
			return list("Add one or more database names. Leave empty to back up the database that the container env names.")
		case "cassandra":
			return input("Keyspaces to back up", "Comma-separated keyspace names. Leave empty to back up every keyspace except the system keyspaces.")
		}
		return nil
	}
	switch strings.TrimPrefix(database.Model.Type, "standalone_") {
	case "postgresql", "mysql", "mariadb":
		return list("Add one or more database names. Leave empty to include the default database.")
	case "mongodb":
		return input("Databases to include", "Use database:collection1,collection2|database2 to exclude selected collections. Leave empty to include all databases and collections.")
	case "clickhouse":
		return input("Databases to back up", "Comma-separated database names. Leave empty to include the default database.")
	case "influxdb":
		return input("Bucket to back up", "The InfluxDB bucket name. Leave empty to back up the default bucket.")
	case "sqlite":
		return input("Database files to back up", "Comma-separated file names inside the data volume. Leave empty to back up every configured file.")
	}
	return nil
}

var executionOrders = map[string]string{
	"schedule": "(SELECT frequency FROM scheduled_database_backups b WHERE b.id=e.scheduled_database_backup_id) %s,e.created_at DESC",
	"status":   "e.status %s,e.created_at DESC", "started": "e.created_at %s", "size": "CAST(NULLIF(e.size,'') AS BIGINT) %s,e.created_at DESC",
}

type execution struct {
	id                      int64
	uuid, frequency, status string
	created, updated        time.Time
	finished                sql.NullTime
	size, message, file     sql.NullString
	deleted                 sql.NullBool
	names, labels           []string
	copies                  bool
}

func listExecutions(p *databasePage) (*webauth.Response, error) {
	page, err := executionPage(p, true)
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, page)
}

// executionPage is one page of the executions of every schedule. asked reads the page, its size and its order from the query.
func executionPage(p *databasePage, asked bool) (inertia.Props, error) {
	size, number, sort := int64(10), int64(1), "started_desc"
	if asked {
		if value := apiwrite.Int(p.Query("perPage")); value != 0 {
			size = max(1, min(100, value))
		}
		number = max(1, apiwrite.Int(p.Query("page")))
		column, direction, _ := strings.Cut(p.Query("sort"), "_")
		if executionOrders[column] != "" && (direction == "asc" || direction == "desc") {
			sort = p.Query("sort")
		}
	}
	class, id := p.database.Model.Class, p.database.ID()
	var total int64
	if err := p.Unit.Tx.QueryRowContext(p, "SELECT count(*) FROM scheduled_database_backup_executions WHERE "+backupschedules.Executions, class, id).Scan(&total); err != nil {
		return nil, err
	}
	last := max(1, (total+size-1)/size)
	number = min(number, last)
	column, direction, _ := strings.Cut(sort, "_")
	list, err := executions(p, fmt.Sprintf(executionOrders[column], direction), size, (number-1)*size)
	if err != nil {
		return nil, err
	}
	zone, _, err := serverTimezone(p.Page)
	if err != nil {
		return nil, err
	}
	readable := false
	// The policy of a service database has no viewSensitive, so PHP hides its output from everyone.
	if !ofService(p.database) {
		if readable, err = p.Can("viewSensitive"); err != nil {
			return nil, err
		}
	}
	var secrets redaction.Secrets
	if readable && len(list) > 0 {
		resource, err := redaction.Load(p, p.Unit.Tx, class, id)
		if err != nil {
			return nil, err
		}
		if secrets, err = resource.LogSecretsWith(redaction.LogOptions{SkipRemote: true}); err != nil {
			return nil, err
		}
	}
	rows := []inertia.Props{}
	for _, e := range list {
		rows = append(rows, e.props(p, zone, readable, secrets))
	}
	from, to := int64(0), int64(0)
	if len(rows) > 0 {
		from = (number-1)*size + 1
		to = from + int64(len(rows)) - 1
	}
	storage, err := downloadStorage(p.Context)
	return inertia.P("rows", rows, "total", total, "from", from, "to", to, "currentPage", number, "lastPage", last, "perPage", size, "sort", sort, "s3Downloads", storage != 0), err
}

func executions(p *databasePage, order string, limit, offset int64) (list []*execution, err error) {
	class, id := p.database.Model.Class, p.database.ID()
	rows, err := p.Unit.Tx.QueryContext(p, `SELECT e.id,e.uuid,coalesce(b.frequency,''),coalesce(e.status,''),e.created_at,e.updated_at,e.finished_at,e.size,e.message,e.filename,e.local_storage_deleted
 FROM scheduled_database_backup_executions e JOIN scheduled_database_backups b ON b.id=e.scheduled_database_backup_id WHERE b.database_type=$1 AND b.database_id=$2 ORDER BY `+order+`,e.id DESC LIMIT $3 OFFSET $4`, class, id, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found, keys := map[int64]*execution{}, []int64{}
	for rows.Next() {
		e := &execution{names: []string{}}
		if err := rows.Scan(&e.id, &e.uuid, &e.frequency, &e.status, &e.created, &e.updated, &e.finished, &e.size, &e.message, &e.file, &e.deleted); err != nil {
			return nil, err
		}
		list, found[e.id], keys = append(list, e), e, append(keys, e.id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	copies, err := p.Unit.Tx.QueryContext(p, `SELECT r.execution_id,coalesce(s.name,''),coalesce(s.type,''),coalesce(s.bucket,''),coalesce(s.team_id=$2,false),coalesce(`+backupstorage.LiveCopy+`,false)
 FROM database_backup_s3_replicas r LEFT JOIN s3_storages s ON s.id=r.s3_storage_id WHERE r.execution_id=ANY($1) ORDER BY r.id`, keys, p.TeamID)
	if err != nil {
		return nil, err
	}
	defer copies.Close()
	for copies.Next() {
		var key int64
		var name, kind, bucket string
		var own, live bool
		if err := copies.Scan(&key, &name, &kind, &bucket, &own, &live); err != nil {
			return nil, err
		}
		label := "Unavailable"
		if own {
			label = storageLabel(name, kind, bucket)
		} else {
			name = label
		}
		e := found[key]
		e.names, e.labels, e.copies = append(e.names, name), append(e.labels, label), e.copies || live
	}
	return list, copies.Err()
}

var executionKinds = map[string]string{"success": "success", "failed": "error", "running": "warning"}

func (e *execution) props(p *databasePage, zone string, readable bool, secrets redaction.Secrets) inertia.Props {
	now, finished := p.App.Now(), e.updated
	if e.finished.Valid {
		finished = e.finished.Time
	}
	kind := executionKinds[e.status]
	if kind == "" {
		kind = "neutral"
	}
	var tooltip, running, message, file, link any
	if text := strings.Join(e.labels, ", "); text != "" {
		tooltip = "S3 storage: " + text
	}
	if e.status == "running" {
		running = phptime.Duration(e.created, now)
	}
	if readable && e.message.Valid {
		message = secrets.Redact(e.message.String)
	}
	if strings.TrimSpace(e.file.String) != "" {
		file = e.file.String
	}
	if e.status == "success" && (!e.deleted.Bool || e.copies) {
		link = p.RouteURL("download.backup", "executionId", strconv.FormatInt(e.id, 10))
	}
	size := "-"
	if apiwrite.Bool(e.size.String) {
		size = formatBytes(apiwrite.Int(e.size.String))
	}
	return inertia.P("id", e.id, "uuid", e.uuid, "schedule", e.frequency, "s3Names", e.names, "s3Tooltip", tooltip, "status", e.status, "statusLabel", apiwrite.Headline(e.status),
		"statusType", kind, "startedAt", phptime.InServerZone(e.created, zone), "startedAgo", phptime.Ago(e.created, now), "finishedAt", phptime.InServerZone(finished, zone),
		"finishedAgo", phptime.Ago(finished, now), "duration", phptime.Duration(e.created, finished), "runningFor", running, "size", size, "message", message, "filename", file,
		"localStorageDeleted", e.deleted.Bool, "hasLiveS3Copies", e.copies, "downloadUrl", link)
}

func (s *scheduleCall) flash(kind, text string) {
	s.Flash("toast", map[string]any{"type": kind, "title": strings.ToUpper(kind[:1]) + kind[1:], "description": webresource.E(text)})
}

// answerSchedule shows the page again with a toast and the dialog of the schedule.
func (s *scheduleCall) answerSchedule(kind, text string, problems inertia.Props) (*webauth.Response, error) {
	s.flash(kind, text)
	path := s.Path(s.backupsRoute(), s.Place.Parameters()...)
	// Another page can send the form too, for example an old tab. Its query does not belong to this page.
	if sender, err := url.Parse(s.R.Header.Get("Referer")); err != nil || sender.Path != path {
		s.R.Header.Del("Referer")
	}
	s.RenderAs(path)
	switch s.Type {
	case "service":
		return renderServiceBackups(s.Page, s.schedule.UUID(), problems)
	case "application":
		return renderApplicationBackups(s.Page, s.schedule.UUID(), problems)
	}
	return renderBackups(s.databasePage, s.schedule.UUID(), problems)
}

// scheduleReason is the message of an exception of the actions of a schedule.
func scheduleReason(err error) (string, bool) {
	if refused, ok := errors.AsType[backupschedules.Refusal](err); ok {
		return string(refused), true
	}
	if refused, ok := errors.AsType[backupschedules.InvalidStorage](err); ok {
		return string(refused), true
	}
	return "", false
}

func (s *scheduleCall) answerError(err error) (*webauth.Response, error) {
	text, ok := scheduleReason(err)
	if !ok {
		return nil, err
	}
	var problems inertia.Props
	if _, ok := errors.AsType[backupschedules.InvalidStorage](err); ok {
		problems = inertia.P("s3_storage_ids", text)
	}
	return s.answerSchedule("error", text, problems)
}

func saveSchedule(s *scheduleCall) (*webauth.Response, error) {
	return s.save(backupschedules.Input(s.Form()))
}

func (s *scheduleCall) save(input *apiwrite.Map) (*webauth.Response, error) {
	changed, err := s.schedule.Save(s.Unit, input, func() (bool, error) {
		access, err := s.AccessTo(apiwrite.Int(s.schedule.Raw("team_id")))
		return err == nil && access.Allows("write", "", "", ""), err
	})
	if err != nil {
		return s.answerError(err)
	}
	if len(changed) > 0 {
		if err := s.Unit.Audit("ui.database.backup_schedule_updated", s.schedule.AuditContext("changed_fields", changed)); err != nil {
			return nil, err
		}
	}
	return s.answerSchedule("success", "Backup updated successfully.", nil)
}

func toggleSchedule(s *scheduleCall) (*webauth.Response, error) {
	enabled, err := s.schedule.Toggle(s.Unit)
	if err != nil {
		return nil, err
	}
	if enabled {
		return s.answerSchedule("success", "Backup enabled.", nil)
	}
	return s.answerSchedule("success", "Backup disabled.", nil)
}

func toggleStorage(s *scheduleCall) (*webauth.Response, error) {
	input := backupschedules.Input(s.Form())
	if err := s.schedule.SwitchStorage(s.Unit, input); err != nil {
		return s.answerError(err)
	}
	return s.save(input)
}

func backupNow(s *scheduleCall) (*webauth.Response, error) {
	status, err := s.state()
	if err != nil {
		return nil, err
	}
	kind, text := "success", "Backup queued. It will be available in a few minutes."
	if err := s.schedule.Queue(s.Unit, status); err != nil {
		refused, ok := scheduleReason(err)
		if !ok {
			return nil, err
		}
		kind, text = "error", refused
	}
	if s.R.Header.Get("X-Inertia") == "" {
		return webresource.Toasts(s.Context, nil, toast(kind, webresource.E(text)))
	}
	if kind == "success" && s.Type != "database" {
		s.flash(kind, text)
		return s.Redirect(s.RouteURL(s.backupsRoute(), s.Place.Parameters()...)), nil
	}
	return s.answerSchedule(kind, text, nil)
}

func createSchedule(p *databasePage) (*webauth.Response, error) {
	if ofService(p.database) && (!p.supported() || apiwrite.Bool(p.database.Raw("is_removed_from_compose"))) {
		return fieldError(p.Context, "selectedDatabaseUuid", "Select a database of this resource that supports scheduled backups.")
	}
	if !p.supported() {
		return webresource.Error(p.Context, "Scheduled backups are not supported for this database type.")
	}
	frequency, ok := p.Form().Get("frequency").(string)
	if !ok || strings.TrimSpace(frequency) == "" {
		return webresource.Error(p.Context, "The frequency field is required.")
	}
	if !apiwrite.ValidateCron(frequency) {
		return webresource.Error(p.Context, "Invalid Cron / Human expression.")
	}
	s, err := backupschedules.Create(p.Unit, p.database, p.TeamID, frequency, p.Type == "service" && p.Record.Text("service_type") == "odoo")
	if err != nil {
		return nil, err
	}
	query := "?backup_uuid="
	if p.Type == "database" {
		query = "?schedule="
	}
	return p.JSON(http.StatusOK, inertia.P("redirect", p.Path(p.backupsRoute(), p.Place.Parameters()...)+query+s.UUID()))
}

func saveCustomType(p *databasePage) (*webauth.Response, error) {
	if errs := p.Form().Validate(nil, apiwrite.F("custom_type", "required|string|in:mysql,mariadb,postgresql,mongodb")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if !ofService(p.database) {
		// Only the databases of services have the column. PHP shows the SQL error.
		return webresource.Error(p.Context, "Only a database of a service can have a custom type.")
	}
	if err := p.database.Set("custom_type", p.Form().Get("custom_type")); err != nil {
		return nil, err
	}
	if err := p.Unit.Save(p.database); err != nil {
		return nil, err
	}
	return webresource.Success(p.Context, "Database type set.")
}

func cleanFailed(p *databasePage) (*webauth.Response, error) {
	if err := backupschedules.Clean(p.Unit, p.database); err != nil {
		return nil, err
	}
	return webresource.Success(p.Context, "Failed backups cleaned up.")
}

func plainToast(c *webauth.Context, kind, title, text string) (*webauth.Response, error) {
	return c.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", kind, "title", title, "description", text)))
}

func cleanDeleted(p *databasePage) (*webauth.Response, error) {
	count, err := backupschedules.CleanDeleted(p.Unit, p.database)
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return plainToast(p.Context, "info", "Info", "No backup entries found that are deleted from local storage.")
	}
	return plainToast(p.Context, "success", "Success", "Cleaned up "+strconv.FormatInt(count, 10)+" backup entries deleted from local storage.")
}

// findExecution finds an execution of the database.
func findExecution(p *databasePage, uuid any) (*apiwrite.Record, error) {
	text, ok := uuid.(string)
	if !ok {
		return nil, webauth.NotFound
	}
	list, err := p.Unit.List("scheduled_database_backup_execution", "id", backupschedules.Executions+" AND uuid=$3", p.database.Model.Class, p.database.ID(), text)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, webauth.NotFound
	}
	return list[0], nil
}

// serverOfPage loads the server for commands, or nil when it is gone.
func serverOfPage(p *webresource.Page) (*remote.Server, error) {
	host, err := p.Host()
	if err != nil || host == nil {
		return nil, err
	}
	server, err := remote.LoadServer(p, p.App.DB, host.ID)
	if errors.Is(err, remote.ErrServerNotFound) {
		return nil, nil
	}
	return server, err
}

func notDeleted(c *webauth.Context, err error) (*webauth.Response, error) {
	return c.JSON(http.StatusInternalServerError, inertia.P("message", "Failed to delete backup: "+err.Error()))
}

// deleteExecution asks for the password, then deletes the files outside the transaction.
func deleteExecution(jobs func(*webauth.Context) *live.Deps) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		var id int64
		var server *remote.Server
		response, err := inTransaction(c, func(u *apiwrite.Unit) (*webauth.Response, error) {
			p, err := openDatabase(c, u, "delete")
			if err != nil {
				return nil, err
			}
			form := c.Form()
			if errs := form.Validate(nil, apiwrite.F("executionUuid", "required|string"), apiwrite.F("selectedActions", "array")); errs.Any() {
				return nil, webauth.Errors(errs)
			}
			if err := c.EnsurePassword(form.Text("password")); err != nil {
				return nil, err
			}
			execution, err := findExecution(p, form.Get("executionUuid"))
			if err != nil {
				return nil, err
			}
			id = execution.ID()
			server, err = serverOfPage(p.Page)
			return nil, err
		})
		if response != nil || err != nil {
			return response, err
		}
		files := &backupschedules.Files{Deps: jobs(c), Server: server}
		if err := files.DeleteExecution(c, id, chosen(c, "delete_backup_s3")); err != nil {
			return notDeleted(c, err)
		}
		return plainToast(c, "success", "Success", "Backup deleted.")
	}
}

// chosen tells whether the user selected a checkbox of the confirmation dialog.
func chosen(c *webauth.Context, name string) bool {
	switch list := c.Form().Get("selectedActions").(type) {
	case string:
		return list == name
	case []any:
		return slices.Contains(list, any(name))
	case *apiwrite.Map:
		return slices.ContainsFunc(list.Keys(), func(key string) bool { return list.Get(key) == any(name) })
	}
	return false
}

func deleteSchedule(jobs func(*webauth.Context) *live.Deps) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		var s *backupschedules.Schedule
		var server *remote.Server
		var page string
		response, err := inTransaction(c, func(u *apiwrite.Unit) (*webauth.Response, error) {
			p, err := openDatabase(c, u, "delete")
			if err != nil {
				return nil, err
			}
			if s, err = findSchedule(p, c.Params["backup_uuid"]); err != nil {
				return nil, err
			}
			if s == nil {
				return nil, webauth.NotFound
			}
			if errs := c.Form().Validate(nil, apiwrite.F("selectedActions", "array")); errs.Any() {
				return nil, webauth.Errors(errs)
			}
			if err := c.EnsurePassword(c.Form().Text("password")); err != nil {
				return nil, err
			}
			page = p.Path(p.backupsRoute(), p.Place.Parameters()...)
			server, err = serverOfPage(p.Page)
			return nil, err
		})
		if response != nil || err != nil {
			return response, err
		}
		files := &backupschedules.Files{Deps: jobs(c), Server: server}
		if err := files.DeleteSchedule(c, s.ID(), chosen(c, "delete_associated_backups_locally"), chosen(c, "delete_associated_backups_s3")); err != nil {
			return notDeleted(c, err)
		}
		if err := c.Write(func(u *apiwrite.Unit) error { return u.Audit("ui.database.backup_schedule_deleted", s.AuditContext()) }); err != nil {
			return nil, err
		}
		return c.JSON(http.StatusOK, inertia.P("redirect", page))
	}
}

// downloadExecution gives the link of a backup, or prepares a copy of a large file in the storage for downloads. It looks at
// the file of the server outside the transaction.
func downloadExecution(c *webauth.Context) (*webauth.Response, error) {
	var execution *apiwrite.Record
	var server *remote.Server
	response, err := inTransaction(c, func(u *apiwrite.Unit) (*webauth.Response, error) {
		p, err := openDatabase(c, u, "manageBackups")
		if err != nil {
			return nil, err
		}
		if execution, err = findExecution(p, c.Form().Get("executionUuid")); err != nil {
			return nil, err
		}
		if !apiwrite.Bool(execution.Raw("local_storage_deleted")) {
			server, err = serverOfPage(p.Page)
		}
		return nil, err
	})
	if response != nil || err != nil {
		return response, err
	}
	link := c.RouteURL("download.backup", "executionId", strconv.FormatInt(execution.ID(), 10))
	response, err = prepareDownload(c, server, execution.Text("filename"), link)
	if response == nil && err == nil {
		return c.JSON(http.StatusTooManyRequests, inertia.P("message", tooManyDownloads))
	}
	return response, err
}

const tooManyDownloads = "Too many downloads are in progress. Wait for them to finish, then try again."

// prepareDownload answers with the link, or starts a copy of a large file to the storage for downloads. It gives nil when the user
// has too many downloads. server is nil when the server has no copy.
func prepareDownload(c *webauth.Context, server *remote.Server, file, link string) (*webauth.Response, error) {
	id, name, response, err := startDownload(c, server, file, link)
	if id == "" {
		return response, err
	}
	return webresource.Toasts(c, inertia.P("downloadId", id), webresource.Toast{Type: "info", Title: "Info", Text: webresource.E("Preparing " + name + ". The download starts when it is ready.")})
}

// startDownload is prepareDownload without the answer for a started copy: id is empty when it did not start one.
func startDownload(c *webauth.Context, server *remote.Server, file, link string) (id, name string, response *webauth.Response, err error) {
	storage, err := downloadStorage(c)
	if err != nil {
		return "", "", nil, err
	}
	size := int64(-1)
	if storage != 0 && server != nil && strings.TrimSpace(file) != "" {
		if size, err = hostFileSize(c, server, file); err != nil {
			return "", "", nil, err
		}
	}
	if size < 0 || size > maxS3Download {
		response, err = c.JSON(http.StatusOK, inertia.P("url", link))
		return "", "", response, err
	}
	cache, err := cacheOf(c)
	if err != nil {
		return "", "", nil, err
	}
	id = databaseops.UUID()
	if ok, err := reserve(c, cache, id); err != nil || !ok {
		return "", "", nil, err
	}
	name = file[strings.LastIndex(strings.TrimRight(file, "/"), "/")+1:]
	if err := c.App.Write.Queue.Push(c, handoff.Job{Class: `App\Jobs\PrepareFileDownloadJob`, Args: handoff.Args{"downloadId": id, "userId": c.User.ID,
		"serverId": server.ID, "container": nil, "path": file, "isDir": false, "downloadName": name, "s3StorageId": storage}}); err != nil {
		return "", "", nil, err
	}
	return id, name, nil, nil
}

// hostFileSize is FileDownloadStorageService::hostFileSize(), or -1.
func hostFileSize(c *webauth.Context, server *remote.Server, file string) (int64, error) {
	if err := dockerconf.ShellSafePath(file, "download path"); err != nil {
		return -1, err
	}
	quoted := remote.Quote(file)
	out, err := c.App.Write.Remote.Run(c, server, []string{"sh -c " + remote.Quote("if [ -f "+quoted+" ]; then stat -L -c %s "+quoted+"; fi")}, remote.Opts{})
	if err != nil {
		return -1, err
	}
	if text := strings.TrimSpace(out.Text); onlyDigits.MatchString(text) {
		return strconv.ParseInt(text, 10, 64)
	}
	return -1, nil
}

var uuidText = regexp.MustCompile(`\A[\da-fA-F]{8}-[\da-fA-F]{4}-[\da-fA-F]{4}-[\da-fA-F]{4}-[\da-fA-F]{12}\z`)

// preparedDownload gives the result of a prepared download once, to the user who asked for it.
func preparedDownload(c *webauth.Context) (*webauth.Response, error) {
	id := c.Query("id")
	if !uuidText.MatchString(id) {
		return c.JSON(http.StatusOK, inertia.P("status", "pending"))
	}
	cache, err := cacheOf(c)
	if err != nil {
		return nil, err
	}
	key := "file-browser-s3-download:" + id
	result, err := cache.GetValue(c, key)
	if err != nil {
		return nil, err
	}
	if user, ok := result.Get("user_id").Integer(); !ok || user != c.User.ID {
		return c.JSON(http.StatusOK, inertia.P("status", "pending"))
	}
	if err := cache.Forget(c, key); err != nil {
		return nil, err
	}
	if status, _ := result.Get("status").Str(); status == "ready" {
		return c.JSON(http.StatusOK, inertia.P("status", "ready", "url", textOrNil(result, "url")))
	}
	return c.JSON(http.StatusOK, inertia.P("status", "failed", "message", textOrNil(result, "message")))
}
