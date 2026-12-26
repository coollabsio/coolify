package backups

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"

	"app/handlers/web/resourcepage"
	"app/internal/apiwrite"
	"app/internal/backupschedules"
	"app/internal/backupstorage"
	"app/internal/inertia"
	"app/internal/live"
	"app/internal/phptime"
	"app/internal/webauth"
	"app/internal/webdownload"
	"app/internal/webplace"
	"app/internal/webresource"
)

const (
	applicationBackupsPage = "project.application.backup.index"
	serviceBackupsPage     = "project.service.volume-backups.index"
	volumePrefixes         = "project.application.backup. project.service.volume-backups."
)

func RegisterVolumeBackups(app *webauth.App, jobs func(*webauth.Context) *live.Deps) {
	app.Handle(applicationBackupsPage, webresource.Action("view", ShowApplicationBackups))
	app.Handle(serviceBackupsPage, webresource.Action("view", func(p *webresource.Page) (*webauth.Response, error) {
		return renderServiceBackups(p, p.Query("backup_uuid"), nil)
	}))
	for _, section := range []string{"show", "executions", "danger"} {
		app.Handle("project.application.backup."+section, OnVolume("view", ShowApplicationBackup))
		app.Handle("project.service.volume-backups."+section, OnVolume("view", func(v *volumeCall) (*webauth.Response, error) {
			return v.redirectService(serviceBackupsPage, v.Place.Parameters()...), nil
		}))
	}
	for _, name := range []string{"backups", "backup.show", "backup.executions", "backup.danger"} {
		app.Handle("project.service.database."+name, webresource.Action("view", ShowServiceDatabase))
	}
	for name, handler := range map[string]webauth.Handler{
		"create":           webresource.Action("manageBackups", CreateVolumeSchedule),
		"settings":         OnVolume("manageBackups", SaveVolumeSchedule),
		"toggle":           OnVolume("manageBackups", ToggleVolumeSchedule),
		"toggle-s3":        OnVolume("manageBackups", ToggleVolumeStorage),
		"run":              OnVolume("manageBackups", RunVolumeBackup),
		"destroy":          DeleteVolumeSchedule(jobs),
		"cleanup-failed":   OnVolume("delete", CleanVolumeFailed),
		"cleanup-deleted":  OnVolume("delete", CleanVolumeDeleted),
		"retry":            OnVolume("manageBackups", RetryVolumeRecovery),
		"delete-execution": DeleteVolumeExecution(jobs),
		"download":         DownloadVolumeExecution,
	} {
		for _, prefix := range strings.Fields(volumePrefixes) {
			app.Handle(prefix+name, handler)
		}
	}
	app.Handle("project.service.volume-backups.run-schedule", webresource.Action("view", RunServiceSchedule))
	app.Handle("resource.volume-backups.executions", OnResource("view", ListVolumeExecutions))
	app.Handle("resource.volume-backups.download-status", OnResource("manageBackups", func(p *webresource.Page) (*webauth.Response, error) { return preparedDownload(p.Context) }))
	app.Handle("resource.volume-backups.service-executions", OnResource("view", ListResourceExecutions))
	app.Handle("resource.volume-backups.service-executions.download", DownloadResourceExecution)
}

// OnResource opens the application or service of a polled route in any team of the user.
func OnResource(ability string, fn func(*webresource.Page) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		return inTransaction(c, func(u *apiwrite.Unit) (*webauth.Response, error) {
			p, err := webresource.OpenUUID(c, u, c.Params["type"], c.Params["uuid"])
			if err != nil {
				return nil, err
			}
			if err := p.Authorize(ability); err != nil {
				return nil, err
			}
			return fn(p)
		})
	}
}

type volumeCall struct {
	*webresource.Page
	*backupschedules.Volume
}

func findVolume(p *webresource.Page, uuid string) (*volumeCall, error) {
	v, err := backupschedules.FindVolume(p.Unit, p.Record, p.TeamID, uuid)
	if err == nil && v == nil {
		err = webauth.Missing("ScheduledVolumeBackup")
	}
	return &volumeCall{p, v}, err
}

// openVolume finds the schedule of the route after the policy view, and then checks the ability.
func openVolume(c *webauth.Context, u *apiwrite.Unit, ability string) (*volumeCall, error) {
	p, err := webresource.Open(c, u)
	if err != nil {
		return nil, err
	}
	if err := p.Authorize("view"); err != nil {
		return nil, err
	}
	v, err := findVolume(p, c.Params["backup_uuid"])
	if err != nil {
		return nil, err
	}
	return v, p.Authorize(ability)
}

func OnVolume(ability string, fn func(*volumeCall) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		return inTransaction(c, func(u *apiwrite.Unit) (*webauth.Response, error) {
			v, err := openVolume(c, u, ability)
			if err != nil {
				return nil, err
			}
			return fn(v)
		})
	}
}

// redirectService keeps ?ui=svelte, as PHP does.
func redirectService(p *webresource.Page, route string, parameters ...string) *webauth.Response {
	url := p.RouteURL(route, parameters...)
	if p.Query("ui") == "svelte" {
		url += "?ui=svelte"
	}
	return p.Redirect(url)
}

func (v *volumeCall) redirectService(route string, parameters ...string) *webauth.Response {
	return redirectService(v.Page, route, parameters...)
}

// ShowServiceDatabase sends the old pages of a service database to the backups of the service.
func ShowServiceDatabase(p *webresource.Page) (*webauth.Response, error) {
	part, err := webplace.First(p.Unit, "service_database", "id", "service_id=$1 AND uuid=$2 AND deleted_at IS NULL", p.Record.ID(), p.Params["stack_service_uuid"])
	if err != nil {
		return nil, err
	}
	if part == nil {
		return redirectService(p, "project.service.configuration", p.Place.Parameters()...), nil
	}
	d := &DatabasePage{p, part}
	if !d.Supported() && !apiwrite.Bool(part.Raw("is_migrated")) {
		return redirectService(p, "project.service.index", p.Place.Parameters("stack_service_uuid", part.UUID())...), nil
	}
	if uuid := p.Params["backup_uuid"]; uuid != "" {
		if s, err := findSchedule(d, uuid); err != nil || s == nil {
			return nil, missing(err)
		}
	}
	return redirectService(p, serviceBackupsPage, p.Place.Parameters()...), nil
}

func missing(err error) error {
	if err != nil {
		return err
	}
	return webauth.NotFound
}

// backupsFrame are the props of the frame on each backups page.
func backupsFrame(p *webresource.Page, route string) (inertia.Props, error) {
	resource, err := p.ResourceProp()
	return inertia.P("title", resourcepage.Shortened(p.Record.Text("name"))+" > Backups | Coolify", "resource", resource,
		"layout", inertia.Lazy(func() (any, error) { return webresource.Layout(p, route) }), "navContext", webresource.NavContext(p),
		"breadcrumbs", inertia.Lazy(func() (any, error) { return webresource.Breadcrumbs(p) })), err
}

func searchText(p *webresource.Page) string {
	if p.R.Method == http.MethodGet || p.R.Method == http.MethodHead {
		return p.Query("search")
	}
	return p.Form().Text("search")
}

func ShowApplicationBackups(p *webresource.Page) (*webauth.Response, error) {
	// An archive site has no backups page.
	if apiwrite.Bool(p.Record.Raw("is_archive_source")) {
		return p.Redirect(p.RouteURL("project.application.configuration", p.Place.Parameters()...)), nil
	}
	return renderApplicationBackups(p, p.Query("backup_uuid"), nil)
}

// parts are the service databases of a service or a Compose application.
func parts(p *webresource.Page) ([]*apiwrite.Record, error) {
	return p.Unit.List("service_database", "id", p.Type+"_id=$1 AND deleted_at IS NULL", p.Record.ID())
}

func partOptions(databases []*apiwrite.Record, keep func(*DatabasePage) bool, p *webresource.Page) []inertia.Props {
	options := []inertia.Props{}
	for _, database := range databases {
		if keep(&DatabasePage{p, database}) {
			options = append(options, inertia.P("value", database.UUID(), "label", partName(database)))
		}
	}
	return options
}

// createForms are the props of the dialogs for a new schedule, or nil for a user who cannot manage backups.
func createForms(p *webresource.Page, databases []*apiwrite.Record, manage bool) (volume, database any, err error) {
	if !manage {
		return nil, nil, nil
	}
	options := partOptions(databases, func(d *DatabasePage) bool {
		return d.Supported() && !apiwrite.Bool(d.Database.Raw("is_removed_from_compose"))
	}, p)
	if len(options) > 0 {
		database = inertia.P("options", options, "url", p.Path("database.backups.schedules.create", "uuid", "__database__"))
	}
	volume, err = VolumeForm(p)
	return volume, database, err
}

func executionLinks(p *webresource.Page) inertia.Props {
	link := func(name string) string {
		return p.Path("resource.volume-backups."+name, "type", p.Type, "uuid", p.Record.UUID())
	}
	return inertia.P("list", link("service-executions"), "download", link("service-executions.download"), "downloadStatus", link("download-status"))
}

// partSchedule is the dialog of a schedule of a database of the resource. found is false without such a schedule.
func partSchedule(p *webresource.Page, databases []*apiwrite.Record, uuid string) (props any, found bool, err error) {
	for _, database := range databases {
		d := &DatabasePage{p, database}
		if s, err := findSchedule(d, uuid); err != nil {
			return nil, false, err
		} else if s == nil {
			continue
		}
		dialog, err := scheduleDialog(d, uuid)
		if err != nil {
			return nil, false, err
		}
		return append(dialog.(inertia.Props), inertia.P("databaseName", partName(database))...), true, nil
	}
	return nil, false, nil
}

func renderApplicationBackups(p *webresource.Page, selected string, problems inertia.Props) (*webauth.Response, error) {
	frame, err := backupsFrame(p, applicationBackupsPage)
	if err != nil {
		return nil, err
	}
	manage, err := p.Can("manageBackups")
	if err != nil {
		return nil, err
	}
	databases, err := parts(p)
	if err != nil {
		return nil, err
	}
	volume, database, err := createForms(p, databases, manage)
	if err != nil {
		return nil, err
	}
	return p.Render("Resource/ApplicationBackups", append(frame, inertia.P(
		"search", searchText(p), "isCompose", p.Record.Text("build_pack") == "dockercompose",
		"backups", inertia.Lazy(func() (any, error) { return backupRows(p) }),
		"create", volume, "databaseCreate", database,
		"executions", inertia.Lazy(func() (any, error) { return resourceExecutions(p, 1, 10, "started_desc") }),
		"executionUrls", executionLinks(p),
		"backup", inertia.Lazy(func() (any, error) {
			if selected == "" {
				return nil, nil
			}
			if err := p.Authorize("manageBackups"); err != nil {
				return nil, err
			}
			props, found, err := partSchedule(p, databases, selected)
			if err == nil && !found {
				err = webauth.NotFound
			}
			return props, err
		}),
		"errors", append(inertia.Props{}, problems...),
	)...))
}

func renderServiceBackups(p *webresource.Page, selected string, problems inertia.Props) (*webauth.Response, error) {
	frame, err := backupsFrame(p, serviceBackupsPage)
	if err != nil {
		return nil, err
	}
	can, err := abilities(p, "update", "manageBackups")
	if err != nil {
		return nil, err
	}
	manage := can.Get("manageBackups") == true
	databases, err := parts(p)
	if err != nil {
		return nil, err
	}
	volume, database, err := createForms(p, databases, manage)
	if err != nil {
		return nil, err
	}
	var restore any
	if can.Get("update") == true {
		restore = inertia.P("options", partOptions(databases, func(d *DatabasePage) bool { return partEngine(d.Database) != "" }, p),
			"url", p.Path("database.import.state", "kind", "service-database", "uuid", "__database__"))
	}
	// dialog is the open schedule of a database (part) or of a volume.
	dialog := func(part bool) (any, error) {
		if selected == "" {
			return nil, nil
		}
		if err := p.Authorize("manageBackups"); err != nil {
			return nil, err
		}
		props, found, err := partSchedule(p, databases, selected)
		if part || err != nil {
			return props, err
		}
		if found {
			return nil, nil
		}
		v, err := findVolume(p, selected)
		if err != nil {
			return nil, err
		}
		schedule, err := v.props("general")
		return append(schedule, inertia.P("kind", "storage", "subtitle", v.TargetName()+" · "+v.Volume.Text("frequency")+" schedule")...), err
	}
	return p.Render("Resource/ServiceBackups", append(frame, inertia.P(
		"search", searchText(p), "backups", inertia.Lazy(func() (any, error) { return backupRows(p) }),
		"canUpdate", manage, "databaseCreate", database, "create", volume, "import", restore,
		"runUrl", p.Path("project.service.volume-backups.run-schedule", p.Place.Parameters()...),
		"executions", inertia.Lazy(func() (any, error) { return resourceExecutions(p, 1, 10, "started_desc") }),
		"executionUrls", executionLinks(p),
		"schedule", inertia.Lazy(func() (any, error) { return dialog(false) }),
		"backup", inertia.Lazy(func() (any, error) { return dialog(true) }),
		"errors", append(inertia.Props{}, problems...),
	)...))
}

func ShowApplicationBackup(v *volumeCall) (*webauth.Response, error) {
	p := v.Page
	frame, err := backupsFrame(p, p.Route.Name)
	if err != nil {
		return nil, err
	}
	section := strings.TrimPrefix(p.Route.Name, "project.application.backup.")
	if section == "show" {
		section = "general"
	}
	link := func(name string) string { return p.Link("backup."+name, "backup_uuid", v.Volume.UUID()) }
	items := []inertia.Props{}
	for _, item := range [][2]string{{"General", "show"}, {"Executions", "executions"}, {"Danger Zone", "danger"}} {
		items = append(items, inertia.P("label", item[0], "breadcrumb", "Backup", "search_text", item[0]+" Backup", "href", p.URL(link(item[1])), "navigate", true))
	}
	level := func(depth int, label, back string, name any) inertia.Props {
		return inertia.P("depth", depth, "label", label, "backTitle", back, "name", name)
	}
	return p.Render("Resource/ApplicationBackup", append(frame.With("navContext", []inertia.Props{
		level(0, "Dashboard", "Back to the main menu", p.Record.Get("name")), level(1, "Application", "Back to the application menu", "Backup"),
	}), inertia.P(
		"section", section,
		"backupNav", inertia.P("back", p.Link("backup.index"), "general", link("show"), "executions", link("executions"), "danger", link("danger"), "searchItems", items),
		"schedule", inertia.Lazy(func() (any, error) { return v.props(section) }),
	)...))
}

func (v *volumeCall) route(name string) string {
	if v.Type == "application" {
		return "project.application.backup." + name
	}
	return "project.service.volume-backups." + name
}

func (v *volumeCall) link(name string) string {
	return v.Path(v.route(name), v.Place.Parameters("backup_uuid", v.Volume.UUID())...)
}

// props is scheduleProps(): the settings and the links of the schedule.
func (v *volumeCall) props(section string) (inertia.Props, error) {
	zone, found, err := serverTimezone(v.Page)
	if err != nil {
		return nil, err
	}
	if !found {
		zone = "Instance timezone"
	}
	props, err := v.Volume.Settings(v.Unit, zone)
	if err != nil {
		return nil, err
	}
	can, err := abilities(v.Page, "manageBackups", "delete")
	if err != nil {
		return nil, err
	}
	storage, err := webdownload.Storage(v.Context)
	if err != nil {
		return nil, err
	}
	var executions any
	if section == "executions" {
		if executions, err = v.executionPage(1, 10); err != nil {
			return nil, err
		}
	}
	read := []string{"type", v.Type, "uuid", v.Page.Record.UUID()}
	return append(props, inertia.P("canUpdate", can.Get("manageBackups"), "canDelete", can.Get("delete"), "s3Downloads", storage != 0, "executions", executions, "urls", inertia.P(
		"save", v.link("settings"), "toggle", v.link("toggle"), "toggleS3", v.link("toggle-s3"), "run", v.link("run"), "destroy", v.link("destroy"),
		"cleanupFailed", v.link("cleanup-failed"), "cleanupDeleted", v.link("cleanup-deleted"), "retry", v.link("retry"), "deleteExecution", v.link("delete-execution"),
		"download", v.link("download"), "executions", v.Path("resource.volume-backups.executions", append(read, "backup_uuid", v.Volume.UUID())...),
		"downloadStatus", v.Path("resource.volume-backups.download-status", read...), "storages", v.Path("storage.index")))...), nil
}

// VolumeForm is createProps(): the volumes and directories, and the schedules that some of them have.
func VolumeForm(p *webresource.Page) (inertia.Props, error) {
	targets, err := backupschedules.Targets(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	options, existing := []inertia.Props{}, inertia.Props{}
	for _, target := range targets {
		options = append(options, inertia.P("value", target.Key, "label", target.Type+": "+target.Name))
		v, err := backupschedules.OfTarget(p.Unit, p.Record, p.TeamID, target.Key)
		if err != nil {
			return nil, err
		}
		if v == nil || v.Record == nil {
			continue
		}
		var url string
		if p.Type == "service" {
			url = p.Path(serviceBackupsPage, p.Place.Parameters()...) + "?backup_uuid=" + v.UUID()
		} else {
			url = p.Path("project.application.backup.show", p.Place.Parameters("backup_uuid", v.UUID())...)
		}
		existing = existing.With(target.Key, inertia.P("frequency", v.Text("frequency"), "url", url))
	}
	route := "project.application.backup.create"
	if p.Type == "service" {
		route = "project.service.volume-backups.create"
	}
	return inertia.P("targets", options, "existing", existing, "url", p.Path(route, p.Place.Parameters()...)), nil
}

// backupRow is a schedule in the table of the backups page.
type backupRow struct {
	key, name, kind string
	schedule        *apiwrite.Record
	team            any
	// bucket adds the bucket or the type of each storage to the tooltip.
	bucket bool
}

func (r *backupRow) props(p *webresource.Page) (inertia.Props, error) {
	executions, order := backupstorage.Volume.Executions, "id DESC"
	if r.key == "database" {
		executions, order = backupstorage.Database.Executions, "created_at DESC"
	}
	key := r.schedule.Model.Type + "_id"
	var count int64
	var status sql.NullString
	var finished sql.NullTime
	if err := p.Unit.Tx.QueryRowContext(p, `SELECT (SELECT count(*) FROM `+executions+` WHERE `+key+`=$1),e.status,e.finished_at
 FROM (SELECT 1) one LEFT JOIN LATERAL (SELECT status,finished_at FROM `+executions+` WHERE `+key+`=$1 ORDER BY `+order+` LIMIT 1) e ON true`, r.schedule.ID()).Scan(&count, &status, &finished); err != nil {
		return nil, err
	}
	storages, err := p.Unit.List("s3_storage", "id", "id IN (SELECT s3_storage_id FROM "+r.schedule.Model.Type+"_s3_storage WHERE "+key+"=$1)", r.schedule.ID())
	if err != nil {
		return nil, err
	}
	if len(storages) == 0 {
		if storages, err = p.Unit.List("s3_storage", "id", "id=$1", r.schedule.Raw("s3_storage_id")); err != nil {
			return nil, err
		}
	}
	names, labels := []string{}, []string{}
	for _, storage := range storages {
		if r.team != nil && storage.Raw("team_id") != r.team {
			continue
		}
		label := storage.Text("name")
		names = append(names, label)
		if r.bucket {
			label = storageLabel(label, storage.Text("type"), storage.Text("bucket"))
		}
		labels = append(labels, label)
	}
	enabled, toStorage := apiwrite.Bool(r.schedule.Raw("enabled")), apiwrite.Bool(r.schedule.Raw("save_s3"))
	tooltip := "S3 storage: " + strings.Join(labels, ", ")
	if !toStorage {
		tooltip = "S3 storage: Not configured"
	} else if len(labels) == 0 {
		tooltip = "S3 storage: Unavailable"
	}
	return append(inertia.P("key", r.key+":"+strconv.FormatInt(r.schedule.ID(), 10), "uuid", r.schedule.UUID(), "kind", r.key, "name", r.name, "type", r.kind,
		"frequency", r.schedule.Text("frequency"), "enabled", enabled, "saveS3", toStorage, "s3Names", names, "s3Tooltip", tooltip, "executions", count),
		latestStatus(status.String, enabled, finished, p.App.Now())...), nil
}

// latestStatus tells how the latest run ended. A schedule that is off shows only a run that is still in progress.
func latestStatus(status string, enabled bool, finished sql.NullTime, now time.Time) inertia.Props {
	value, label, kind, last, at := "disabled", "Disabled", "neutral", "Never", int64(0)
	if enabled {
		value, label = "waiting", "Waiting"
	}
	switch {
	case status == "running":
		value, label, kind, last, at = "in progress", "In progress", "warning", "Running now", now.Unix()
	case enabled && status == "success":
		value, label, kind = "success", "Success", "success"
	case enabled && status == "failed":
		value, label, kind = "failed", "Failed", "error"
	}
	if finished.Valid {
		last, at = phptime.Ago(finished.Time, now), finished.Time.Unix()
	}
	return inertia.P("status", value, "statusLabel", label, "statusType", kind, "lastRunAt", at, "lastRun", last)
}

// backupRows are the schedules of the databases and then of the volumes, the newest first.
func backupRows(p *webresource.Page) ([]inertia.Props, error) {
	rows := []inertia.Props{}
	schedules, err := p.Unit.List("scheduled_database_backup", "created_at DESC,id", "database_type=$1 AND database_id IN (SELECT id FROM service_databases WHERE "+p.Type+"_id=$2 AND deleted_at IS NULL)",
		apiwrite.ModelOf("service_database").Class, p.Record.ID())
	if err != nil {
		return nil, err
	}
	for _, schedule := range schedules {
		database, err := webplace.First(p.Unit, "service_database", "id", "id=$1", schedule.Raw("database_id"))
		if err != nil {
			return nil, err
		}
		row := backupRow{key: "database", name: partName(database), kind: "Database", schedule: schedule, team: p.TeamID, bucket: true}
		props, err := row.props(p)
		if err != nil {
			return nil, err
		}
		running, title := strings.HasPrefix(database.Text("status"), "running"), any(nil)
		if !running {
			title = "The database must be running to start a backup."
		}
		rows = append(rows, append(props, inertia.P("removedFromCompose", apiwrite.Bool(database.Raw("is_removed_from_compose")), "canBackup", running, "backupTitle", title)...))
	}
	volumes, err := backupschedules.Volumes(p.Unit, p.Record, p.TeamID)
	if err != nil {
		return nil, err
	}
	for _, v := range volumes {
		row := backupRow{key: "storage", name: v.TargetName(), kind: v.TargetType(), schedule: v.Record}
		if p.Type == "service" {
			row.team, row.bucket = p.TeamID, true
		}
		props, err := row.props(p)
		if err != nil {
			return nil, err
		}
		props = append(props, inertia.P("canBackup", true, "backupTitle", nil)...)
		if p.Type == "application" {
			props = props.With("href", p.Link("backup.show", "backup_uuid", v.UUID()))
		}
		rows = append(rows, props)
	}
	return rows, nil
}
