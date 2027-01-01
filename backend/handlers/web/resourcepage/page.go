// Package resourcepage has what the pages below an application, a service or a database share: the resource of a request, the
// answers with toasts, the domains, the parts of a service, and its server.
package resourcepage

import (
	"errors"

	"app/handlers/web/resources"
	"app/internal/inertia"
	"app/internal/remote"
)

// ServerOfPage loads the server for commands, or nil when it is gone.
func ServerOfPage(p *resources.Page) (*remote.Server, error) {
	host, err := p.Host()
	if err != nil || host == nil {
		return nil, err
	}
	server, err := remote.LoadServer(p, p.App.DB, host.ID)
	if errors.Is(err, remote.ErrServerNotFound) {
		return nil, nil
	}
	return server, err
}

// Links are the paths of actions of a resource, for the prop "urls".
func Links(p *resources.Page, prefix string, names map[string]string, order ...string) inertia.Props {
	var props inertia.Props
	for _, name := range order {
		route := name
		if names[name] != "" {
			route = names[name]
		}
		props = append(props, inertia.Prop{Name: name, Value: p.Link(prefix + route)})
	}
	return props
}

// DestinationServer is $resource->destination->server.
func DestinationServer(p *resources.Page) (*int64, error) {
	return p.Unit.LiveDestinationServer(p.Record.Text("destination_type"), p.Record.Raw("destination_id"))
}

// UsesTeamCredentials is the policy and the gate useTeamCredentials: write access on the whole team of the resource.
func UsesTeamCredentials(p *resources.Page) bool { return p.Access.Allows("write", "", "", "") }
