package apiview

import "app/internal/remote"

// Match both destination type and ID. IDs overlap between Docker and Swarm.
// A stale or inconsistent pivot must never join a destination on another team.
const applicationDestinationSQL = `
WITH targets AS (
 SELECT id,uuid,name,network,server_id,created_at,updated_at,'App\Models\StandaloneDocker' AS kind FROM standalone_dockers
 UNION ALL
 SELECT id,uuid,name,network,server_id,created_at,updated_at,'App\Models\SwarmDocker' FROM swarm_dockers
), locations AS (
 SELECT id AS application,destination_id,destination_type,NULL::bigint AS extra_server,NULL::text AS status,0 AS pos FROM applications WHERE id=ANY($1)
 UNION ALL
 SELECT application_id,standalone_docker_id,'App\Models\StandaloneDocker',server_id,status,id FROM additional_destinations WHERE application_id=ANY($1)
)
SELECT x.application,row_to_json(d),s.uuid,s.id,d.id,x.status
FROM locations x JOIN targets d ON d.kind=x.destination_type AND x.destination_id=d.id
JOIN servers s ON s.id=d.server_id AND s.team_id=$2 AND s.deleted_at IS NULL
WHERE x.extra_server IS NULL OR x.extra_server=s.id
ORDER BY x.application,x.pos`

type applicationDestination struct {
	data         map[string]any
	uuid         string
	serverID, id int64
	status       *string
}

// serverFunctional is isFunctional() for a server of NestedServer.
func serverFunctional(server map[string]any) bool {
	settings, _ := server["settings"].(map[string]any)
	ip, _ := server["ip"].(string)
	return settings["is_reachable"] == true && settings["is_usable"] == true && settings["force_disabled"] == false && !(&remote.Server{IP: ip}).HasPlaceholderIP()
}
