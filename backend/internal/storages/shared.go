package storages

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/databaseops"
	"app/models"
)

// IsShared is isSharedWithAnotherResource(): a volume of a SQLite database that an application mounts, or that volume in
// the application. resource owns the volume, and team is the team of its project.
func IsShared(u *apiwrite.Unit, resource *apiwrite.Record, volume *models.LocalPersistentVolume, team int64) (bool, error) {
	if volume.StandaloneSqliteID != nil {
		return true, nil
	}
	if resource.Model.Type != "standalone_sqlite" {
		return false, nil
	}
	connected, err := models.Exists[models.LocalPersistentVolume](u.Ctx, "standalone_sqlite_id=$1 AND name=$2", resource.ID(), volume.Name)
	if err != nil || connected {
		return connected, err
	}
	server, err := databaseops.ServerID(u, resource)
	if err != nil {
		return false, err
	}
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT coalesce(a.docker_compose_raw, '') FROM applications a JOIN environments e ON e.id=a.environment_id
 JOIN projects p ON p.id=e.project_id AND p.team_id=$1 WHERE a.build_pack='dockercompose' AND a.deleted_at IS NULL
 AND (a.destination_type='App\Models\StandaloneDocker' AND a.destination_id IN (SELECT id FROM standalone_dockers WHERE server_id=$2)
 OR a.destination_type='App\Models\SwarmDocker' AND a.destination_id IN (SELECT id FROM swarm_dockers WHERE server_id=$2))`, team, server)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return false, err
		}
		if slices.Contains(compose.ExternalVolumeNames(raw), volume.Name) {
			return true, nil
		}
	}
	return false, rows.Err()
}
