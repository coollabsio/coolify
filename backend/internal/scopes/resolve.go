// Package scopes resolves grant ancestry in the team of the API token.
package scopes

import (
	"context"
	"database/sql"
)

type Location struct {
	Project     string
	Environment string
	Resource    string
}

// Resolve mirrors AccessResolver::locateScope. A server grant requires
// team-wide privileges and does not by itself grant project access.
func Resolve(ctx context.Context, db *sql.DB, teamID int64, kind, uuid string) (Location, error) {
	var loc Location
	var err error
	switch kind {
	case "team", "server":
		return loc, nil
	case "project":
		err = db.QueryRowContext(ctx, "SELECT uuid FROM projects WHERE team_id = $1 AND uuid = $2", teamID, uuid).Scan(&loc.Project)
	case "environment":
		err = db.QueryRowContext(ctx, `SELECT p.uuid, e.uuid FROM environments e
            JOIN projects p ON p.id = e.project_id WHERE p.team_id = $1 AND e.uuid = $2`, teamID, uuid).Scan(&loc.Project, &loc.Environment)
	case "resource":
		err = db.QueryRowContext(ctx, resourceLocation, teamID, uuid).Scan(&loc.Project, &loc.Environment, &loc.Resource)
	default:
		return loc, sql.ErrNoRows
	}
	return loc, err
}

// Keep the resource types aligned with AccessResolver::RESOURCE_MODELS.
// A soft-deleted resource must no longer make its parent visible.
const resourceLocation = `
SELECT p.uuid, e.uuid, r.uuid
FROM (
    SELECT environment_id, uuid FROM applications WHERE deleted_at IS NULL
    UNION ALL SELECT environment_id, uuid FROM services WHERE deleted_at IS NULL
    UNION ALL SELECT environment_id, uuid FROM standalone_postgresqls WHERE deleted_at IS NULL
    UNION ALL SELECT environment_id, uuid FROM standalone_mysqls WHERE deleted_at IS NULL
    UNION ALL SELECT environment_id, uuid FROM standalone_mariadbs WHERE deleted_at IS NULL
    UNION ALL SELECT environment_id, uuid FROM standalone_mongodbs WHERE deleted_at IS NULL
    UNION ALL SELECT environment_id, uuid FROM standalone_redis WHERE deleted_at IS NULL
    UNION ALL SELECT environment_id, uuid FROM standalone_keydbs WHERE deleted_at IS NULL
    UNION ALL SELECT environment_id, uuid FROM standalone_dragonflies WHERE deleted_at IS NULL
    UNION ALL SELECT environment_id, uuid FROM standalone_clickhouses WHERE deleted_at IS NULL
    UNION ALL SELECT environment_id, uuid FROM standalone_influxdbs WHERE deleted_at IS NULL
    UNION ALL SELECT environment_id, uuid FROM standalone_sqlites WHERE deleted_at IS NULL
    UNION ALL SELECT environment_id, uuid FROM node_workloads WHERE preview_of_id IS NULL AND node_stack_id IS NULL
    UNION ALL SELECT environment_id, uuid FROM node_stacks
) r
JOIN environments e ON e.id = r.environment_id
JOIN projects p ON p.id = e.project_id
WHERE p.team_id = $1 AND r.uuid = $2`
