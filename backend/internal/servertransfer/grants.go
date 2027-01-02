package servertransfer

// Keep the restriction even if the last granted environment was deleted.
func (e *exporter) environmentAccess(token int64) (bool, []string) {
	var restricted bool
	check1(e.Tx.QueryRowContext(e.Ctx, "SELECT restrict_to_environments FROM integration_tokens WHERE id=$1 AND team_id=$2", token, e.team).Scan(&restricted))
	rows := must(e.Tx.QueryContext(e.Ctx, `SELECT e.uuid FROM environments e
 JOIN projects p ON p.id=e.project_id
 JOIN environment_integration_token g ON g.environment_id=e.id
 WHERE g.integration_token_id=$1 AND p.team_id=$2 ORDER BY e.id`, token, e.team))
	defer rows.Close()
	uuids := []string{}
	for rows.Next() {
		var uuid string
		check1(rows.Scan(&uuid))
		uuids = append(uuids, uuid)
	}
	check1(rows.Err())
	return restricted, uuids
}

type tokenGrant struct {
	token   int64
	created bool
}

// Restore only mapped environments. Do not undo a revocation on the destination.
func (i *importer) restoreGrants(uuid string, environment int64) {
	for _, grant := range i.grants[uuid] {
		if !grant.created && i.existingEnvironments[environment] {
			continue
		}
		must(i.Tx.ExecContext(i.Ctx, `INSERT INTO environment_integration_token (integration_token_id,environment_id)
 SELECT t.id,e.id FROM integration_tokens t JOIN projects p ON p.team_id=t.team_id
 JOIN environments e ON e.project_id=p.id
 WHERE t.id=$1 AND e.id=$2 AND t.team_id=$3 AND t.restrict_to_environments
 ON CONFLICT DO NOTHING`, grant.token, environment, i.Team))
	}
}
