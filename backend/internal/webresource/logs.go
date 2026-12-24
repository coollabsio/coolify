package webresource

import (
	"net/http"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webplace"
)

func init() {
	for _, kind := range Every {
		AddPage("project."+kind+".logs", logsPage)
	}
	layoutRoutes["resource.logs.timestamps"] = openLayout(saveLogTimestamps)
}

const maxLogLines = 50000

// logsPage is ResourceLogsController::show().
func logsPage(p *Page) (*webauth.Response, error) {
	if err := p.Authorize("view"); err != nil {
		return nil, err
	}
	timestamps := p.Record.Raw("is_include_timestamps")
	if p.Type == "application" {
		var err error
		if timestamps, err = p.setting("is_include_timestamps"); err != nil {
			return nil, err
		}
	}
	member := p.User.TeamByID(p.TeamID)
	url := func(name string) string {
		return p.Path("resource.logs."+name, "type", p.Type, "uuid", p.Record.UUID())
	}
	deployment := queryText(p, "pull_request_id")
	if deployment == "" {
		deployment = "0"
	}
	props, err := Frame(p, "Logs",
		"canReadLogs", p.CanIgnoringFile(),
		"canExportRawLogs", member != nil && member.Admin(),
		"timestamps", apiwrite.Bool(timestamps),
		"maxLines", maxLogLines,
		"selection", inertia.P("deployment", deployment, "service", queryText(p, "service"), "archive", queryText(p, "archive")),
		"urls", inertia.P("targets", url("targets"), "logs", url("read"), "copy", url("copy"), "download", url("download"), "timestamps", url("timestamps")))
	if err != nil {
		return nil, err
	}
	return p.Render("Resource/Logs", props)
}

// queryText is (string) $request->query($name) after TrimStrings.
func queryText(p *Page, name string) string { return phpvalue.Trim(p.Query(name)) }

// saveLogTimestamps is ResourceLogsController::timestamps(). A user who cannot change the resource gets the same answer.
func saveLogTimestamps(p *Page) (*webauth.Response, error) {
	in := p.Form()
	if err := invalid(in.Validate(nil, apiwrite.F("timestamps", "required|boolean"), apiwrite.F("container", "nullable|string|max:255"))); err != nil {
		return nil, err
	}
	shown := in.Boolean("timestamps", false)
	allowed, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	if allowed {
		owner, err := p.timestampsOwner(in.Text("container"))
		if err != nil {
			return nil, err
		}
		if owner != nil {
			if err := p.set(owner, "is_include_timestamps", shown); err != nil {
				return nil, err
			}
			if err := p.save(owner); err != nil {
				return nil, err
			}
		}
	}
	return p.JSON(http.StatusOK, inertia.P("timestamps", shown))
}

// timestampsOwner is the record that keeps the choice (SaveLogTimestamps). A database does not keep it.
func (p *Page) timestampsOwner(container string) (*apiwrite.Record, error) {
	switch p.Type {
	case "application":
		return webplace.First(p.Unit, "application_setting", "id", "application_id=$1", p.Record.ID())
	case "service":
		name := container
		if end := strings.LastIndex(name, "-"); end >= 0 {
			name = name[:end]
		}
		for _, kind := range []string{"service_application", "service_database"} {
			found, err := webplace.First(p.Unit, kind, "id", "service_id=$1 AND name=$2", p.Record.ID(), name)
			if err != nil || found != nil {
				return found, err
			}
		}
	}
	return nil, nil
}
