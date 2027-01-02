package security

import (
	"cmp"
	"slices"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/sqltext"
)

func environmentProjects(u *apiwrite.Unit, team int64) ([]inertia.Props, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT p.uuid,p.name,e.uuid,e.name FROM environments e
 JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1 ORDER BY e.id`, team)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	projects := []inertia.Props{}
	indices := map[string]int{}
	for rows.Next() {
		var project, name, uuid, env string
		if err := rows.Scan(&project, &name, &uuid, &env); err != nil {
			return nil, err
		}
		i, ok := indices[project]
		if !ok {
			i = len(projects)
			indices[project] = i
			projects = append(projects, inertia.P("uuid", project, "name", name, "environments", []inertia.Props{}))
		}
		envs := projects[i].Get("environments").([]inertia.Props)
		projects[i] = projects[i].With("environments", append(envs, inertia.P("uuid", uuid, "name", env)))
	}
	return projects, rows.Err()
}

// One resource can use the same token through several named links.
func resourcesWithAccess(u *apiwrite.Unit, team int64) (map[int64][]inertia.Props, error) {
	var queries []sqltext.SQL
	args := []any{team}
	for _, kind := range append([]string{"application", "service"}, apiwrite.Databases...) {
		model := apiwrite.ModelOf(kind)
		args = append(args, model.Class)
		queries = append(queries, `SELECT DISTINCT l.integration_token_id,r.id,r.environment_id,r.name
 FROM secret_manager_links l JOIN `+sqltext.Name(model.Table)+` r ON r.id=l.resourceable_id
 WHERE r.deleted_at IS NULL AND l.resourceable_type=`+sqltext.Param(len(args)))
	}
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT t.id,e.uuid,p.name,e.name,linked.name
 FROM (`+sqltext.Join(queries, " UNION ALL ")+`) linked
 JOIN integration_tokens t ON t.id=linked.integration_token_id
 JOIN environments e ON e.id=linked.environment_id JOIN projects p ON p.id=e.project_id
 WHERE t.team_id=$1 AND p.team_id=$1 AND (NOT t.restrict_to_environments OR EXISTS (
 SELECT 1 FROM environment_integration_token g WHERE g.integration_token_id=t.id AND g.environment_id=e.id))`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]inertia.Props{}
	for rows.Next() {
		var token int64
		var uuid, project, env, name string
		if err := rows.Scan(&token, &uuid, &project, &env, &name); err != nil {
			return nil, err
		}
		out[token] = append(out[token], inertia.P("environmentUuid", uuid, "label", project+" / "+env+" / "+name))
	}
	for _, list := range out {
		slices.SortStableFunc(list, func(a, b inertia.Props) int { return cmp.Compare(a.Get("label").(string), b.Get("label").(string)) })
	}
	return out, rows.Err()
}
