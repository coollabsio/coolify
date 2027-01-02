package apiwrite

import (
	"database/sql"
	"errors"

	"app/internal/sqltext"
)

// OnServer is the SQL condition for a resource whose destination is on the server $1, which can be deleted.
const OnServer = `(destination_type='App\Models\StandaloneDocker' AND destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$1)
 OR destination_type='App\Models\SwarmDocker' AND destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$1))`

// DestinationJoins adds the destination of the resource r in SQL: d is its standalone network and w its Swarm network. Their
// server can be deleted.
const DestinationJoins = ` LEFT JOIN standalone_dockers d ON d.id=r.destination_id AND r.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=r.destination_id AND r.destination_type='App\Models\SwarmDocker'`

// Destination is the model of a destination_type: a Swarm network, or else a standalone one.
func Destination(class string) *Model {
	if swarm := ModelOf("swarm_docker"); class == swarm.Class {
		return swarm
	}
	return ModelOf("standalone_docker")
}

// DestinationServer is $resource->destination->server_id. The server can be deleted. A missing destination gives sql.ErrNoRows.
func (u *Unit) DestinationServer(class string, id any) (server int64, err error) {
	err = u.Tx.QueryRowContext(u.Ctx, "SELECT server_id FROM "+sqltext.Name(Destination(class).Table)+" WHERE id=$1", id).Scan(&server)
	return server, err
}

// LiveDestinationServer is $resource->destination?->server?->id. It is nil when the destination is gone or the server is deleted.
func (u *Unit) LiveDestinationServer(class string, id any) (*int64, error) {
	var server int64
	err := u.Tx.QueryRowContext(u.Ctx, "SELECT s.id FROM "+sqltext.Name(Destination(class).Table)+" d JOIN servers s ON s.id=d.server_id AND s.deleted_at IS NULL WHERE d.id=$1", id).Scan(&server)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &server, nil
}
