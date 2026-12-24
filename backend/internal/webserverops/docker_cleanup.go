package webserverops

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/schedule"
	"app/internal/webauth"
	"app/internal/webservers"
)

const (
	shownExecutions  = 20
	cleanupStarted   = "Manual cleanup job started. Depending on the amount of data, this might take a while."
	invalidCleanup   = "Invalid Cron / Human expression for Docker Cleanup Frequency."
	schedulerPulse   = "scheduled-job-manager:heartbeat"
	noCommandOutput  = "No output returned."
	cleanupRowsQuery = `SELECT id,uuid,COALESCE(status,''),created_at,finished_at,COALESCE(message,'')<>'' FROM docker_cleanup_executions WHERE server_id=$1 ORDER BY created_at DESC`
)

// cleanupFields are the form fields of the page with their columns, in the order of PHP.
var cleanupFields = []struct{ name, column string }{
	{"forceDockerCleanup", "force_docker_cleanup"}, {"dockerCleanupFrequency", "docker_cleanup_frequency"}, {"dockerCleanupThreshold", "docker_cleanup_threshold"},
	{"deleteUnusedVolumes", "delete_unused_volumes"}, {"deleteUnusedNetworks", "delete_unused_networks"},
	{"disableApplicationImageRetention", "disable_application_image_retention"},
}

func dockerCleanupPage(c *webauth.Context) (*webauth.Response, error) {
	s, missing, err := pageServer(c)
	if s == nil {
		return missing, err
	}
	return renderCleanup(c, s, nil, nil)
}

// renderCleanup is ServerDockerCleanupController::show(). form has the values of a refused form.
func renderCleanup(c *webauth.Context, s *webservers.Server, form, failed inertia.Props) (*webauth.Response, error) {
	status, err := cleanupStatus(c, s)
	if err != nil {
		return nil, err
	}
	executions, err := cleanupExecutions(c, s)
	if err != nil {
		return nil, err
	}
	if form == nil {
		form = inertia.P("forceDockerCleanup", s.Is("force_docker_cleanup"), "dockerCleanupFrequency", cleanupFrequency(s),
			"dockerCleanupThreshold", s.Number("docker_cleanup_threshold"), "deleteUnusedVolumes", s.Is("delete_unused_volumes"),
			"deleteUnusedNetworks", s.Is("delete_unused_networks"), "disableApplicationImageRetention", s.Is("disable_application_image_retention"))
	}
	path := func(route string) string { return serverPath(c, s, "server.docker-cleanup."+route) }
	props := inertia.P("title", titled(s, "Docker Cleanup"), "canUpdate", s.Admin(c), "isCloud", c.App.Write.Cloud, "cleanupStatus", status, "form", form,
		"executions", executions, "urls", inertia.P("update", path("update"), "run", path("run"), "executions", path("executions"), "download", path("executions")))
	if len(failed) > 0 {
		props = props.With("errors", failed)
	}
	return webservers.Render(c, s, "server.docker-cleanup", "Server/DockerCleanup", props)
}

// cleanupFrequency is $settings->docker_cleanup_frequency, with "daily" as the cron expression.
func cleanupFrequency(s *webservers.Server) any {
	if s.Settings.Get("docker_cleanup_frequency") == nil {
		return nil
	}
	return apiwrite.TranslateCron(s.Setting("docker_cleanup_frequency"))
}

// cleanupStatus is LoadDockerCleanupStatus. A cleanup is stale when the last one is older than two intervals of its schedule.
func cleanupStatus(c *webauth.Context, s *webservers.Server) (inertia.Props, error) {
	env, err := webservers.Environment(c)
	if err != nil {
		return nil, err
	}
	_, healthy, err := env.Cache.Get(c, schedulerPulse)
	if err != nil {
		return nil, err
	}
	var last sql.NullTime
	err = c.App.DB.QueryRowContext(c, `SELECT created_at FROM docker_cleanup_executions WHERE server_id=$1 ORDER BY created_at DESC LIMIT 1`, s.ID).Scan(&last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	stale, shown := false, any(nil)
	if last.Valid {
		now := c.App.Now().UTC()
		shown = phptime.Ago(last.Time, now)
		frequency, saved := cleanupFrequency(s).(string)
		if !saved {
			frequency = "0 0 * * *"
		}
		if cron, err := schedule.Parse(frequency); err == nil {
			if first, err := cron.Next(now); err == nil {
				if second, err := cron.Next(first); err == nil {
					stale = now.Sub(last.Time) > max(2*second.Sub(first), 10*time.Minute)
				}
			}
		}
	}
	return inertia.P("isCleanupStale", stale, "lastExecutionTime", shown, "isSchedulerHealthy", healthy), nil
}

// cleanupExecutions are the latest cleanups for the list.
func cleanupExecutions(c *webauth.Context, s *webservers.Server) ([]inertia.Props, error) {
	out := []inertia.Props{}
	labels := map[string]string{"success": "Success", "running": "In progress", "failed": "Failed"}
	err := scan(c, cleanupRowsQuery+fmt.Sprintf(" LIMIT %d", shownExecutions), func(rows *sql.Rows) error {
		var id int64
		var uuid, status string
		var created, finished sql.NullTime
		var hasMessage bool
		if err := rows.Scan(&id, &uuid, &status, &created, &finished, &hasMessage); err != nil {
			return err
		}
		now := c.App.Now()
		if !created.Valid {
			created.Time = now
		}
		label, known := labels[status]
		if !known {
			label = apiwrite.Headline(status)
		}
		summary := "Cleanup is currently running"
		if status != "running" {
			duration, ended := "", now
			if finished.Valid {
				duration, ended = phptime.Duration(created.Time, finished.Time), finished.Time
			}
			summary = duration + " · finished " + phptime.Ago(ended, now)
		}
		out = append(out, inertia.P("id", id, "uuid", uuid, "status", status, "statusLabel", label,
			"startedAt", phptime.InServerZone(created.Time, s.Setting("server_timezone")), "summary", summary, "hasMessage", hasMessage))
		return nil
	}, s.ID)
	return out, err
}

// dockerCleanupUpdate is ServerDockerCleanupController::update(). A refused form keeps the values that the user entered.
func dockerCleanupUpdate(c *webauth.Context) (*webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	in, values, form := c.Form(), apiwrite.M(), inertia.Props{}
	for _, field := range []string{"dockerCleanupFrequency", "dockerCleanupThreshold", "forceDockerCleanup", "deleteUnusedVolumes", "deleteUnusedNetworks", "disableApplicationImageRetention"} {
		value := in.Get(field)
		switch value.(type) {
		case []any, *apiwrite.Map:
			value = nil
		}
		values.Set(field, value)
		form = append(form, inertia.Prop{Name: field, Value: value})
	}
	var failed inertia.Props
	err = saveCleanup(c, s, apiwrite.Input{Map: values})
	switch text, ok := messageOf(err); {
	case err == nil:
		form = nil
		flashToast(c, "success", "Server updated.")
	case ok:
		var invalid invalidForm
		if errors.As(err, &invalid) {
			failed = firstMessages(invalid.Errors)
		}
		if text == invalidCleanup {
			form = form.With("dockerCleanupFrequency", cleanupFrequency(s))
		}
		flashToast(c, "error", escape(text))
	default:
		return nil, err
	}
	webservers.RenderAs(c, s, "server.docker-cleanup")
	if s, err = webservers.Load(c, c.App.DB, s.ID); err != nil {
		return nil, err
	}
	return renderCleanup(c, s, form, failed)
}

// saveCleanup is UpdateDockerCleanupSettings.
func saveCleanup(c *webauth.Context, s *webservers.Server, in apiwrite.Input) error {
	if err := s.Authorize(c); err != nil {
		return err
	}
	if errs := in.Validate(nil, apiwrite.F("dockerCleanupFrequency", "string", "required"), apiwrite.F("dockerCleanupThreshold", "integer", "min:1", "max:99"),
		apiwrite.F("forceDockerCleanup", "boolean"), apiwrite.F("deleteUnusedVolumes", "boolean"), apiwrite.F("deleteUnusedNetworks", "boolean"),
		apiwrite.F("disableApplicationImageRetention", "boolean")); errs.Any() {
		return invalidForm{errs}
	}
	if !apiwrite.ValidateCron(in.Text("dockerCleanupFrequency")) {
		return refusal(invalidCleanup)
	}
	return s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		for _, field := range cleanupFields {
			if err := settings.Set(field.column, in.Get(field.name)); err != nil {
				return err
			}
		}
		changed := settings.ChangedFields()
		if err := u.Save(settings); err != nil || len(changed) == 0 {
			return err
		}
		return u.Audit("ui.server.docker_cleanup.updated", webservers.AuditContext(server, "changed_fields", changed))
	})
}

// dockerCleanupRun is ServerDockerCleanupController::run().
func dockerCleanupRun(c *webauth.Context) (*webauth.Response, error) {
	s, err := ownServer(c)
	if err != nil {
		return nil, err
	}
	err = s.Change(c, func(u *apiwrite.Unit, server, settings *apiwrite.Record) error {
		volumes, networks := apiwrite.Bool(settings.Get("delete_unused_volumes")), apiwrite.Bool(settings.Get("delete_unused_networks"))
		u.Dispatch(handoff.Job{Class: `App\Jobs\DockerCleanupJob`, Args: handoff.Args{"server": handoff.Model("Server", server.ID()), "manualCleanup": true,
			"deleteUnusedVolumes": volumes, "deleteUnusedNetworks": networks}})
		return u.Audit("ui.server.docker_cleanup_started", webservers.AuditContext(server, "delete_unused_volumes", volumes, "delete_unused_networks", networks))
	})
	if err != nil {
		return dialogError(c, err)
	}
	return dialog(c, "success", cleanupStarted)
}

// dockerCleanupExecutions is ServerDockerCleanupController::executions(): the list, and the output of the opened cleanup.
func dockerCleanupExecutions(c *webauth.Context) (*webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("selected", "nullable", "integer")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	var selected any
	if wanted := in.Get("selected"); wanted != nil {
		var id int64
		var status, message, log *string
		err := c.App.DB.QueryRowContext(c, `SELECT id,status,message,cleanup_log FROM docker_cleanup_executions WHERE server_id=$1 AND id=$2`, s.ID, apiwrite.Int(wanted)).
			Scan(&id, &status, &message, &log)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			selected = inertia.P("id", id, "status", status, "message", textOf(message), "cleanupLog", cleanupLog(textOf(log)))
		}
	}
	executions, err := cleanupExecutions(c, s)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("executions", executions, "selected", selected))
}

func textOf(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// cleanupLog lists the commands of a cleanup. A log that is one value is one command, as with collect().
func cleanupLog(raw string) []inertia.Props {
	out := []inertia.Props{}
	value, _ := apiwrite.Decode([]byte(raw))
	list, ok := value.([]any)
	if !ok && apiwrite.Bool(value) {
		list = []any{value}
	}
	for _, item := range list {
		result, _ := item.(*apiwrite.Map)
		output := apiwrite.String(result.Get("output"))
		if phpvalue.Trim(output) == "" {
			output = noCommandOutput
		}
		out = append(out, inertia.P("command", apiwrite.String(result.Get("command")), "output", output))
	}
	return out
}

// dockerCleanupDownload is ServerDockerCleanupController::download().
func dockerCleanupDownload(c *webauth.Context) (*webauth.Response, error) {
	s, err := webservers.Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	var uuid string
	var message *string
	err = c.App.DB.QueryRowContext(c, `SELECT uuid,message FROM docker_cleanup_executions WHERE server_id=$1 AND uuid=$2`, s.ID, c.Params["execution_uuid"]).Scan(&uuid, &message)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, webauth.Missing("DockerCleanupExecution")
	}
	if err != nil {
		return nil, err
	}
	return webauth.Download("text/html; charset=utf-8", "attachment; filename=docker-cleanup-"+uuid+".log", -1, func(w io.Writer) error {
		_, err := io.Copy(w, strings.NewReader(textOf(message)))
		return err
	}), nil
}
