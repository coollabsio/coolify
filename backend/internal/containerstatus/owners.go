package containerstatus

import (
	"context"

	"app/internal/apiwrite"
	"app/internal/sqltext"
)

// Owners finds the resource of a container on one server.
type Owners struct {
	db   *sqltext.DB
	list *serverResources
}

func LoadOwners(ctx context.Context, db *sqltext.DB, server int64) (*Owners, error) {
	list, err := load(ctx, db, server)
	return &Owners{db, list}, err
}

// Of reads the labels of a container. It is nil for a container of docker compose run, of a preview that is gone, and of
// a resource that is not on this server.
func (o *Owners) Of(ctx context.Context, containerLabels *apiwrite.Map) (*Resource, error) {
	l := labels{containerLabels}
	switch {
	case l.oneOff():
		return nil, nil
	case l.isOf("application"):
		app := l.application(o.list.applications)
		number := apiwrite.Int(l.Get("coolify.pullRequestId"))
		if app == nil || number == 0 {
			return app, nil
		}
		var exists bool
		err := o.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM application_previews WHERE application_id=$1 AND pull_request_id=$2 AND deleted_at IS NULL)", app.ID, number).Scan(&exists)
		if !exists {
			app = nil
		}
		return app, err
	case l.isOf("service"):
		_, part := l.part(o.list.services)
		return part, nil
	case l.isOf("database"):
		uuid := l.owner("database")
		return find(o.list.databases, func(r *Resource) bool { return uuid != "" && r.UUID == uuid }), nil
	}
	return nil, nil
}
