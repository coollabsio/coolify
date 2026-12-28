package migrations

import (
	"context"
	"strconv"

	"go.laravel.com/db"
)

func addUniqueTeamKeyIndexToSharedEnvironmentVariablesTable(ctx context.Context) error {
	if err := exec(ctx, `LOCK TABLE shared_environment_variables IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return err
	}
	if err := renameDuplicateTeamKeys(newRun(ctx)); err != nil {
		return err
	}
	return exec(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS shared_environment_variables_team_key_unique ON shared_environment_variables (team_id, key) WHERE type = 'team'`)
}

func renameDuplicateTeamKeys(r *run) error {
	list, err := r.rows(`SELECT id, team_id, key FROM (
			SELECT *, row_number() OVER (PARTITION BY team_id, key ORDER BY updated_at IS NULL, updated_at DESC, id DESC) AS position
			FROM shared_environment_variables WHERE type = 'team'
		) AS copies WHERE position > 1 ORDER BY team_id, key, position`)
	if err != nil {
		return err
	}
	for _, item := range list {
		for try := 1; ; try++ {
			suffix := "_DUPLICATE_" + item.text("id")
			if try > 1 {
				suffix += "_" + strconv.Itoa(try)
			}
			key := []rune(item.text("key"))
			free := string(key[:min(len(key), 255-len(suffix))]) + suffix
			var taken bool
			err := db.From(r.ctx).QueryRowContext(r.ctx, "SELECT EXISTS (SELECT 1 FROM shared_environment_variables WHERE type = 'team' AND team_id::text = $1 AND key = $2)", item.text("team_id"), free).Scan(&taken)
			if err != nil {
				return err
			}
			if !taken {
				if err := r.save("shared_environment_variables", item.text("id"), changes{"key": free}); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}
