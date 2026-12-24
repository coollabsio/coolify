package webimagescan

import (
	"errors"
	"net/http"

	"app/internal/apivulnerabilities"
	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/webauth"
)

// Register adds the routes of the scan settings.
func Register(app *webauth.App) {
	app.Handle("image-scan.settings.show", settingsShow)
	app.Handle("image-scan.settings.update", settingsUpdate)
	app.Handle("image-scan.settings.remove-ignore", settingsRemoveIgnore)
}

// Props are ScanSettingsController::props(): the props of ScanSettings.svelte for a page that shows it. uuid is the uuid of
// the scope, the ID of a team as text, or nil for the instance.
func Props(c *webauth.Context, kind string, uuid any, embedded bool) (props inertia.Props, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		props, err = PropsIn(c, u, kind, uuid, embedded)
		return err
	})
	return props, err
}

// PropsIn is Props for a page that has a transaction already.
func PropsIn(c *webauth.Context, u *apiwrite.Unit, kind string, uuid any, embedded bool) (inertia.Props, error) {
	s, err := load(c, u, kind, uuid)
	if err != nil {
		return nil, err
	}
	state, err := s.state()
	return inertia.P("scopeType", kind, "scopeUuid", uuid, "embedded", embedded, "initial", state), err
}

// requested is the scope of the request. The type comes from the route.
func requested(c *webauth.Context) (kind string, uuid any, err error) {
	switch value := c.Form().Get("scope_uuid").(type) {
	case nil:
	case string, int64:
		uuid = apiwrite.String(value)
	default:
		return "", nil, webauth.NotFound
	}
	return c.Params["scope_type"], uuid, nil
}

func settingsShow(c *webauth.Context) (*webauth.Response, error) {
	kind, uuid, err := requested(c)
	if err != nil {
		return nil, err
	}
	props, err := Props(c, kind, uuid, false)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, props.Get("initial"))
}

// change runs fn on the scope of the request and answers with the toast that fn returns and the new state.
func change(c *webauth.Context, fn func(s *scope) (toast []any, err error)) (*webauth.Response, error) {
	kind, uuid, err := requested(c)
	if err != nil {
		return nil, err
	}
	var toast []any
	var state inertia.Props
	if err := c.Write(func(u *apiwrite.Unit) error {
		s, err := load(c, u, kind, uuid)
		if err != nil {
			return err
		}
		if toast, err = fn(s); err != nil {
			return err
		}
		if s, err = load(c, u, kind, uuid); err == nil {
			state, err = s.state()
		}
		return err
	}); err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("toasts", []any{toast}, "settings", state))
}

// field is a field of the form: the column that it changes and its rules.
type field struct {
	column string
	rules  []any
	// kind is the only scope of a field that is not a scan rule.
	kind string
}

var fields = map[string]field{
	"gateMode":       {"gate_mode", []any{"in:off,on,strict"}, ""},
	"onScanError":    {"on_scan_error", []any{"in:deploy,block"}, ""},
	"countMedium":    {"count_medium", []any{"boolean"}, ""},
	"appScanEnabled": {"is_image_scan_enabled", []any{"required", "in:1,0"}, "application"},
	"buildsByTeam":   {"image_builds_by_team", []any{"nullable", "in:1,0"}, "application"},
	"scanNewServers": {"scan_images_on_new_servers", []any{"required", "in:1,0"}, "team"},
}

// settingsUpdate changes one field.
func settingsUpdate(c *webauth.Context) (*webauth.Response, error) {
	kind, _, err := requested(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	var name string
	switch value := in.Get("field").(type) {
	case []any, *apiwrite.Map:
		return nil, errors.New("the field of the scan settings is a list")
	default:
		name = apiwrite.String(value)
	}
	switch in.Get("value").(type) {
	case nil, string:
	default:
		return nil, &webauth.Abort{Status: http.StatusUnprocessableEntity}
	}
	f, known := fields[name]
	if !known || f.kind == "" && (kind == "database" || kind == "service") {
		return nil, webauth.NotFound
	}
	return change(c, func(s *scope) ([]any, error) {
		if f.kind != "" && f.kind != s.kind {
			return nil, webauth.NotFound
		}
		if err := s.authorize(); err != nil {
			return nil, err
		}
		rules := f.rules
		if f.kind == "" {
			// No level is above the instance, so it needs a value.
			first := "nullable"
			if s.record == nil {
				first = "required"
			}
			rules = append([]any{first}, rules...)
		}
		form := apiwrite.Input{Map: apiwrite.M(name, in.Get("value"))}
		if errs := form.Validate(nil, apiwrite.F(name, rules...)); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		if name == "gateMode" && s.settings != nil && s.settings.Raw("is_image_scan_enabled") != true {
			return []any{"error", nil, "Turn on the scan for this app first."}, nil
		}
		if err := s.save(f, form.Text(name)); err != nil {
			return nil, err
		}
		return []any{"success", nil, "Saved."}, s.u.Audit("ui.image_scan.settings_updated",
			apiwrite.M("team_id", s.teamID(), "scope", s.kind, "scope_uuid", s.uuid, "changed_fields", []any{f.column}))
	})
}

// save stores a valid value. An empty value inherits.
func (s *scope) save(f field, text string) error {
	var value any
	if text != "" {
		value = text
	}
	if f.column != "gate_mode" && f.column != "on_scan_error" && value != nil {
		value = text == "1"
	}
	record := s.record
	switch f.kind {
	case "":
		var err error
		if record, err = s.policy(); err != nil {
			return err
		}
	case "application":
		record = s.settings
	}
	if err := record.Set(f.column, value); err != nil {
		return err
	}
	if err := s.u.Save(record); err != nil || f.column != "count_medium" {
		return err
	}
	// The stored statuses count medium problems by this rule.
	switch s.kind {
	case "application":
		return s.refresh()
	case "instance":
		return s.refreshAllTeams()
	}
	refreshTeam(s.u, *s.team)
	return nil
}

func (s *scope) refresh() error {
	return apivulnerabilities.RefreshResource(s.u, *s.team, s.kind, s.record.UUID())
}

func refreshTeam(u *apiwrite.Unit, team int64) {
	u.Dispatch(handoff.Job{Class: `App\Jobs\RefreshImageScanSummariesJob`, Args: handoff.Args{"teamId": team, "serverId": nil}})
}

// refreshAllTeams refreshes every team with a scan.
func (s *scope) refreshAllTeams() error {
	rows, err := s.u.Tx.QueryContext(s.u.Ctx, `SELECT DISTINCT team_id FROM servers WHERE deleted_at IS NULL AND id IN (SELECT server_id FROM image_scans) ORDER BY team_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var team int64
		if err := rows.Scan(&team); err != nil {
			return err
		}
		refreshTeam(s.u, team)
	}
	return rows.Err()
}

// settingsRemoveIgnore removes an ignore of the scope.
func settingsRemoveIgnore(c *webauth.Context) (*webauth.Response, error) {
	uuid, _ := c.Form().Get("uuid").(string)
	if uuid == "" {
		return nil, webauth.NotFound
	}
	return change(c, func(s *scope) ([]any, error) {
		ignore, err := s.ownIgnore(uuid)
		if err != nil {
			return nil, err
		}
		if ignore == nil {
			return nil, webauth.NotFound
		}
		if err := s.authorize(); err != nil {
			return nil, err
		}
		if err := s.u.Delete(ignore); err != nil {
			return nil, err
		}
		if s.kind == "team" {
			refreshTeam(s.u, *s.team)
		} else if err := s.refresh(); err != nil {
			return nil, err
		}
		return []any{"success", nil, "Removed."}, s.u.Audit("ui.image_scan.ignore_removed", apiwrite.M("team_id", ignore.Raw("team_id"), "scope", s.kind,
			"scope_uuid", s.uuid, "vulnerability_id", ignore.Get("vulnerability_id"), "package", ignore.Get("package")))
	})
}
