package backups

import (
	"errors"
	"net/http"
	"strconv"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/backupschedules"
	"app/internal/backupstorage"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/webauth"
	"app/internal/webdownload"
	"app/internal/webshell"
	"app/models"
)

func CreateVolumeSchedule(p *resources.Page) (*webauth.Response, error) {
	form := p.Form()
	if errs := form.Validate(nil, apiwrite.F("targetKey", "required|string", "regex:/^(volume|directory):[1-9][0-9]*$/"), apiwrite.F("frequency", "required|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	v, err := backupschedules.OfTarget(p.Unit, p.Record, p.TeamID, form.Text("targetKey"))
	if err != nil {
		return nil, err
	}
	if v == nil {
		return resourcepage.FieldError(p.Context, "targetKey", "Select a volume or directory owned by this "+p.Type+".")
	}
	if !apiwrite.ValidateCron(form.Text("frequency")) {
		return resourcepage.FieldError(p.Context, "frequency", "The frequency must be a valid cron or human expression.")
	}
	created, err := v.Create(p.Unit, form.Text("frequency"))
	if err != nil {
		return nil, err
	}
	message, route := "Scheduled storage backup updated.", "project.application.backup.show"
	if created {
		message = "Scheduled storage backup created."
	}
	if p.Type == "service" {
		route = "project.service.volume-backups.show"
	}
	return resources.Toasts(p.Context, inertia.P("redirect", p.Path(route, p.Place.Parameters("backup_uuid", v.UUID)...)), resources.Toast{Type: "success", Title: "Success", Text: message})
}

// submit checks and saves the form of a schedule. done gives the message.
func (v *volumeCall) submit(form apiwrite.Input, done func(*backupschedules.VolumeSettings) string) (*webauth.Response, error) {
	if errs := form.Validate(nil, backupschedules.VolumeRules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	settings := &backupschedules.VolumeSettings{Form: form, ToS3: form.Boolean("saveToS3", false)}
	if err := v.Check(v.Unit, settings); err != nil {
		if invalid, ok := errors.AsType[backupschedules.InvalidField](err); ok {
			return resourcepage.FieldError(v.Context, invalid.Field, invalid.Message)
		}
		return nil, err
	}
	settings.NoLocal = settings.ToS3 && form.Boolean("disableLocalBackup", false)
	err := v.Save(v.Unit, settings, resourcepage.UsesTeamCredentials(v.Page))
	if errors.Is(err, backupschedules.ErrTeamCredentials) {
		return nil, &webauth.Abort{Status: http.StatusForbidden, Message: err.Error()}
	}
	if err != nil {
		return nil, err
	}
	return resources.Success(v.Context, done(settings))
}

func SaveVolumeSchedule(v *volumeCall) (*webauth.Response, error) {
	form := v.Form()
	return v.submit(form, func(*backupschedules.VolumeSettings) string {
		if form.Boolean("s3StoragesChanged", false) {
			return "S3 storages updated."
		}
		return "Storage backup schedule saved."
	})
}

func ToggleVolumeSchedule(v *volumeCall) (*webauth.Response, error) {
	enabled, err := v.Toggle(v.Unit)
	if err != nil {
		return nil, err
	}
	if enabled {
		return resources.Success(v.Context, "Storage backups enabled.")
	}
	return resources.Success(v.Context, "Storage backups disabled.")
}

// ToggleVolumeStorage turns S3 on or off and saves the other fields of the form with it.
func ToggleVolumeStorage(v *volumeCall) (*webauth.Response, error) {
	form := v.Form()
	on := !form.Boolean("saveToS3", false)
	if on {
		storages, _, err := v.Storages(v.Unit, form)
		if err != nil {
			return nil, err
		}
		if len(storages) == 0 {
			return resources.Error(v.Context, "Select a usable S3 storage before enabling S3 backups.")
		}
	}
	changed := apiwrite.M()
	for _, key := range form.Keys() {
		changed.Set(key, form.Get(key))
	}
	changed.Set("saveToS3", on)
	changed.Set("disableLocalBackup", on && form.Boolean("disableLocalBackup", false))
	return v.submit(apiwrite.Input{Map: changed}, func(s *backupschedules.VolumeSettings) string {
		if s.ToS3 {
			return "S3 backups enabled."
		}
		return "S3 backups disabled."
	})
}

func RunVolumeBackup(v *volumeCall) (*webauth.Response, error) {
	if err := v.Queue(v.Unit, true); err != nil {
		return nil, err
	}
	return resources.Toasts(v.Context, inertia.P("redirect", v.link("executions")), resources.Toast{Type: "success", Title: "Success", Text: "Storage backup queued."})
}

// RunServiceSchedule is "Back up now" of a row on the page of a service.
func RunServiceSchedule(p *resources.Page) (*webauth.Response, error) {
	form := p.Form()
	if errs := form.Validate(nil, apiwrite.F("type", "required|string|in:database,storage"), apiwrite.F("uuid", "required|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if form.Text("type") == "storage" {
		v, err := findVolume(p, form.Text("uuid"))
		if missing, ok := errors.AsType[*webauth.Abort](err); ok {
			return resources.Error(p.Context, phpvalue.EscapeHTML(missing.Message))
		}
		if err != nil {
			return nil, err
		}
		if err := p.Authorize("manageBackups"); err != nil {
			return nil, err
		}
		if err := v.Queue(p.Unit, false); err != nil {
			return nil, err
		}
		return resources.Success(p.Context, "Backup queued.")
	}
	databases, err := parts(p)
	if err != nil {
		return nil, err
	}
	for _, database := range databases {
		s, err := findSchedule(&DatabasePage{p, database}, form.Text("uuid"))
		if err != nil {
			return nil, err
		}
		if s == nil {
			continue
		}
		if allowed, err := p.Can("manageBackups"); err != nil || !allowed {
			return nil, errors.Join(err, webauth.Forbidden)
		}
		if len(database.Text("status")) < 7 || database.Text("status")[:7] != "running" {
			return resources.Error(p.Context, "The database must be running to start a backup.")
		}
		p.Unit.Dispatch(handoff.Job{Class: `App\Jobs\DatabaseBackupJob`, Args: handoff.Args{"backup": handoff.Model("ScheduledDatabaseBackup", s.ID)}})
		return resources.Success(p.Context, "Backup queued.")
	}
	return nil, webauth.NotFound
}

func CleanVolumeFailed(v *volumeCall) (*webauth.Response, error) {
	count, err := v.Clean(v.Unit)
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return resources.Toasts(v.Context, nil, resources.Toast{Type: "info", Title: "Info", Text: "No safely removable failed backup entries found."})
	}
	return resources.Success(v.Context, "Failed backup entries cleaned up.")
}

func CleanVolumeDeleted(v *volumeCall) (*webauth.Response, error) {
	count, err := v.CleanDeleted(v.Unit)
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return webshell.AnswerToast(v.Context, webshell.HtmlToast("info", "No deleted backup entries found."))
	}
	return webshell.AnswerToast(v.Context, webshell.HtmlToast("success", "Cleaned up "+strconv.FormatInt(count, 10)+" deleted backup entries."))
}

func RetryVolumeRecovery(v *volumeCall) (*webauth.Response, error) {
	if errs := v.Form().Validate(nil, apiwrite.F("executionId", "required|integer")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	execution, err := v.Execution(v.Unit, apiwrite.Int(v.Form().Get("executionId")))
	if err != nil {
		return nil, err
	}
	queued, err := v.Retry(v.Unit, execution)
	if err != nil {
		return nil, err
	}
	if !queued {
		return resources.Error(v.Context, "No pending recovery found for this backup execution.")
	}
	return resources.Success(v.Context, "Backup recovery queued.")
}

func volumeFiles(c *webauth.Context, server *remote.Server) (*backupschedules.Files, error) {
	cache, err := webdownload.Cache(c)
	return &backupschedules.Files{Deps: webshell.Jobs(c), Server: server, Cache: cache}, err
}

// DeleteVolumeSchedule asks for the password, then deletes the archives outside the transaction.
func DeleteVolumeSchedule(c *webauth.Context) (*webauth.Response, error) {
	var v *volumeCall
	var server *remote.Server
	response, err := inTransaction(c, func(u *apiwrite.Unit) (_ *webauth.Response, err error) {
		if v, err = openVolume(c, u, "delete"); err != nil {
			return nil, err
		}
		if err := c.EnsurePassword(c.Form().Text("password")); err != nil {
			return nil, err
		}
		server, err = resourcepage.ServerOfPage(v.Page)
		return nil, err
	})
	if response != nil || err != nil {
		return response, err
	}
	files, err := volumeFiles(c, server)
	if err != nil {
		return nil, err
	}
	local, copies := chosen(c, "delete_associated_backups_locally"), chosen(c, "delete_associated_backups_s3")
	if err := files.DeleteVolumeSchedule(c, v.Volume, local, copies); err != nil {
		// As in the API: a backup still runs, or its archives cannot be deleted now.
		status := http.StatusInternalServerError
		_, busy := errors.AsType[backupschedules.Refusal](err)
		_, failed := errors.AsType[*remote.Error](err)
		if _, known := backupstorage.Reason(err); busy || failed || known {
			status = http.StatusConflict
		}
		return c.JSON(status, inertia.P("message", "Could not delete the backup schedule: "+err.Error()))
	}
	if err := c.Write(func(u *apiwrite.Unit) error {
		return u.Audit("ui.volume_backup.schedule_deleted", v.AuditContext("delete_local_archives", local, "delete_s3_archives", copies))
	}); err != nil {
		return nil, err
	}
	page := applicationBackupsPage
	if v.Type == "service" {
		page = serviceBackupsPage
	}
	return c.JSON(http.StatusOK, inertia.P("toast", webshell.HtmlToast("success", "Storage backup schedule deleted."), "redirect", c.Path(page, v.Place.Parameters()...)))
}

const noExecution = "Backup execution not found."

func DeleteVolumeExecution(c *webauth.Context) (*webauth.Response, error) {
	var execution *models.ScheduledVolumeBackupExecution
	var server *remote.Server
	response, err := inTransaction(c, func(u *apiwrite.Unit) (*webauth.Response, error) {
		v, err := openVolume(c, u, "delete")
		if err != nil {
			return nil, err
		}
		form := c.Form()
		if errs := form.Validate(nil, apiwrite.F("executionId", "required|integer"), apiwrite.F("selectedActions", "array")); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		if err := c.EnsurePassword(form.Text("password")); err != nil {
			return nil, err
		}
		if execution, err = v.Execution(u, apiwrite.Int(form.Get("executionId"))); err != nil {
			return nil, err
		}
		if execution == nil {
			return c.JSON(http.StatusNotFound, inertia.P("message", noExecution))
		}
		server, err = resourcepage.ServerOfPage(v.Page)
		return nil, err
	})
	if response != nil || err != nil {
		return response, err
	}
	files, err := volumeFiles(c, server)
	if err != nil {
		return nil, err
	}
	err = files.DeleteVolumeExecution(c, execution, chosen(c, "delete_backup_s3"))
	if errors.Is(err, backupschedules.ErrBusy) {
		return c.JSON(http.StatusConflict, inertia.P("message", err.Error()))
	}
	if err != nil {
		return notDeleted(c, err)
	}
	return webshell.AnswerToast(c, webshell.HtmlToast("success", "Backup deleted."))
}

// answerDownload gives the link or the ID of a copy. It looks at the file on the server, so call it outside the transaction.
func answerDownload(c *webauth.Context, server *remote.Server, file, link string) (*webauth.Response, error) {
	response, err := prepareDownload(c, server, file, link)
	if response == nil && err == nil {
		return resources.Error(c, tooManyDownloads)
	}
	return response, err
}

func DownloadVolumeExecution(c *webauth.Context) (*webauth.Response, error) {
	var execution *models.ScheduledVolumeBackupExecution
	var server *remote.Server
	response, err := inTransaction(c, func(u *apiwrite.Unit) (*webauth.Response, error) {
		v, err := openVolume(c, u, "manageBackups")
		if err != nil {
			return nil, err
		}
		if execution, err = v.Execution(u, apiwrite.Int(c.Form().Get("executionId"))); err != nil {
			return nil, err
		}
		if execution == nil {
			return c.JSON(http.StatusNotFound, inertia.P("message", noExecution))
		}
		if !execution.LocalStorageDeleted {
			server, err = resourcepage.ServerOfPage(v.Page)
		}
		return nil, err
	})
	if response != nil || err != nil {
		return response, err
	}
	return answerDownload(c, server, phpvalue.OrEmpty(execution.Filename), c.RouteURL("download.volume-backup", "executionId", strconv.FormatInt(execution.ID, 10)))
}
