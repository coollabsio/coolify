package sharedvariables

import (
	"net/http"

	"app/internal/apiwrite"
	"app/internal/canvasview"
	"app/internal/inertia"
	"app/internal/sharedvariables"
	"app/internal/webauth"
)

// canvasOwner is findVariableOwner() with the 404 of the canvas, which looks only for the environment.
func canvasOwner(c *webauth.Context) (*sharedvariables.Owner, error) {
	o, err := sharedvariables.FindOwner(c)
	if abort, ok := err.(*webauth.Abort); ok && abort.Status == http.StatusNotFound && c.Params["environment_uuid"] != "" {
		return nil, webauth.Missing("Environment")
	}
	if err == nil && !o.Reads() {
		return nil, webauth.Forbidden
	}
	return o, err
}

func Canvas(c *webauth.Context) (*webauth.Response, error) {
	o, err := canvasOwner(c)
	if err != nil {
		return nil, err
	}
	canvasview.Remember(c, o.Scope+"_variables")
	return renderCanvas(c, o, nil)
}

func renderCanvas(c *webauth.Context, o *sharedvariables.Owner, errors inertia.Props) (*webauth.Response, error) {
	endpoint := "/shared-variables/team/canvas"
	if o.Scope != "team" {
		endpoint = "/shared-variables/" + o.Scope + "/" + o.UUID + "/canvas"
	}
	props := inertia.P("title", apiwrite.Headline(o.Scope)+" Variables > Canvas | Coolify", "canvas", canvasview.Dataset(c, c.Team.ID, "mode", "variables", "endpoint", endpoint),
		"listUrl", c.RouteURL(o.Page(), o.Params()...), "canvasUrl", o.Canvas(c), "storeVariableUrl", canvasview.LinkIf(c, o.Updates(), "shared-variables."+o.Scope+".canvas", o.Params()...))
	breadcrumbs, err := o.Breadcrumbs(c)
	if err != nil {
		return nil, err
	}
	if breadcrumbs != nil {
		props = props.With("breadcrumbs", breadcrumbs)
	}
	return renderVariables(c, "Canvas/SharedVariables", canvasview.WithErrors(props, errors))
}

func StoreFromCanvas(c *webauth.Context) (*webauth.Response, error) {
	o, err := canvasOwner(c)
	if err != nil {
		return nil, err
	}
	in := variableInput(c.Form())
	in.Set("is_literal", false)
	page := func(errors inertia.Props) (*webauth.Response, error) { return renderCanvas(c, o, errors) }
	if errs := in.Validate(apiwrite.MessagesOf("environmentVariableKeyMessages()"), variableRules...); errs.Any() {
		return canvasview.Failed(c, webauth.Errors(errs), true, o.Canvas(c), page)
	}
	if err := c.Write(func(u *apiwrite.Unit) error { return createVariable(u, c, o, in) }); err != nil {
		return canvasview.Failed(c, err, false, o.Canvas(c), page)
	}
	return c.Redirect(o.Canvas(c)), nil
}
