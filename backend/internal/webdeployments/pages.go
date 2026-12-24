package webdeployments

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webresource"
)

// Pages are the pages of the deployments of an application, by route name.
func Pages() map[string]webauth.Handler {
	return map[string]webauth.Handler{
		"project.application.deployment.index": page(index),
		"project.application.deployment.show":  page(show),
		"project.application.scheduled-tasks":  openTask("application"),
		"project.service.scheduled-tasks":      openTask("service"),
		"project.service.index":                inUnit(openPart),
		"project.service.index.advanced":       inUnit(openPart),
	}
}

// page opens the application of the route. A project outside the current team or a missing application goes to the
// dashboard.
func page(h func(p *webresource.Page) (*webauth.Response, error)) webauth.Handler {
	run := inUnit(func(c *webauth.Context, u *apiwrite.Unit) (*webauth.Response, error) {
		p, err := webresource.Open(c, u)
		if missing, ok := errors.AsType[*webauth.Abort](err); ok && missing.Status == http.StatusNotFound {
			if strings.Contains(missing.Message, `[App\Models\Environment]`) {
				return nil, &webauth.Abort{Status: http.StatusNotFound}
			}
			return c.Redirect(c.Path("dashboard")), nil
		}
		if err != nil {
			return nil, err
		}
		return h(p)
	})
	return func(c *webauth.Context) (*webauth.Response, error) { return unported(run(c)) }
}

func frame(p *webresource.Page, title string, more ...any) (inertia.Props, error) {
	return webresource.Frame(p, title, append([]any{"urls", inertia.P(
		"index", p.Link("deployment.index"),
		"history", p.Path("resource.deployments.history", "uuid", p.Record.UUID()),
		"deployment", p.Path("resource.deployments.state", "uuid", p.Record.UUID(), "deployment_uuid", "__deployment__"),
		"vulnerabilities", p.Link("vulnerabilities"),
	)}, more...)...)
}

func index(p *webresource.Page) (*webauth.Response, error) {
	pullRequest, valid := pullRequestOf(p.Query("pull_request_id"))
	if !valid {
		p.Flash("toast", map[string]any{"type": "error", "title": "Error", "description": "Invalid Pull Request ID in URL. Filter cleared."})
	}
	props, err := frame(p, "Deployments", "history", inertia.Lazy(func() (any, error) { return historyProps(p.Context, p.Unit, of(p), pullRequest, 10) }))
	if err != nil {
		return nil, err
	}
	return p.Render("Resource/Deployments", props)
}

// pullRequestOf reads a filter that must be a positive whole number for PHP, for example "7", " 7" or "7.0".
func pullRequestOf(text string) (id string, valid bool) {
	if text == "" {
		return "", true
	}
	number, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if !php.IsNumeric(text) || err != nil || number <= 0 || number != math.Trunc(number) || number >= math.MaxInt64 {
		return "", false
	}
	return strconv.FormatInt(int64(number), 10), true
}

func show(p *webresource.Page) (*webauth.Response, error) {
	app := of(p)
	deployment, err := webplace.First(p.Unit, deploymentKind, "id", "deployment_uuid=$1 AND application_id=$2", p.Params["deployment_uuid"], apiwrite.String(app.ID()))
	if err != nil {
		return nil, err
	}
	if deployment == nil {
		return p.Redirect(p.Link("deployment.index")), nil
	}
	props, err := frame(p, "Deployment",
		"history", inertia.Lazy(func() (any, error) { return historyProps(p.Context, p.Unit, app, "", 3) }),
		"deployment", inertia.Lazy(func() (any, error) { return state(p.Context, p.Unit, app, deployment) }))
	if err != nil {
		return nil, err
	}
	return p.Render("Resource/Deployment", props)
}

// openPart sends the old page of a stack part to the General section of the service, which opens the settings in a dialog.
func openPart(c *webauth.Context, u *apiwrite.Unit) (*webauth.Response, error) {
	p, err := webresource.Open(c, u)
	if err != nil {
		return nil, err
	}
	if err := p.Authorize("view"); err != nil {
		return nil, err
	}
	parameters := []string{"project_uuid", p.Params["project_uuid"], "environment_uuid", p.Params["environment_uuid"], "service_uuid", p.Params["service_uuid"]}
	target := c.Path("project.service.configuration", parameters...)
	if c.Query("ui") == "svelte" {
		target += "?ui=svelte"
	}
	return c.Redirect(target), nil
}
