package imagescan

import (
	"errors"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/scansettings"
	"app/internal/webauth"
)

// Register adds the routes of the scan settings.
func Register(app *webauth.App) {
	app.Handle("image-scan.settings.show", ShowSettings)
	app.Handle("image-scan.settings.update", UpdateSettings)
	app.Handle("image-scan.settings.remove-ignore", RemoveIgnore)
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

func ShowSettings(c *webauth.Context) (*webauth.Response, error) {
	kind, uuid, err := requested(c)
	if err != nil {
		return nil, err
	}
	props, err := scansettings.Props(c, kind, uuid, false)
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, props.Get("initial"))
}

// change runs fn on the scope of the request and answers with the toast that fn returns and the new state.
func change(c *webauth.Context, fn func(s *scansettings.Scope) (toast []any, err error)) (*webauth.Response, error) {
	kind, uuid, err := requested(c)
	if err != nil {
		return nil, err
	}
	var toast []any
	var state inertia.Props
	if err := c.Write(func(u *apiwrite.Unit) error {
		s, err := scansettings.Load(c, u, kind, uuid)
		if err != nil {
			return err
		}
		if toast, err = fn(s); err != nil {
			return err
		}
		if s, err = scansettings.Load(c, u, kind, uuid); err == nil {
			state, err = s.State()
		}
		return err
	}); err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("toasts", []any{toast}, "settings", state))
}

// UpdateSettings changes one field.
func UpdateSettings(c *webauth.Context) (*webauth.Response, error) {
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
	f, known := scansettings.Fields[name]
	if !known || f.Kind == "" && (kind == "database" || kind == "service") {
		return nil, webauth.NotFound
	}
	return change(c, func(s *scansettings.Scope) ([]any, error) {
		if f.Kind != "" && f.Kind != s.Kind {
			return nil, webauth.NotFound
		}
		if err := s.Authorize(); err != nil {
			return nil, err
		}
		rules := f.Rules
		if f.Kind == "" {
			// No level is above the instance, so it needs a value.
			first := "nullable"
			if s.Record == nil {
				first = "required"
			}
			rules = append([]any{first}, rules...)
		}
		form := apiwrite.Input{Map: apiwrite.M(name, in.Get("value"))}
		if errs := form.Validate(nil, apiwrite.F(name, rules...)); errs.Any() {
			return nil, webauth.Errors(errs)
		}
		if name == "gateMode" && s.Settings != nil && s.Settings.Raw("is_image_scan_enabled") != true {
			return []any{"error", nil, "Turn on the scan for this app first."}, nil
		}
		if err := s.Save(f, form.Text(name)); err != nil {
			return nil, err
		}
		return []any{"success", nil, "Saved."}, s.Unit.Audit("ui.image_scan.settings_updated",
			apiwrite.M("team_id", s.TeamID(), "scope", s.Kind, "scope_uuid", s.UUID, "changed_fields", []any{f.Column}))
	})
}

// RemoveIgnore removes an ignore of the scope.
func RemoveIgnore(c *webauth.Context) (*webauth.Response, error) {
	uuid, _ := c.Form().Get("uuid").(string)
	if uuid == "" {
		return nil, webauth.NotFound
	}
	return change(c, func(s *scansettings.Scope) ([]any, error) {
		ignore, err := s.OwnIgnore(uuid)
		if err != nil {
			return nil, err
		}
		if ignore == nil {
			return nil, webauth.NotFound
		}
		if err := s.Authorize(); err != nil {
			return nil, err
		}
		if err := s.Unit.Delete(ignore); err != nil {
			return nil, err
		}
		if s.Kind == "team" {
			scansettings.RefreshTeam(s.Unit, *s.Team)
		} else if err := s.Refresh(); err != nil {
			return nil, err
		}
		return []any{"success", nil, "Removed."}, s.Unit.Audit("ui.image_scan.ignore_removed", apiwrite.M("team_id", ignore.Raw("team_id"), "scope", s.Kind,
			"scope_uuid", s.UUID, "vulnerability_id", ignore.Get("vulnerability_id"), "package", ignore.Get("package")))
	})
}
