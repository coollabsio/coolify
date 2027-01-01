// Package security serves the Keys & Tokens pages: private keys, API tokens, cloud tokens, integration tokens and
// cloud-init scripts of a team.
package security

import (
	"errors"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/dns"
	"app/internal/inertia"
	"app/internal/outbound"
	"app/internal/phptime"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webform"
	"app/internal/webshell"
	"app/models"
)

// layout is SecurityLayout::props().
func layout(c *webauth.Context) (inertia.Props, error) {
	links := []webform.Link{{Label: "Private Keys", Route: "security.private-key.index"}, {Label: "API Tokens", Route: "security.api-tokens"}}
	if c.Team.Admin() {
		links = append(links, webform.Link{Label: "Cloud Tokens", Route: "security.cloud-tokens"}, webform.Link{Label: "Integration Tokens", Route: "security.integration-tokens"},
			webform.Link{Label: "Cloud-Init Scripts", Route: "security.cloud-init-scripts"})
		nodes, err := clusternode.Enabled(c)
		if err != nil {
			return nil, err
		}
		if nodes {
			links = slices.Insert(links, len(links)-1, webform.Link{Label: "Registry Credentials", Route: "security.registry-credentials"})
		}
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
		props = props.With("errors", webaction.FirstMessages(errs))
	}
	return c.Render(component, props)
}

const otherTeam = webauth.Refusal("You switched to another team after this page was opened. Nothing was created. Reload the page and try again.")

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
	if text, ok := webform.CommandErrorText(err); ok {
		return text, true
	}
	switch {
	case errors.As(err, &invalid) && len(invalid.Errors) > 0:
		return invalid.Summary(), true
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
	webshell.FlashToast(c, webshell.Toast("error", text))
	return nil
}

// find loads a model of the session team. Only an admin of the team can open it.
func find[T models.Owned](c *webauth.Context, u *apiwrite.Unit, uuid, denied string) (*T, error) {
	m, err := models.LoadOwned[T](u.Ctx, c.Team.ID, "uuid=$2", uuid)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, webauth.NotFound
	}
	if !c.Team.Admin() {
		return nil, &webauth.Abort{Status: 403, Message: denied}
	}
	return m, nil
}

// ago is $time?->diffForHumans() ?? $never.
func ago(c *webauth.Context, at *time.Time, never any) any {
	if at == nil {
		return never
	}
	return phptime.Ago(*at, c.App.Now())
}

func format(at *time.Time, layout string) any {
	if at == nil {
		return nil
	}
	return at.UTC().Format(layout)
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
