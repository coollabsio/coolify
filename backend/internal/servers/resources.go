package servers

import (
	"slices"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/scopes"
	"app/internal/sqltext"
)

// Resource is an application, database or service with a destination on a server.
type Resource struct {
	Kind string
	ID   int64
	// Additional is an application whose main destination is on another server.
	Additional bool
}

// Resources is $server->definedResources() without the instance database. The
// services come from server_id, as in PHP. With an actor, only the resources in
// its access grants count: PHP hides the others with a global scope.
func Resources(u *apiwrite.Unit, server int64, actor *access.Principal) ([]Resource, error) {
	parts := []sqltext.SQL{}
	add := func(position int, kind string, condition, additional sqltext.SQL) {
		parts = append(parts, `SELECT `+sqltext.Int(position)+` AS position,`+sqltext.Quote(kind)+` AS kind,r.id AS id,`+additional+` AS additional,p.uuid,e.uuid,r.uuid FROM `+sqltext.Ident(apiwrite.ModelOf(kind).Table)+` r
 LEFT JOIN environments e ON e.id=r.environment_id LEFT JOIN projects p ON p.id=e.project_id WHERE r.deleted_at IS NULL AND `+condition)
	}
	add(0, "application", apiwrite.OnServer, "false")
	add(1, "application", "r.id IN (SELECT application_id FROM additional_destinations WHERE server_id=$1)", "true")
	for i, kind := range apiwrite.Databases {
		add(2+i, kind, apiwrite.OnServer+map[bool]sqltext.SQL{true: " AND r.id<>0"}[kind == "standalone_postgresql"], "false")
	}
	add(99, "service", "r.server_id=$1", "false")
	rows, err := u.Tx.QueryContext(u.Ctx, sqltext.Join(parts, " UNION ALL ")+" ORDER BY position,id", server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Resource{}
	for rows.Next() {
		var r Resource
		var position int
		var project, environment *string
		var uuid string
		if err := rows.Scan(&position, &r.Kind, &r.ID, &r.Additional, &project, &environment, &uuid); err != nil {
			return nil, err
		}
		if actor == nil || len(actor.Layers) == 0 || project != nil && inGrants(actor, *project, *environment, uuid) {
			list = append(list, r)
		}
	}
	return list, rows.Err()
}

func inGrants(actor *access.Principal, project, environment, uuid string) bool {
	return !slices.ContainsFunc(actor.Layers, func(layer []scopes.Location) bool {
		return !slices.ContainsFunc(layer, func(grant scopes.Location) bool {
			return grant.Project == project && (grant.Environment == "" || grant.Environment == environment) && (grant.Resource == "" || grant.Resource == uuid)
		})
	})
}

// IsEmpty is $server->isEmpty().
func IsEmpty(u *apiwrite.Unit, server int64, actor *access.Principal) (bool, error) {
	list, err := Resources(u, server, actor)
	return len(list) == 0, err
}

// UpdateSettingsQuietly is $server->settings()->update([...]): one query without casts and model events.
func UpdateSettingsQuietly(u *apiwrite.Unit, server int64, changes *apiwrite.Map) error {
	sets, args := []sqltext.SQL{"updated_at=$2"}, []any{server, u.Now().Format("2006-01-02 15:04:05")}
	for _, field := range changes.Keys() {
		value := changes.Get(field)
		if number, ok := value.(float64); ok {
			value = apiwrite.String(number) // PostgreSQL gets the text of 5.0, "5".
		}
		args = append(args, value)
		sets = append(sets, sqltext.Ident(field)+"="+sqltext.Param(len(args)))
	}
	_, err := u.Tx.ExecContext(u.Ctx, "UPDATE server_settings SET "+sqltext.Join(sets, ",")+" WHERE server_id=$1", args...)
	return err
}
