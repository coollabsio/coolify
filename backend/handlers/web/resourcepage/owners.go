package resourcepage

import (
	"database/sql"
	"errors"
	"slices"

	"app/internal/apiwrite"
	"app/internal/sqltext"
)

// tableOf is the table of an application, service or standalone database, or "".
func tableOf(class string) sqltext.SQL {
	for _, kind := range slices.Concat([]string{"application", "service"}, apiwrite.Databases) {
		if model := apiwrite.ModelOf(kind); model.Class == class {
			return sqltext.Name(model.Table)
		}
	}
	return ""
}

// TeamOf is $resource->team()->id. It is false for a resource outside an environment.
func TeamOf(u *apiwrite.Unit, class string, id int64) (team int64, found bool, err error) {
	if class == `App\Models\StandalonePostgresql` && id == 0 {
		return 0, true, nil
	}
	table := tableOf(class)
	if table == "" {
		return 0, false, errors.New("no resource " + class)
	}
	err = u.Tx.QueryRowContext(u.Ctx, "SELECT p.team_id FROM "+table+" r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id WHERE r.id=$1 AND r.deleted_at IS NULL", id).Scan(&team)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return team, err == nil, err
}

// ServerOf is the server of an application, service or standalone database, or 0.
func ServerOf(u *apiwrite.Unit, class string, id int64) (server int64, err error) {
	column := sqltext.SQL("d.server_id")
	if class == `App\Models\Service` {
		column = "coalesce(d.server_id,r.server_id)"
	}
	err = u.Tx.QueryRowContext(u.Ctx, "SELECT coalesce((SELECT s.id FROM "+tableOf(class)+` r LEFT JOIN (SELECT 'App\Models\StandaloneDocker' kind,id,server_id FROM standalone_dockers
 UNION ALL SELECT 'App\Models\SwarmDocker',id,server_id FROM swarm_dockers) d ON d.kind=r.destination_type AND d.id=r.destination_id JOIN servers s ON s.id=`+column+` AND s.deleted_at IS NULL WHERE r.id=$1),-1)`, id).Scan(&server)
	return server, err
}
