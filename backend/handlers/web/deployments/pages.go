// Package deployments serves the deployment pages of an application, and the sections that build, deploy and scale a
// resource. It ports DeploymentController, StaticArchiveVersionController and their sections.
package deployments

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// ApplicationPage opens the application of the route. A project outside the current team or a missing application goes to the
// dashboard.
func ApplicationPage(h func(p *resources.Page) (*webauth.Response, error)) webauth.Handler {
	return resourcepage.InUnit(func(c *webauth.Context, u *apiwrite.Unit) (*webauth.Response, error) {
		p, err := resources.Open(c, u)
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

func frame(p *resources.Page, title string, more ...any) (inertia.Props, error) {
	return resources.Frame(p, title, append([]any{"urls", inertia.P(
		"index", p.Link("deployment.index"),
		"history", p.Path("resource.deployments.history", "uuid", p.Record.UUID()),
		"deployment", p.Path("resource.deployments.state", "uuid", p.Record.UUID(), "deployment_uuid", "__deployment__"),
		"vulnerabilities", p.Link("vulnerabilities"),
	)}, more...)...)
}

func Index(p *resources.Page) (*webauth.Response, error) {
	pullRequest, valid := pullRequestOf(p.Query("pull_request_id"))
	if !valid {
		webshell.FlashToast(p.Context, webshell.HtmlToast("error", "Invalid Pull Request ID in URL. Filter cleared."))
	}
	props, err := frame(p, "Deployments", "history", inertia.Lazy(func() (any, error) { return historyProps(p.Context, p.Unit, resourcepage.Of(p), pullRequest, 10) }))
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

func Show(p *resources.Page) (*webauth.Response, error) {
	app := resourcepage.Of(p)
	deployment, err := models.First[models.ApplicationDeploymentQueue](p.Unit.Ctx, "id", "deployment_uuid=$1 AND application_id=$2", p.Params["deployment_uuid"], apiwrite.String(app.ID()))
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
