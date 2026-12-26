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
	table := map[string]string{`App\Models\StandaloneDocker`: "standalone_dockers", `App\Models\SwarmDocker`: "swarm_dockers"}[p.Record.Text("destination_type")]
	if table == "" {
		return nil, nil
	}
	var ids []int64
	rows, err := p.Unit.Tx.QueryContext(p.Unit.Ctx, "SELECT s.id FROM "+table+" d JOIN servers s ON s.id=d.server_id AND s.deleted_at IS NULL WHERE d.id=$1", p.Record.Raw("destination_id"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return nil, err
	}
	return &ids[0], nil
}

// UsesTeamCredentials is the policy and the gate useTeamCredentials: write access on the whole team of the resource.
func UsesTeamCredentials(p *resources.Page) bool { return p.Access.Allows("write", "", "", "") }
