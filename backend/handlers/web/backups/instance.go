package backups

import (
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"app/handlers/web/resourcepage"
	"app/internal/apiwrite"
	"app/internal/backupschedules"
	"app/internal/backupstorage"
	"app/internal/config"
	"app/internal/database"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/redaction"
	"app/internal/remote"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webdownload"
	"app/internal/webform"
	"app/internal/webshell"
	"app/models"
)

const (
	postgresClass     = `App\Models\StandalonePostgresql`
	instanceRunsShown = 10
)

// ShowInstance is BackupController of the settings: the backups of coolify-db. Its page shows other fields of a run than
// the page of a database.
func ShowInstance(c *webauth.Context) (*webauth.Response, error) { return renderInstance(c, nil) }

// The actions of the schedule of the instance.
var (
	SaveInstanceSchedule = onInstanceSchedule(func(c *webauth.Context, u *apiwrite.Unit, s *backupschedules.Schedule) (string, error) {
		return saveInstance(c, u, s, backupschedules.Input(c.Form()))
	})
	ToggleInstanceSchedule = onInstanceSchedule(func(_ *webauth.Context, u *apiwrite.Unit, s *backupschedules.Schedule) (string, error) {
		enabled, err := s.Toggle(u)
		if enabled {
			return "Backup enabled.", err
		}
		return "Backup disabled.", err
	})
	ToggleInstanceStorage = onInstanceSchedule(func(c *webauth.Context, u *apiwrite.Unit, s *backupschedules.Schedule) (string, error) {
		input := backupschedules.Input(c.Form())
		if err := s.SwitchStorage(u, input); err != nil {
			return "", err
		}
		return saveInstance(c, u, s, input)
	})
	BackupInstanceNow = onInstanceSchedule(func(_ *webauth.Context, u *apiwrite.Unit, s *backupschedules.Schedule) (string, error) {
		return "Backup queued. It will be available in a few minutes.", s.Queue(u, "running")
	})
)

// InstanceDownloadStatus answers the poll for a prepared download of a backup of the instance.
func InstanceDownloadStatus(c *webauth.Context) (*webauth.Response, error) {
	if err := openInstance(c, func(*apiwrite.Unit, *backupschedules.Schedule) error { return nil }); err != nil {
		return nil, err
	}
	return preparedDownload(c)
}

// instanceDatabase is StandalonePostgresql::find(0), or nil.
func instanceDatabase(u *apiwrite.Unit) (*apiwrite.Record, error) {
	return u.Load("standalone_postgresql", "id=0")
}

// firstSchedule is the schedule of the instance database, or nil. PHP reads it without an order.
func firstSchedule(u *apiwrite.Unit, database *apiwrite.Record) (*backupschedules.Schedule, error) {
	if database == nil {
		return nil, nil
	}
	list, err := models.List[models.ScheduledDatabaseBackup](u.Ctx, "ctid", "database_type=$1 AND database_id=0", postgresClass)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &backupschedules.Schedule{ScheduledDatabaseBackup: list[0], Database: database, HasTeam: true}, nil
}

// openInstance runs fn with the schedule for an instance admin. DatabasePolicy allows an instance admin everything on coolify-db.
func openInstance(c *webauth.Context, fn func(u *apiwrite.Unit, s *backupschedules.Schedule) error) error {
	if !c.User.InstanceAdmin() {
		return &webauth.Abort{Status: http.StatusForbidden}
	}
	return c.Write(func(u *apiwrite.Unit) error {
		database, err := instanceDatabase(u)
		if err != nil {
			return err
		}
		s, err := firstSchedule(u, database)
		if err != nil {
			return err
		}
		if s == nil {
			return webauth.NotFound
		}
		return fn(u, s)
	})
}

// sqliteInstance tells if the data of this instance is in a SQLite file. Its backups still belong to the record of coolify-db.
func sqliteInstance() bool { return database.IsSQLite(config.Get().Database.URL) }

// serverState tells whether the instance server is functional. An unknown server is a 404.
func serverState(c *webauth.Context, u *apiwrite.Unit) (uuid, zone string, functional bool, err error) {
	var stored sql.NullString
	err = u.Tx.QueryRowContext(c, `SELECT s.uuid,t.server_timezone,`+remote.FunctionalServer+`
 FROM servers s LEFT JOIN server_settings t ON t.server_id=s.id WHERE s.id=0 AND s.deleted_at IS NULL`).Scan(&uuid, &stored, &functional)
	if webaction.IsMissing(err) {
		return "", "", false, webauth.Missing("Server")
	}
	return uuid, stored.String, functional, err
}

func renderInstance(c *webauth.Context, problems inertia.Props) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return c.Redirect(c.RouteURL("dashboard")), nil
	}
	var props inertia.Props
	err := c.Write(func(u *apiwrite.Unit) error {
		uuid, zone, functional, err := serverState(c, u)
		if err != nil {
			return err
		}
		database, err := instanceDatabase(u)
		if err != nil {
			return err
		}
		s, err := syncInstance(u, database, functional)
		if err != nil {
			return err
		}
		beforeUpdate, err := models.Value[models.InstanceSettings, bool](u.Ctx, "is_backup_before_update_enabled", "id=0")
		if err != nil {
			return err
		}
		urls := inertia.Props{}
		for _, link := range [][2]string{{"configure", "configure"}, {"description", "description"}, {"beforeUpdate", "before-update"}, {"schedule", "schedule"}, {"toggle", "toggle"},
			{"toggleS3", "toggle-s3"}, {"backupNow", "now"}, {"executions", "executions"}, {"cleanupFailed", "executions.cleanup-failed"}, {"cleanupDeleted", "executions.cleanup-deleted"},
			{"deleteExecution", "executions.delete"}, {"download", "executions.download"}, {"downloadStatus", "executions.download-status"}} {
			urls = urls.With(link[0], c.Path("settings.backup."+link[1]))
		}
		props = inertia.P("title", "Instance Backup | Coolify", "serverFunctional", functional, "serverUrl", c.Path("server.show", "server_uuid", uuid), "database", nil, "backup", nil,
			"isBackupBeforeUpdateEnabled", beforeUpdate, "urls", urls.With("storages", c.Path("storage.index")))
		if !functional || s == nil {
			return nil
		}
		storage, err := webdownload.Storage(c)
		if err != nil {
			return err
		}
		form, err := s.Props(u, zone, database.Text("status"), true, true, storage != 0)
		if err != nil {
			return err
		}
		runs, err := instanceRuns(c, u, s, 0)
		if err != nil {
			return err
		}
		name, user := database.Get("name"), database.Get("postgres_user")
		if sqliteInstance() { // The record keeps the name coolify-db, but the page shows the file that the backup copies.
			name, user = filepath.Base(config.Get().Database.URL), nil
		}
		props = props.With("database", inertia.P("name", name, "uuid", database.UUID(), "user", user, "description", database.Get("description"))).
			With("backup", form).With("executions", runs)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if problems != nil {
		props = props.With("errors", problems)
	}
	return c.Render("Settings/Backup", props)
}

// syncInstance is ConfigureInstanceBackup::syncState(): the database counts as running, and its schedule is off while the
// server is not functional.
func syncInstance(u *apiwrite.Unit, database *apiwrite.Record, functional bool) (*backupschedules.Schedule, error) {
	if database != nil && database.Text("status") != "running" {
		if err := database.Set("status", "running"); err != nil {
			return nil, err
		}
		if err := u.Save(database); err != nil {
			return nil, err
		}
	}
	s, err := firstSchedule(u, database)
	if err != nil || s == nil || functional {
		return s, err
	}
	return s, models.Update(u.Ctx, s.ScheduledDatabaseBackup, apiwrite.M("enabled", false))
}

// answerInstance shows the page again with a toast.
func answerInstance(c *webauth.Context, kind, text string, problems inertia.Props) (*webauth.Response, error) {
	webshell.FlashToast(c, webshell.Toast(kind, text))
	c.RenderAs(c.Path("settings.backup"))
	return renderInstance(c, problems)
}

// onInstanceSchedule is a form of the schedule. fn returns the text of the toast.
func onInstanceSchedule(fn func(*webauth.Context, *apiwrite.Unit, *backupschedules.Schedule) (string, error)) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		var text string
		err := openInstance(c, func(u *apiwrite.Unit, s *backupschedules.Schedule) (err error) {
			text, err = fn(c, u, s)
			return err
		})
		if err == nil {
			return answerInstance(c, "success", text, nil)
		}
		text, ok := scheduleReason(err)
		if !ok {
			return nil, err
		}
		var problems inertia.Props
		if _, ok := errors.AsType[backupschedules.InvalidStorage](err); ok {
			problems = inertia.P("s3_storage_ids", text)
		}
		if invalid, ok := errors.AsType[backupschedules.InvalidForm](err); ok {
			for _, field := range invalid.Errors.Fields() {
				problems = problems.With(field, invalid.Errors.FirstOf(field))
			}
		}
		return answerInstance(c, "error", text, problems)
	}
}

func saveInstance(c *webauth.Context, u *apiwrite.Unit, s *backupschedules.Schedule, input *apiwrite.Map) (string, error) {
	changed, err := s.Save(u, input, func() (bool, error) {
		access, err := c.AccessTo(s.TeamID)
		return err == nil && access.Allows("write", "", "", ""), err
	})
	if err == nil && len(changed) > 0 {
		err = u.Audit("ui.database.backup_schedule_updated", s.AuditContext("changed_fields", changed))
	}
	return "Backup updated successfully.", err
}

// ConfigureInstance is ConfigureInstanceBackup: it reads the login of the database container and adds the database and its schedule.
func ConfigureInstance(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	stored, err := models.Exists[models.StandalonePostgresql](c, "id=0")
	if err != nil {
		return nil, err
	}
	login := map[string]string{"POSTGRES_USER": "coolify", "POSTGRES_PASSWORD": "", "POSTGRES_DB": "coolify"}
	if !stored && !sqliteInstance() { // A SQLite file has no container and no login.
		server, err := remote.LoadServer(c, c.App.DB, 0)
		if errors.Is(err, remote.ErrServerNotFound) {
			return answerInstance(c, "error", `No query results for model [App\Models\Server] 0`, nil)
		}
		if err != nil {
			return nil, err
		}
		out, err := c.App.Write.Remote.Run(c, server, []string{"docker inspect coolify-db"}, remote.Opts{})
		if text, ok := webform.CommandErrorText(err); ok {
			return answerInstance(c, "error", text, nil)
		}
		if err != nil {
			return nil, err
		}
		login = containerLogin(out.Text)
		for _, name := range []string{"POSTGRES_USER", "POSTGRES_PASSWORD", "POSTGRES_DB"} {
			if _, ok := login[name]; !ok {
				return answerInstance(c, "error", `Undefined array key "`+name+`"`, nil)
			}
		}
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		database, err := instanceDatabase(u)
		if err != nil {
			return err
		}
		if database == nil {
			database = u.New("standalone_postgresql")
			database.SetRaw("id", int64(0))
			if err := database.Fill(apiwrite.M("name", "coolify-db", "description", "Coolify database", "postgres_user", login["POSTGRES_USER"], "postgres_password", login["POSTGRES_PASSWORD"],
				"postgres_db", login["POSTGRES_DB"], "status", "running", "destination_type", `App\Models\StandaloneDocker`, "destination_id", int64(0))); err != nil {
				return err
			}
			if err := u.Save(database); err != nil {
				return err
			}
		}
		s, err := firstSchedule(u, database)
		if err != nil || s != nil {
			return err
		}
		backup, err := models.Create[models.ScheduledDatabaseBackup](u.Ctx, apiwrite.M("enabled", true, "save_s3", false, "frequency", "0 0 * * *", "database_id", int64(0), "database_type", postgresClass, "team_id", int64(0)))
		if err != nil {
			return err
		}
		s = &backupschedules.Schedule{ScheduledDatabaseBackup: backup, Database: database, HasTeam: true}
		return u.Audit("ui.database.backup_schedule_created", s.AuditContext("frequency", backup.Frequency, "save_s3", false))
	})
	if err != nil {
		return nil, err
	}
	c.RenderAs(c.Path("settings.backup"))
	return renderInstance(c, nil)
}

// containerLogin is format_docker_envs_to_json(): the environment of the first container in the output of docker inspect.
func containerLogin(output string) map[string]string {
	login := map[string]string{}
	value, err := apiwrite.Decode([]byte(output))
	if err != nil {
		return login
	}
	containers, _ := value.([]any)
	if len(containers) == 0 {
		return login
	}
	container, _ := containers[0].(*apiwrite.Map)
	config, _ := container.Get("Config").(*apiwrite.Map)
	variables, _ := config.Get("Env").([]any)
	for _, variable := range variables {
		name, value, found := strings.Cut(apiwrite.String(variable), "=")
		if !found {
			return map[string]string{}
		}
		login[name] = value
	}
	return login
}

func DescribeInstance(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("description", "nullable", "string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	missing := false
	err := c.Write(func(u *apiwrite.Unit) error {
		database, err := models.Load[models.StandalonePostgresql](u.Ctx, "id=0")
		if missing = database == nil; err != nil || missing {
			return err
		}
		return models.Update(u.Ctx, database, apiwrite.M("description", in.Get("description")))
	})
	if err != nil {
		return nil, err
	}
	if missing {
		return answerInstance(c, "error", `No query results for model [App\Models\StandalonePostgresql] 0`, nil)
	}
	return answerInstance(c, "success", "Backup updated.", nil)
}

func SaveInstanceBeforeUpdate(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("enabled", "required", "boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	err := c.Write(func(u *apiwrite.Unit) error {
		settings, err := models.Load[models.InstanceSettings](u.Ctx, "id=0")
		enabled := in.Boolean("enabled", false)
		if err != nil || settings.IsBackupBeforeUpdateEnabled == enabled {
			return err
		}
		if err := models.Update(u.Ctx, settings, apiwrite.M("is_backup_before_update_enabled", enabled)); err != nil {
			return err
		}
		return u.Audit("ui.instance.settings.updated", apiwrite.M("team_id", nil, "resource", "instance", "section", "backup",
			"changed_fields", []string{"is_backup_before_update_enabled"}))
	})
	if err != nil {
		return nil, err
	}
	c.ForgetSettings()
	return answerInstance(c, "success", "Backup updated.", nil)
}

func ListInstanceExecutions(c *webauth.Context) (*webauth.Response, error) {
	var page inertia.Props
	err := openInstance(c, func(u *apiwrite.Unit, s *backupschedules.Schedule) (err error) {
		page, err = instanceRuns(c, u, s, max(0, apiwrite.Int(c.Query("skip"))))
		return err
	})
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, page)
}

type run struct {
	id                            int64
	status                        string
	database, file, size, message sql.NullString
	uploaded, removed, localGone  sql.NullBool
	created, updated              time.Time
	finished                      sql.NullTime
	copies                        []inertia.Props
	hasLiveCopy                   bool
}

// instanceRuns is one page of the runs of the schedule.
func instanceRuns(c *webauth.Context, u *apiwrite.Unit, s *backupschedules.Schedule, skip int64) (inertia.Props, error) {
	count, err := models.Count[models.ScheduledDatabaseBackupExecution](u.Ctx, "scheduled_database_backup_id=$1", s.ID)
	if err != nil {
		return nil, err
	}
	server, err := resourcepage.ServerOf(u, postgresClass, 0)
	if err != nil {
		return nil, err
	}
	zone, err := models.Value[models.ServerSetting, string](u.Ctx, "server_timezone", "server_id=$1", server)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	runs, err := loadRuns(c, u, s.ID, skip)
	if err != nil {
		return nil, err
	}
	var secrets redaction.Secrets
	if len(runs) > 0 {
		resource, err := redaction.Load(c, u.Tx, postgresClass, 0)
		if err != nil {
			return nil, err
		}
		if secrets, err = resource.LogSecretsWith(redaction.LogOptions{SkipRemote: true}); err != nil {
			return nil, err
		}
	}
	rows := []inertia.Props{}
	for _, r := range runs {
		rows = append(rows, r.props(c.App.Now(), zone, s.DumpAll, secrets))
	}
	return inertia.P("count", count, "skip", skip, "take", instanceRunsShown, "executions", rows), nil
}

func loadRuns(c *webauth.Context, u *apiwrite.Unit, schedule, skip int64) (list []*run, err error) {
	rows, err := u.Tx.QueryContext(c, `SELECT id,coalesce(status,''),database_name,filename,size,message,s3_uploaded,s3_storage_deleted,local_storage_deleted,created_at,updated_at,finished_at
 FROM scheduled_database_backup_executions WHERE scheduled_database_backup_id=$1 ORDER BY created_at DESC LIMIT $2 OFFSET $3`, schedule, instanceRunsShown, skip)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found, ids := map[int64]*run{}, []int64{}
	for rows.Next() {
		r := &run{copies: []inertia.Props{}}
		if err := rows.Scan(&r.id, &r.status, &r.database, &r.file, &r.size, &r.message, &r.uploaded, &r.removed, &r.localGone, &r.created, &r.updated, &r.finished); err != nil {
			return nil, err
		}
		list, found[r.id], ids = append(list, r), r, append(ids, r.id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	copies, err := u.Tx.QueryContext(c, `SELECT r.execution_id,r.id,coalesce(s.name,'Removed S3 storage'),r.s3_uploaded,coalesce(r.s3_storage_deleted,false),r.message,coalesce(`+backupstorage.LiveCopy+`,false)
 FROM database_backup_s3_replicas r LEFT JOIN s3_storages s ON s.id=r.s3_storage_id WHERE r.execution_id=ANY($1) ORDER BY r.ctid`, ids)
	if err != nil {
		return nil, err
	}
	defer copies.Close()
	for copies.Next() {
		var execution, id int64
		var name string
		var uploaded sql.NullBool
		var deleted, live bool
		var message sql.NullString
		if err := copies.Scan(&execution, &id, &name, &uploaded, &deleted, &message, &live); err != nil {
			return nil, err
		}
		r := found[execution]
		var status, title any
		kind := "neutral"
		switch {
		case deleted:
			status = "deleted"
		case uploaded.Valid && uploaded.Bool:
			kind = "success"
		case uploaded.Valid:
			status, kind = "failed", "error"
		case r.status == "running":
			status = "pending"
		default:
			status = "not uploaded"
		}
		if message.Valid {
			title = message.String
		}
		r.copies = append(r.copies, inertia.P("id", id, "label", name, "status", status, "type", kind, "title", title))
		r.hasLiveCopy = r.hasLiveCopy || live
	}
	return list, copies.Err()
}

func (r *run) props(now time.Time, zone string, dumpAll bool, secrets redaction.Secrets) inertia.Props {
	label, kind := apiwrite.Headline(r.status), "neutral"
	switch r.status {
	case "success":
		if label, kind = "Success", "success"; r.uploaded.Valid && !r.uploaded.Bool {
			label, kind = "S3 warning", "warning"
		}
	case "running":
		label, kind = "In progress", "warning"
	case "failed":
		label, kind = "Failed", "error"
	}
	name := r.database.String
	if !apiwrite.Bool(name) {
		if name = "-"; dumpAll {
			name = "All databases"
		}
	}
	finished := r.updated
	title := "Started: " + phptime.InServerZone(r.created, zone)
	if r.finished.Valid {
		finished = r.finished.Time
	}
	if r.status != "running" {
		// PHP shows the current time for a run without an end.
		ended := now
		if r.finished.Valid {
			ended = r.finished.Time
		}
		title += "\nEnded: " + phptime.InServerZone(ended, zone)
	}
	var file, base, running, message, legacy any
	if !apiwrite.Blank(r.file.String) {
		file, base = r.file.String, phpvalue.Basename(r.file.String)
	}
	if r.status == "running" {
		running = phptime.Duration(r.created, now)
	}
	if r.message.Valid {
		message = secrets.Redact(r.message.String)
	}
	size := "-"
	if apiwrite.Bool(r.size.String) {
		size = resourcepage.FormatBytes(apiwrite.Int(r.size.String))
	}
	live := r.hasLiveCopy
	if len(r.copies) == 0 {
		live = r.uploaded.Bool && !r.removed.Bool
		if r.uploaded.Valid {
			status, kind := "S3 failed", "error"
			switch {
			case r.removed.Bool:
				status, kind = "S3 deleted", "neutral"
			case r.uploaded.Bool:
				status, kind = "S3", "success"
			}
			legacy = inertia.P("status", status, "type", kind)
		}
	}
	actions := []string{"This backup will be permanently deleted from local storage."}
	if r.localGone.Bool {
		actions = []string{"This backup execution record will be deleted."}
	}
	boxes := []inertia.Props{}
	if live {
		boxes = append(boxes, inertia.P("id", "delete_backup_s3", "label", "Delete the selected backup permanently from every S3 storage"))
	}
	return inertia.P("id", r.id, "status", r.status, "statusLabel", label, "statusType", kind, "databaseName", name, "filename", file, "basename", base, "title", title, "runningFor", running,
		"finishedAt", phptime.InServerZone(finished, zone), "finishedAgo", phptime.Ago(finished, now), "duration", phptime.Duration(r.created, finished), "size", size, "localDeleted", r.localGone.Bool,
		"replicas", r.copies, "legacyS3", legacy, "deleteActions", actions, "deleteCheckboxes", boxes, "message", message)
}

func CleanInstanceFailed(c *webauth.Context) (*webauth.Response, error) {
	if err := openInstance(c, func(u *apiwrite.Unit, s *backupschedules.Schedule) error { return backupschedules.Clean(u, s.Database) }); err != nil {
		return nil, err
	}
	return webshell.AnswerToast(c, webshell.HtmlToast("success", "Failed backups cleaned up."))
}

func CleanInstanceDeleted(c *webauth.Context) (*webauth.Response, error) {
	var count int64
	err := openInstance(c, func(u *apiwrite.Unit, s *backupschedules.Schedule) (err error) {
		count, err = backupschedules.CleanDeleted(u, s.Database)
		return err
	})
	switch {
	case err != nil:
		return nil, err
	case count == 0:
		return webshell.AnswerToast(c, webshell.HtmlToast("info", "No backup entries found that are deleted from local storage."))
	}
	return webshell.AnswerToast(c, webshell.HtmlToast("success", "Cleaned up "+strconv.FormatInt(count, 10)+" backup entries deleted from local storage."))
}

// findRun is the run of the schedule that the form names, or nil, with the server of the database.
func findRun(c *webauth.Context, u *apiwrite.Unit, s *backupschedules.Schedule) (execution *models.ScheduledDatabaseBackupExecution, server *remote.Server, err error) {
	list, err := models.List[models.ScheduledDatabaseBackupExecution](u.Ctx, "id", "scheduled_database_backup_id=$1 AND id=$2", s.ID, apiwrite.Int(c.Form().Get("executionId")))
	if err != nil || len(list) == 0 {
		return nil, nil, err
	}
	id, err := resourcepage.ServerOf(u, postgresClass, 0)
	if err != nil {
		return nil, nil, err
	}
	server, err = remote.LoadServer(c, c.App.DB, id)
	if errors.Is(err, remote.ErrServerNotFound) {
		return list[0], nil, nil
	}
	return list[0], server, err
}

func noRun(c *webauth.Context) (*webauth.Response, error) {
	return c.JSON(http.StatusNotFound, inertia.P("message", "Backup execution not found."))
}

func DeleteInstanceExecution(c *webauth.Context) (*webauth.Response, error) {
	var execution *models.ScheduledDatabaseBackupExecution
	var server *remote.Server
	err := openInstance(c, func(u *apiwrite.Unit, s *backupschedules.Schedule) (err error) {
		if errs := c.Form().Validate(nil, apiwrite.F("executionId", "required", "integer"), apiwrite.F("selectedActions", "array")); errs.Any() {
			return webauth.Errors(errs)
		}
		if err := c.EnsurePassword(c.Form().Text("password")); err != nil {
			return err
		}
		execution, server, err = findRun(c, u, s)
		return err
	})
	if err != nil {
		return nil, err
	}
	if execution == nil {
		return noRun(c)
	}
	files := &backupschedules.Files{Deps: webshell.Jobs(c), Server: server}
	if err := files.DeleteExecution(c, execution.ID, chosen(c, "delete_backup_s3")); err != nil {
		return notDeleted(c, err)
	}
	return webshell.AnswerToast(c, webshell.HtmlToast("success", "Backup deleted."))
}

func DownloadInstanceExecution(c *webauth.Context) (*webauth.Response, error) {
	var execution *models.ScheduledDatabaseBackupExecution
	var server *remote.Server
	err := openInstance(c, func(u *apiwrite.Unit, s *backupschedules.Schedule) (err error) {
		execution, server, err = findRun(c, u, s)
		return err
	})
	if err != nil {
		return nil, err
	}
	if execution == nil {
		return noRun(c)
	}
	if execution.LocalStorageDeleted {
		server = nil
	}
	id, name, response, err := startDownload(c, server, phpvalue.OrEmpty(execution.Filename), c.RouteURL("download.backup", "executionId", strconv.FormatInt(execution.ID, 10)))
	switch {
	case err != nil || response != nil:
		return response, err
	case id == "":
		return c.JSON(http.StatusTooManyRequests, inertia.P("message", tooManyDownloads))
	}
	return c.JSON(http.StatusOK, inertia.P("downloadId", id, "toast", webshell.HtmlToast("info", "Preparing "+name+". The download starts when it is ready.")))
}
