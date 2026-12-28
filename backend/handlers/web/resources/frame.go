package resources

import (
	"app/internal/inertia"
	"app/internal/phpvalue"
)

// Frame are the props that a page outside the sections needs to show the frame of the resource. more follows them.
func Frame(p *Page, title string, more ...any) (inertia.Props, error) {
	resource, err := p.resourceProp()
	if err != nil {
		return nil, err
	}
	route := p.Route.Name
	return append(inertia.P(
		"title", phpvalue.Shorten(p.Record.Text("name"), 10)+" > "+title+" | Coolify",
		"resource", resource,
		"layout", inertia.Lazy(func() (any, error) { return Layout(p, route) }),
		"navContext", NavContext(p),
		"breadcrumbs", inertia.Lazy(func() (any, error) { return Breadcrumbs(p) }),
	), inertia.P(more...)...), nil
}
