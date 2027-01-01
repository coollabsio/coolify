package nodes

import (
	"errors"

	"app/internal/inertia"
	"app/internal/nodeadmin"
	"app/internal/nodesetup"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

// renderPage renders a Node page with its title, layout and props.
func renderPage(c *webauth.Context, node *models.Node, component, title string, props inertia.Props) (*webauth.Response, error) {
	layout, err := layoutProps(c, node)
	if err != nil {
		return nil, err
	}
	all := inertia.P("title", title)
	all = append(all, layout...)
	all = append(all, props...)
	return c.Render(component, all)
}

func defaultTitle(node *models.Node) string {
	return phpvalue.Shorten(node.Name, 24) + " | Server | Coolify"
}

// pageNode loads the Node of a page visit in the session team.
func pageNode(c *webauth.Context) (*models.Node, error) {
	return find(c, c.Params["node_uuid"], true)
}

// actionNode loads the Node of an action or poll in all teams of the user.
func actionNode(c *webauth.Context) (*models.Node, error) {
	return find(c, c.Params["node_uuid"], false)
}

func requireAdmin(c *webauth.Context, node *models.Node) error {
	if !admin(c, node.TeamID) {
		return webauth.Forbidden
	}
	return nil
}

// nodeActionError shows the errors that the user can act on. Any other error gives a 500 and goes to the log.
func nodeActionError(c *webauth.Context, err error) (*webauth.Response, error) {
	var refusal *workload.Refusal
	var invalid *workload.Invalid
	if errors.As(err, &refusal) {
		return actionAnswer(c, false, errorToast(refusal.Message))
	}
	if errors.As(err, &invalid) {
		return actionAnswer(c, false, errorToast(invalid.Errors.First()))
	}
	if refused, ok := errors.AsType[nodeadmin.Refusal](err); ok {
		return actionAnswer(c, false, errorToast(string(refused)))
	}
	if problem, ok := errors.AsType[*nodesetup.Problem](err); ok {
		return actionAnswer(c, false, errorToast(problem.Message))
	}
	return actionError(c, err)
}

func strLimit(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "..."
}
