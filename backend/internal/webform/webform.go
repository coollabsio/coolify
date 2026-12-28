// Package webform has what the settings, notification, security and storage pages share.
package webform

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/remote"
	"app/internal/webauth"
	"app/models"
)

// Link is an entry of a settings menu.
type Link struct{ Label, Route string }

// SearchItems is settingsSearchItems() for one group of pages. params are the names and values of the route parameters.
func SearchItems(c *webauth.Context, group string, links []Link, params ...string) ([]inertia.Props, error) {
	navigate, err := models.Value[models.InstanceSettings, bool](c, "is_wire_navigate_enabled", "id=0")
	if err != nil {
		return nil, err
	}
	items := []inertia.Props{}
	for _, link := range links {
		items = append(items, inertia.P("label", link.Label, "breadcrumb", group, "search_text", link.Label+" "+group, "href", c.RouteURL(link.Route, params...), "navigate", navigate))
	}
	return items, nil
}

// Refused is the refusal of a form with errors, or nil. errs can be nil.
func Refused(errs *apiwrite.Errors) error {
	if errs != nil && errs.Any() {
		return webauth.Refusal(errs.Summary())
	}
	return nil
}

// CommandErrorText is $e->getMessage() for a refusal and for a failed remote command. Any other error is a defect: return it, so
// that the page answers with a 500 and the log has the reason.
func CommandErrorText(err error) (string, bool) {
	var (
		text    webauth.Refusal
		command *remote.Error
	)
	switch {
	case errors.As(err, &text):
		return string(text), true
	case errors.As(err, &command):
		return command.Message, true
	}
	return "", false
}
