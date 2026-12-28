package servers

import (
	"fmt"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/containerlogs"
	"app/internal/cryptreader"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/models"
)

const sentinelContainer = "coolify-sentinel"

// findSentinel finds the server and checks viewSentinel.
func findSentinel(c *webauth.Context, uuid string) (*Server, error) {
	s, err := findOrPlain404(c, uuid)
	if err == nil {
		err = s.Authorize(c)
	}
	return s, err
}

func (s *Server) local(c *webauth.Context) bool { return c.App.Env == "local" }

// sentinelForm is ServerSentinelController::form().
func (s *Server) sentinelForm(c *webauth.Context) (inertia.Props, error) {
	var token any
	if sealed := s.Setting("sentinel_token"); sealed != "" {
		text, err := cryptreader.String(c.App.Crypt, sealed)
		if err != nil {
			return nil, err
		}
		token = text
	}
	return inertia.P(
		"sentinelCustomUrl", s.Settings.Get("sentinel_custom_url"), "sentinelToken", token,
		"isSentinelDebugEnabled", s.Is("is_sentinel_debug_enabled"), "isContainerLogArchiveEnabled", s.Is("is_container_log_archive_enabled"),
		"logArchiveMaxFileMb", s.Number("log_archive_max_file_mb"), "logArchiveMaxTotalMb", s.Number("log_archive_max_total_mb"),
		"logArchiveRetentionDays", s.Number("log_archive_retention_days"), "isSentinelPullEnabled", s.Is("is_sentinel_pull_enabled")), nil
}

func (s *Server) sentinelState(c *webauth.Context) (inertia.Props, error) {
	cached, err := c.App.Cached(c, fmt.Sprintf("sentinel:push-problem:%d", s.ID))
	if err != nil {
		return nil, err
	}
	var problem any
	if value, err := phpserialize.FromCache(cached); err == nil {
		if text, ok := value.Str(); ok && cached != "" {
			problem = text
		}
	}
	return inertia.P("status", s.SentinelStatus(c.App.Now()), "pushProblem", problem), nil
}

// Sentinel is ServerSentinelController::show().
func Sentinel(c *webauth.Context) (*webauth.Response, error) {
	s, err := findSentinel(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	// The token of Sentinel is only on the page of a server that works.
	var settings any
	if s.Functional() {
		form, err := s.sentinelForm(c)
		if err != nil {
			return nil, err
		}
		state, err := s.sentinelState(c)
		if err != nil {
			return nil, err
		}
		var build any
		if s.IsBuild() && !s.IsSwarm() {
			build = s.Is("is_build_server_sentinel_enabled")
		}
		link := func(route string) string { return c.Path("server.sentinel."+route, "server_uuid", s.UUID) }
		settings = inertia.P("unavailableReason", phpvalue.OrNil(s.sentinelUnavailable()), "buildServerSentinelEnabled", build, "isLocalhost", s.IsLocalhost(),
			"isDev", s.local(c), "canUpdate", s.Admin(c), "canManage", s.Admin(c), "form", form, "state", state, "restartTimeoutSeconds", int(s.firstReport().Seconds()),
			"urls", inertia.P("save", link("save"), "instantSave", link("instant-save"), "command", link("command"),
				"status", c.Path("server.sentinel.status", "uuid", s.UUID), "logs", link("logs")))
	}
	return Render(c, s, "server.sentinel", "Server/Sentinel", inertia.P("title", "Sentinel Configuration | Coolify", "functional", s.Functional(), "teamId", s.TeamID, "sentinel", settings))
}

// SentinelStatusJSON is ServerSentinelController::status().
func SentinelStatusJSON(c *webauth.Context) (*webauth.Response, error) {
	s, err := findSentinel(c, c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	state, err := s.sentinelState(c)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, state)
}

// SentinelLogs is ServerSentinelController::logs().
func SentinelLogs(c *webauth.Context) (*webauth.Response, error) {
	s, err := findSentinel(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	reason := s.sentinelUnavailable()
	var status any
	if reason == "" {
		label, kind := "Out of sync", "warning"
		switch s.SentinelStatus(c.App.Now()) {
		case "waiting":
			label, kind = "Waiting for first report", "neutral"
		case "in_sync":
			label, kind = "In sync", "success"
		}
		status = inertia.P("label", label, "type", kind)
	}
	link := func(route string) string { return c.Path("server.sentinel-logs."+route, "uuid", s.UUID) }
	return Render(c, s, "server.sentinel.logs", "Server/SentinelLogs", inertia.P("title", "Sentinel Logs | Coolify", "unavailableReason", phpvalue.OrNil(reason), "status", status,
		"canReadLogs", s.Admin(c), "canExportRawLogs", s.Admin(c), "container", sentinelContainer, "timezone", s.Settings.Get("server_timezone"),
		"maxLines", containerlogs.MaxViewerLines, "urls", inertia.P("logs", link("logs"), "copy", link("copy"), "download", link("download"))))
}

// The log routes of the Sentinel container.
var (
	SentinelLogLines    = ContainerLogs(sentinelContainer)
	SentinelLogCopy     = ContainerLogsExport(sentinelContainer, false)
	SentinelLogDownload = ContainerLogsExport(sentinelContainer, true)
)

// sentinelAnswer is ServerSentinelController::answer().
func (s *Server) sentinelAnswer(c *webauth.Context, restarting, withForm bool, list ...toast) (*webauth.Response, error) {
	out := inertia.P("toasts", toastRows(list), "restarting", restarting)
	if withForm {
		current, err := s.reload(c)
		if err != nil {
			return nil, err
		}
		form, err := current.sentinelForm(c)
		if err != nil {
			return nil, err
		}
		out = out.With("form", form)
	}
	return c.JSON(http.StatusOK, out)
}

func (s *Server) sentinelFailure(c *webauth.Context, restarting bool, err error) (*webauth.Response, error) {
	text, ok := webaction.Escaped(err)
	if !ok {
		return nil, err
	}
	return s.sentinelAnswer(c, restarting, false, toast{kind: "error", html: text})
}

// saveSentinel is UpdateSentinelSettings with the audit of the page. It gives the names of the changed columns.
func (s *Server) saveSentinel(c *webauth.Context, alwaysAudit bool) (changed []string, err error) {
	in := c.Form()
	values := apiwrite.M("sentinelToken", scalar(in, "sentinelToken"), "sentinelCustomUrl", scalar(in, "sentinelCustomUrl"))
	columns := apiwrite.M("sentinel_token", values.Get("sentinelToken"), "sentinel_custom_url", values.Get("sentinelCustomUrl"),
		"is_sentinel_debug_enabled", in.Boolean("isSentinelDebugEnabled", false))
	for _, field := range [][2]string{{"isContainerLogArchiveEnabled", "is_container_log_archive_enabled"}, {"logArchiveMaxFileMb", "log_archive_max_file_mb"},
		{"logArchiveMaxTotalMb", "log_archive_max_total_mb"}, {"logArchiveRetentionDays", "log_archive_retention_days"}, {"isSentinelPullEnabled", "is_sentinel_pull_enabled"}} {
		if !in.Has(field[0]) {
			continue
		}
		if field[1][:3] == "is_" {
			columns.Set(field[1], in.Boolean(field[0], false))
			continue
		}
		values.Set(field[0], scalar(in, field[0]))
		columns.Set(field[1], scalar(in, field[0]))
	}
	err = s.Change(c, func(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting) error {
		if err := webaction.Validate(apiwrite.Input{Map: values}, nil,
			apiwrite.F("sentinelToken", "required", "string", "max:500", `regex:/\A[a-zA-Z0-9._\-+=\/]+\z/`),
			apiwrite.F("sentinelCustomUrl", "nullable", "url"),
			apiwrite.F("logArchiveMaxFileMb", "sometimes", "required", "integer", "min:1", "max:1024"),
			apiwrite.F("logArchiveMaxTotalMb", "sometimes", "required", "integer", "min:1", "max:102400"),
			apiwrite.F("logArchiveRetentionDays", "sometimes", "required", "integer", "min:1", "max:365")); err != nil {
			return err
		}
		if changed, err = ChangeSettings(u, settings, columns); err != nil || len(changed) == 0 && !alwaysAudit {
			return err
		}
		return u.Audit("ui.server.sentinel.updated", AuditContext(server, "changed_fields", changed))
	})
	return changed, err
}

// SentinelSave is ServerSentinelController::save().
func SentinelSave(c *webauth.Context) (*webauth.Response, error) {
	s, err := findOrPlain404(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	if !s.Admin(c) {
		return s.sentinelFailure(c, false, webauth.Forbidden)
	}
	if _, err := s.saveSentinel(c, true); err != nil {
		return s.sentinelFailure(c, true, err)
	}
	return s.sentinelAnswer(c, true, true, toast{kind: "success", html: "Sentinel settings updated. Restarting Sentinel."})
}

// SentinelInstantSave is ServerSentinelController::instantSave().
func SentinelInstantSave(c *webauth.Context) (*webauth.Response, error) {
	s, err := findOrPlain404(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	if !s.Admin(c) {
		return s.sentinelFailure(c, false, webauth.Forbidden)
	}
	changed, err := s.saveSentinel(c, false)
	if err != nil {
		return s.sentinelFailure(c, false, err)
	}
	if len(changed) == 0 {
		return s.sentinelAnswer(c, false, true)
	}
	return s.sentinelAnswer(c, true, true, toast{kind: "info", html: "Restarting Sentinel."})
}

// SentinelCommand is ServerSentinelController::command().
func SentinelCommand(c *webauth.Context) (*webauth.Response, error) {
	s, err := findOrPlain404(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("command", "required", "string", "in:restart,regenerate-token,restore-defaults,toggle-build-server"),
		apiwrite.F("customImage", "nullable", "string", "max:255")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	command := in.Text("command")
	if command == "toggle-build-server" {
		return s.toggleBuildSentinel(c)
	}
	if !s.Admin(c) {
		return s.sentinelFailure(c, false, webauth.Forbidden)
	}
	if reason := s.sentinelUnavailable(); command == "restart" && reason != "" {
		return s.sentinelFailure(c, false, webauth.Refusal(reason))
	}
	event, answer, restarting := "restarted", toast{kind: "info", html: "Restarting Sentinel."}, true
	run := func(u *apiwrite.Unit, _ *models.Server, _ *models.ServerSetting) error {
		var image any
		if s.local(c) {
			image = in.Get("customImage")
		}
		args := modelArgs(s.ID)
		args["restart"], args["latestVersion"], args["customImage"] = true, nil, image
		u.Dispatch(handoff.Job{Class: `App\Actions\Server\StartSentinel`, Args: args})
		return nil
	}
	switch command {
	case "regenerate-token":
		event, answer.kind, answer.html = "token_regenerated", "success", "Token regenerated. Restarting Sentinel."
		run = func(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting) error {
			row, err := models.Record(u.Ctx, server)
			if err != nil {
				return err
			}
			record, err := models.Record(u.Ctx, settings)
			if err != nil {
				return err
			}
			if err := u.GenerateSentinelToken(record, row); err != nil {
				return err
			}
			return u.Save(record)
		}
	case "restore-defaults":
		restarting = false
		event, answer.kind, answer.html = "defaults_restored", "success", "Default Sentinel configuration restored. Restarting Sentinel."
		run = func(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting) error {
			row, err := models.Record(u.Ctx, server)
			if err != nil {
				return err
			}
			address, err := u.SentinelURL(row)
			if err != nil {
				return err
			}
			if err := models.UpdateQuietly(u.Ctx, settings, apiwrite.M("sentinel_custom_url", address, "sentinel_metrics_refresh_rate_seconds", 10, "sentinel_metrics_history_days", 7,
				"sentinel_push_interval_seconds", 60, "is_sentinel_debug_enabled", false)); err != nil {
				return err
			}
			u.RestartSentinel(s.ID)
			return nil
		}
	}
	err = s.Change(c, func(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting) error {
		if err := run(u, server, settings); err != nil {
			return err
		}
		return u.Audit("ui.server.sentinel."+event, AuditContext(server))
	})
	if err != nil {
		return s.sentinelFailure(c, restarting, err)
	}
	return s.sentinelAnswer(c, true, command == "restore-defaults", answer)
}

// toggleBuildSentinel is RunSentinelCommand::toggleBuildServer().
func (s *Server) toggleBuildSentinel(c *webauth.Context) (*webauth.Response, error) {
	if err := s.Authorize(c); err != nil {
		return nil, err
	}
	if !s.IsBuild() || s.IsSwarm() {
		return nil, &webauth.Abort{Status: http.StatusUnprocessableEntity}
	}
	enabled := !s.Is("is_build_server_sentinel_enabled")
	err := s.Change(c, func(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting) error {
		if err := models.Update(u.Ctx, settings, apiwrite.M("is_build_server_sentinel_enabled", enabled)); err != nil {
			return err
		}
		return u.Audit("ui.server.sentinel.updated", AuditContext(server, "changed_fields", []string{"is_build_server_sentinel_enabled"}))
	})
	if err != nil {
		return nil, err
	}
	if enabled {
		return s.sentinelAnswer(c, true, false, toast{kind: "success", html: "Sentinel turned on. Starting Sentinel."})
	}
	return s.sentinelAnswer(c, false, false, toast{kind: "success", html: "Sentinel turned off. Stopping Sentinel."})
}
