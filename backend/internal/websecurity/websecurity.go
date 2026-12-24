// Package websecurity serves the Keys & Tokens pages: private keys, API tokens, cloud tokens, integration tokens and
// cloud-init scripts of a team.
package websecurity

import (
	"errors"
	"fmt"
	"time"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/inertia"
	"app/internal/outbound"
	"app/internal/phptime"
	"app/internal/webauth"
	"app/internal/webform"
)

type handler = webauth.Handler

// Register adds the routes to the app.
func Register(app *webauth.App) {
	for name, handle := range map[string]handler{
		"security.cloud-init-scripts": showScripts, "security.cloud-init-scripts.show": showScript, "security.cloud-init-scripts.store": storeScript,
		"security.cloud-init-scripts.update": updateScript, "security.cloud-init-scripts.destroy": destroyScript,
		"security.cloud-tokens": showCloudTokens, "security.cloud-tokens.show": showCloudToken, "security.cloud-tokens.store": storeCloudToken,
		"security.cloud-tokens.update": updateCloudToken, "security.cloud-tokens.validate": checkCloudToken, "security.cloud-tokens.destroy": destroyCloudToken,
		"security.integration-tokens": showIntegrations, "security.integration-tokens.store": storeIntegration, "security.integration-tokens.update": updateIntegration,
		"security.integration-tokens.zones": refreshZones, "security.integration-tokens.destroy": destroyIntegration,
		"security.api-tokens": showAPITokens, "security.api-tokens.store": storeAPIToken, "security.api-tokens.update": updateAPIToken,
		"security.api-tokens.pause": pauseAPIToken, "security.api-tokens.roll": rollAPIToken, "security.api-tokens.revoke": revokeAPIToken,
		"security.api-tokens.publishers.store": storePublisher, "security.api-tokens.publishers.destroy": destroyPublisher,
		"security.private-key.index": showKeys, "security.private-key.store": storeKey, "security.private-key.generate": generateKey,
		"security.private-key.cleanup": cleanupKeys, "security.private-key.inspect": inspectKey, "security.private-key.editor": editKey,
		"security.private-key.update": updateKey, "security.private-key.destroy": destroyKey, "security.private-key.reveal": revealKey,
		"security.private-key.rotate": rotateKey,
		"security.private-key.show": func(c *webauth.Context) (*webauth.Response, error) {
			return c.Redirect(c.RouteURL("security.private-key.index")), nil
		},
	} {
		app.Handle(name, handle)
	}
}

// layout is SecurityLayout::props().
func layout(c *webauth.Context) (inertia.Props, error) {
	links := []webform.Link{{Label: "Private Keys", Route: "security.private-key.index"}, {Label: "API Tokens", Route: "security.api-tokens"}}
	if c.Team.Admin() {
		links = append(links, webform.Link{Label: "Cloud Tokens", Route: "security.cloud-tokens"}, webform.Link{Label: "Integration Tokens", Route: "security.integration-tokens"},
			webform.Link{Label: "Cloud-Init Scripts", Route: "security.cloud-init-scripts"})
	}
	items, err := webform.SearchItems(c, "Keys & Tokens", links)
	return inertia.P("searchItems", items), err
}

// render shows a page. errs are the field errors of the form that was sent.
func render(c *webauth.Context, component, title string, props inertia.Props, errs *apiwrite.Errors) (*webauth.Response, error) {
	layout, err := layout(c)
	if err != nil {
		return nil, err
	}
	props = append(inertia.P("title", title+" | Coolify", "securityLayout", layout), props...)
	if errs != nil && errs.Any() {
		props = props.With("errors", webform.Errors(errs))
	}
	return c.Render(component, props)
}

const otherTeam = webform.Refusal("You switched to another team after this page was opened. Nothing was created. Reload the page and try again.")

// sameTeam refuses a form that the page of another team sent.
func sameTeam(c *webauth.Context) error {
	if apiwrite.Int(c.Form().Get("teamId")) != c.Team.ID {
		return otherTeam
	}
	return nil
}

// createProps is the form for a new record, or nil for a user who cannot create one.
func createProps(c *webauth.Context, route string) any {
	if !c.Team.Admin() {
		return nil
	}
	return inertia.P("teamId", c.Team.ID, "url", c.Path(route))
}

// message is errorMessage(): the text of an exception that the page shows. Any other error is a defect.
func message(err error) (string, bool) {
	var (
		invalid    *webauth.Invalid
		abort      *webauth.Abort
		refused    *dns.Error
		connection *outbound.ConnectionError
	)
	if text, ok := webform.Message(err); ok {
		return text, true
	}
	switch {
	case errors.As(err, &invalid) && len(invalid.Errors) > 0:
		text := invalid.Errors[0].Message
		switch more := len(invalid.Errors) - 1; {
		case more == 1:
			text += " (and 1 more error)"
		case more > 1:
			text += fmt.Sprintf(" (and %d more errors)", more)
		}
		return text, true
	case errors.As(err, &abort) && abort.Status != 404:
		return abort.Message, true
	case errors.As(err, &refused):
		return refused.Message, true
	case errors.As(err, &connection):
		return connection.Message, true
	}
	return "", false
}

// flashError shows the text of an exception as a toast.
func flashError(c *webauth.Context, err error) error {
	text, ok := message(err)
	if !ok {
		return err
	}
	webform.Toast(c, "error", text)
	return nil
}

// find loads a record of the session team. Only an admin of the team can open it.
func find(c *webauth.Context, u *apiwrite.Unit, kind, uuid, denied string) (*apiwrite.Record, error) {
	rec, err := u.Load(kind, "team_id=$1 AND uuid=$2", c.Team.ID, uuid)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, webauth.NotFound
	}
	if !c.Team.Admin() {
		if denied == "" {
			return nil, webauth.Forbidden
		}
		return nil, &webauth.Abort{Status: 403, Message: denied}
	}
	return rec, nil
}

func at(rec *apiwrite.Record, column string) (time.Time, bool) {
	return phptime.Parse(rec.Text(column))
}

// ago is $record->column?->diffForHumans() ?? $never.
func ago(c *webauth.Context, rec *apiwrite.Record, column string, never any) any {
	t, ok := at(rec, column)
	if rec.Raw(column) == nil || !ok {
		return never
	}
	return phptime.Ago(t, c.App.Now())
}

func format(rec *apiwrite.Record, column, layout string) any {
	t, ok := at(rec, column)
	if rec.Raw(column) == nil || !ok {
		return nil
	}
	return t.Format(layout)
}

// object is (object) $array.
func object(value any) inertia.Props {
	out := inertia.Props{}
	if m, ok := value.(*apiwrite.Map); ok {
		for _, key := range m.Keys() {
			out = append(out, inertia.Prop{Name: key, Value: m.Get(key)})
		}
	}
	return out
}

func fromList(c *webauth.Context) bool { return c.Form().Get("from") == "list" }

func plural(count int, noun string) string {
	if count == 1 {
		return noun
	}
	return noun + "s"
}

func text(value any) string { s, _ := value.(string); return s }
