package deployments

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"app/handlers/web/services"
	"app/handlers/web/support"
	"app/handlers/web/tasks"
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
		"project.application.deployment.index": ApplicationPage(Index),
		"project.application.deployment.show":  ApplicationPage(Show),
		"project.application.scheduled-tasks":  tasks.Open("application"),
		"project.service.scheduled-tasks":      tasks.Open("service"),
		"project.service.index":                support.InUnit(services.OpenPart),
		"project.service.index.advanced":       support.InUnit(services.OpenPart),
	}
}

// ApplicationPage opens the application of the route. A project outside the current team or a missing application goes to the
// dashboard.
func ApplicationPage(h func(p *webresource.Page) (*webauth.Response, error)) webauth.Handler {
	return support.InUnit(func(c *webauth.Context, u *apiwrite.Unit) (*webauth.Response, error) {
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
}

func frame(p *webresource.Page, title string, more ...any) (inertia.Props, error) {
	return webresource.Frame(p, title, append([]any{"urls", inertia.P(
		"index", p.Link("deployment.index"),
		"history", p.Path("resource.deployments.history", "uuid", p.Record.UUID()),
		"deployment", p.Path("resource.deployments.state", "uuid", p.Record.UUID(), "deployment_uuid", "__deployment__"),
		"vulnerabilities", p.Link("vulnerabilities"),
	)}, more...)...)
}

func Index(p *webresource.Page) (*webauth.Response, error) {
	pullRequest, valid := pullRequestOf(p.Query("pull_request_id"))
	if !valid {
		p.Flash("toast", map[string]any{"type": "error", "title": "Error", "description": "Invalid Pull Request ID in URL. Filter cleared."})
	}
	props, err := frame(p, "Deployments", "history", inertia.Lazy(func() (any, error) { return historyProps(p.Context, p.Unit, support.Of(p), pullRequest, 10) }))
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

func Show(p *webresource.Page) (*webauth.Response, error) {
	app := support.Of(p)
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
