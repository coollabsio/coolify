package webservers

import (
	"errors"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/containerlogs"
	"app/internal/inertia"
	"app/internal/remote"
	"app/internal/webauth"
)

// logLines is the line count of the log viewer: -1 is every line.
func logLines(c *webauth.Context) int64 {
	lines, _ := integer(c.Form().Get("lines"))
	switch {
	case lines == -1:
		return -1
	case lines <= 0:
		return 1000
	}
	return min(lines, containerlogs.MaxViewerLines)
}

// logServer finds the server of a log request. It is nil when the user cannot read its logs.
func logServer(c *webauth.Context) (*Server, error) {
	s, err := Find(c, c.Params["uuid"])
	if abort := (*webauth.Abort)(nil); errors.As(err, &abort) && abort.Status == http.StatusNotFound {
		return nil, nil
	}
	if err != nil || !s.Admin(c) {
		return nil, err
	}
	return s, nil
}

// ContainerLogs gives the lines of a container that Coolify runs on the server (GetLogs::getLogs()).
func ContainerLogs(container string) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		lines := logLines(c)
		answer := func(logs string) (*webauth.Response, error) {
			return c.JSON(http.StatusOK, inertia.P("logs", logs, "lines", lines))
		}
		s, err := logServer(c)
		if err != nil {
			return nil, err
		}
		if s == nil {
			return answer("Unauthorized.")
		}
		if !s.Functional() {
			return answer("")
		}
		since, _ := c.Input["since"].(string)
		flags, ok := containerlogs.SinceFlags(since)
		if !ok {
			flags = "-n " + containerlogs.Tail(lines) + " -t"
		}
		logs, err := containerlogs.View(c, c.App.Write.Remote, s.Server.Server, s.IsSwarm(), container, flags, containerlogs.MaxDisplay, true)
		if err != nil {
			return nil, err
		}
		return answer(logs)
	}
}

// ContainerLogsExport gives the text to copy or to download. It has no secrets, unless the user turns off the option.
func ContainerLogsExport(container string, download bool) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		in := c.Form()
		if errs := in.Validate(nil, apiwrite.F("hide_secrets", "nullable", "boolean")); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		s, err := logServer(c)
		if err != nil {
			return nil, err
		}
		if s == nil || !s.Functional() {
			return c.JSON(http.StatusOK, inertia.P("logs", ""))
		}
		timestamps, flags, limit := in.Boolean("timestamps", true), "", containerlogs.MaxDownload
		if !download {
			flags, limit = "-n "+containerlogs.Tail(logLines(c)), containerlogs.MaxDisplay
		}
		if timestamps {
			flags += " -t"
		}
		logs, err := containerlogs.View(c, c.App.Write.Remote, s.Server.Server, s.IsSwarm(), container, flags, limit, timestamps)
		if err != nil {
			return nil, err
		}
		if in.Boolean("hide_secrets", true) {
			logs = remote.Redact(logs, nil, nil)
		}
		return c.JSON(http.StatusOK, inertia.P("logs", logs))
	}
}
