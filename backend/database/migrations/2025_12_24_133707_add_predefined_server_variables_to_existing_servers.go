package migrations

import "context"

func addPredefinedServerVariablesToExistingServers(ctx context.Context) error {
	return addServerVariables(newRun(ctx))
}

func addServerVariables(r *run) error {
	return r.each("servers", "uuid name team_id", "deleted_at IS NULL AND team_id IN (SELECT id FROM teams)", func(list []row) error {
		for _, server := range list {
			for _, variable := range [][2]string{{"COOLIFY_SERVER_UUID", server.text("uuid")}, {"COOLIFY_SERVER_NAME", server.text("name")}} {
				err := r.exec(`INSERT INTO shared_environment_variables (key, value, type, server_id, team_id, is_literal, created_at, updated_at)
					SELECT $1::text, $2, 'server', $3::bigint, $4::bigint, true, `+timeSQL+`, `+timeSQL+`
					WHERE NOT EXISTS (SELECT 1 FROM shared_environment_variables WHERE type = 'server' AND server_id = $3::bigint AND key = $1::text)`,
					variable[0], r.encrypt(variable[1]), server.text("id"), server.text("team_id"))
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
}
