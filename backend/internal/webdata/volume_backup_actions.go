package webdata

import (
	"errors"
	"net/http"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/backupschedules"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/webauth"
	"app/internal/webresource"
)

// fieldError is the answer of a form for one field that is wrong after the rules.
func fieldError(c *webauth.Context, field, message string) (*webauth.Response, error) {
	return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", message, "errors", inertia.P(field, []string{message})))
}

func createVolumeSchedule(p *webresource.Page) (*webauth.Response, error) {
	form := p.Form()
	if errs := form.Validate(nil, apiwrite.F("targetKey", "required|string", "regex:/^(volume|directory):[1-9][0-9]*$/"), apiwrite.F("frequency", "required|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	v, err := backupschedules.OfTarget(p.Unit, p.Record, p.TeamID, form.Text("targetKey"))
	if err != nil {
		return nil, err
	}
	if v == nil {
		return fieldError(p.Context, "targetKey", "Select a volume or directory owned by this "+p.Type+".")
	}
	if !apiwrite.ValidateCron(form.Text("frequency")) {
		return fieldError(p.Context, "frequency", "The frequency must be a valid cron or human expression.")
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
	return webresource.Toasts(p.Context, inertia.P("redirect", p.Path(route, p.Place.Parameters("backup_uuid", v.UUID())...)), webresource.Toast{Type: "success", Title: "Success", Text: message})
}

// submit checks and saves the form of a schedule. done gives the message.
func (v *volumeCall) submit(form apiwrite.Input, done func(*backupschedules.VolumeSettings) string) (*webauth.Response, error) {
	if errs := form.Validate(nil, backupschedules.VolumeRules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	settings := &backupschedules.VolumeSettings{Form: form, ToS3: form.Boolean("saveToS3", false)}
	if err := v.Check(v.Unit, settings); err != nil {
		if invalid, ok := errors.AsType[backupschedules.InvalidField](err); ok {
			return fieldError(v.Context, invalid.Field, invalid.Message)
		}
		return nil, err
	}
	settings.NoLocal = settings.ToS3 && form.Boolean("disableLocalBackup", false)
	err := v.Save(v.Unit, settings, usesTeamCredentials(v.Page))
	if errors.Is(err, backupschedules.ErrTeamCredentials) {
		return nil, &webauth.Abort{Status: http.StatusForbidden, Message: err.Error()}
	}
	if err != nil {
		return nil, err
	}
	return webresource.Success(v.Context, done(settings))
}

func saveVolumeSchedule(v *volumeCall) (*webauth.Response, error) {
	form := v.Form()
	return v.submit(form, func(*backupschedules.VolumeSettings) string {
		if form.Boolean("s3StoragesChanged", false) {
			return "S3 storages updated."
		}
		return "Storage backup schedule saved."
	})
}

func toggleVolumeSchedule(v *volumeCall) (*webauth.Response, error) {
	enabled, err := v.Toggle(v.Unit)
	if err != nil {
		return nil, err
	}
	if enabled {
		return webresource.Success(v.Context, "Storage backups enabled.")
	}
	return webresource.Success(v.Context, "Storage backups disabled.")
}

// toggleVolumeStorage turns S3 on or off and saves the other fields of the form with it.
func toggleVolumeStorage(v *volumeCall) (*webauth.Response, error) {
	form := v.Form()
	on := !form.Boolean("saveToS3", false)
	if on {
		storages, err := v.Storages(v.Unit, form)
		if err != nil {
			return nil, err
		}
		if len(storages) == 0 {
			return webresource.Error(v.Context, "Select a usable S3 storage before enabling S3 backups.")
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

func runVolumeBackup(v *volumeCall) (*webauth.Response, error) {
	if err := v.Queue(v.Unit, true); err != nil {
		return nil, err
	}
	return webresource.Toasts(v.Context, inertia.P("redirect", v.link("executions")), webresource.Toast{Type: "success", Title: "Success", Text: "Storage backup queued."})
}

// runServiceSchedule is "Back up now" of a row on the page of a service.
func runServiceSchedule(p *webresource.Page) (*webauth.Response, error) {
	form := p.Form()
	if errs := form.Validate(nil, apiwrite.F("type", "required|string|in:database,storage"), apiwrite.F("uuid", "required|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if form.Text("type") == "storage" {
		v, err := findVolume(p, form.Text("uuid"))
		if missing, ok := errors.AsType[*webauth.Abort](err); ok {
			return webresource.Error(p.Context, webresource.E(missing.Message))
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
		return webresource.Success(p.Context, "Backup queued.")
	}
	databases, err := parts(p)
	if err != nil {
		return nil, err
	}
	for _, database := range databases {
		s, err := findSchedule(&databasePage{p, database}, form.Text("uuid"))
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
			return webresource.Error(p.Context, "The database must be running to start a backup.")
		}
		p.Unit.Dispatch(handoff.Job{Class: `App\Jobs\DatabaseBackupJob`, Args: handoff.Args{"backup": handoff.Model("ScheduledDatabaseBackup", s.ID())}})
		return webresource.Success(p.Context, "Backup queued.")
	}
	return nil, webauth.NotFound
}

func cleanVolumeFailed(v *volumeCall) (*webauth.Response, error) {
	count, err := v.Clean(v.Unit)
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return webresource.Toasts(v.Context, nil, webresource.Toast{Type: "info", Title: "Info", Text: "No safely removable failed backup entries found."})
	}
	return webresource.Success(v.Context, "Failed backup entries cleaned up.")
}

func cleanVolumeDeleted(v *volumeCall) (*webauth.Response, error) {
	count, err := v.CleanDeleted(v.Unit)
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return plainToast(v.Context, "info", "Info", "No deleted backup entries found.")
	}
	return plainToast(v.Context, "success", "Success", "Cleaned up "+strconv.FormatInt(count, 10)+" deleted backup entries.")
}

func retryVolumeRecovery(v *volumeCall) (*webauth.Response, error) {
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
		return webresource.Error(v.Context, "No pending recovery found for this backup execution.")
	}
	return webresource.Success(v.Context, "Backup recovery queued.")
}

func volumeFiles(c *webauth.Context, jobs func(*webauth.Context) *live.Deps, server *remote.Server) (*backupschedules.Files, error) {
	cache, err := cacheOf(c)
	return &backupschedules.Files{Deps: jobs(c), Server: server, Cache: cache}, err
}

// deleteVolumeSchedule asks for the password, then deletes the archives outside the transaction.
func deleteVolumeSchedule(jobs func(*webauth.Context) *live.Deps) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		var v *volumeCall
		var server *remote.Server
		response, err := inTransaction(c, func(u *apiwrite.Unit) (_ *webauth.Response, err error) {
			if v, err = openVolume(c, u, "delete"); err != nil {
				return nil, err
			}
			if err := c.EnsurePassword(c.Form().Text("password")); err != nil {
				return nil, err
			}
			server, err = serverOfPage(v.Page)
			return nil, err
		})
		if response != nil || err != nil {
			return response, err
		}
		files, err := volumeFiles(c, jobs, server)
		if err != nil {
			return nil, err
		}
		local, copies := chosen(c, "delete_associated_backups_locally"), chosen(c, "delete_associated_backups_s3")
		if err := files.DeleteVolumeSchedule(c, v.Volume, local, copies); err != nil {
			return c.JSON(http.StatusInternalServerError, inertia.P("message", "Could not delete the backup schedule: "+err.Error()))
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
		return c.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", "success", "title", "Success", "description", "Storage backup schedule deleted."), "redirect", c.Path(page, v.Place.Parameters()...)))
	}
}

const noExecution = "Backup execution not found."

func deleteVolumeExecution(jobs func(*webauth.Context) *live.Deps) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		var execution *apiwrite.Record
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
			server, err = serverOfPage(v.Page)
			return nil, err
		})
		if response != nil || err != nil {
			return response, err
		}
		files, err := volumeFiles(c, jobs, server)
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
		return plainToast(c, "success", "Success", "Backup deleted.")
	}
}

// answerDownload gives the link or the ID of a copy. It looks at the file on the server, so call it outside the transaction.
func answerDownload(c *webauth.Context, server *remote.Server, file, link string) (*webauth.Response, error) {
	response, err := prepareDownload(c, server, file, link)
	if response == nil && err == nil {
		return webresource.Error(c, tooManyDownloads)
	}
	return response, err
}

func downloadVolumeExecution(c *webauth.Context) (*webauth.Response, error) {
	var execution *apiwrite.Record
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
		if !apiwrite.Bool(execution.Raw("local_storage_deleted")) {
			server, err = serverOfPage(v.Page)
		}
		return nil, err
	})
	if response != nil || err != nil {
		return response, err
	}
	return answerDownload(c, server, execution.Text("filename"), c.RouteURL("download.volume-backup", "executionId", strconv.FormatInt(execution.ID(), 10)))
}
