package cloneresource

import (
	"database/sql"
	"strings"

	"app/internal/apiwrite"
	"app/models"
)

// Both operations check the destination, even when the source has lost access.
const allowedTokens = `SELECT t.id FROM integration_tokens t WHERE t.team_id=$3 AND
 (NOT t.restrict_to_environments OR EXISTS (SELECT 1 FROM environment_integration_token g
 WHERE g.integration_token_id=t.id AND g.environment_id=$4))`

// MoveBlocker returns the sources that prevent a move after the caller authorizes the target.
func MoveBlocker(u *apiwrite.Unit, source *apiwrite.Record, team, environment int64) (string, error) {
	links, err := models.List[models.SecretManagerLink](u.Ctx, "id", `resourceable_type=$1 AND resourceable_id=$2
 AND integration_token_id NOT IN (`+allowedTokens+")", source.Model.Class, source.ID(), team, environment)
	if err != nil || len(links) == 0 {
		return "", err
	}
	names := make([]string, 0, len(links))
	for _, link := range links {
		names = append(names, link.Name)
	}
	return "These secret manager sources are unavailable in the target environment: " + strings.Join(names, ", ") + ". Remove them, or allow their tokens in that environment.", nil
}

type RestrictedSource struct {
	Name    string  `json:"name"`
	Allowed []int64 `json:"allowed"`
}

// RestrictedSources includes tokens with no grants so that the form warns for every destination.
func RestrictedSources(u *apiwrite.Unit, source *apiwrite.Record, team int64) ([]RestrictedSource, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT l.id,l.name,g.environment_id FROM secret_manager_links l
 JOIN integration_tokens t ON t.id=l.integration_token_id
 LEFT JOIN environment_integration_token g ON g.integration_token_id=t.id
 WHERE l.resourceable_type=$1 AND l.resourceable_id=$2 AND t.team_id=$3 AND t.restrict_to_environments
 ORDER BY l.id,g.environment_id`, source.Model.Class, source.ID(), team)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RestrictedSource{}
	var last int64
	for rows.Next() {
		var id int64
		var name string
		var environment sql.NullInt64
		if err := rows.Scan(&id, &name, &environment); err != nil {
			return nil, err
		}
		if len(out) == 0 || id != last {
			out = append(out, RestrictedSource{name, []int64{}})
			last = id
		}
		if environment.Valid {
			s := &out[len(out)-1]
			s.Allowed = append(s.Allowed, environment.Int64)
		}
	}
	return out, rows.Err()
}

// OmittedSources lists the links that cannot have a grant for a new environment.
// Resource IDs are unique only within their model class.
func OmittedSources(u *apiwrite.Unit, team int64, groups ...[]*apiwrite.Record) ([]string, error) {
	omitted := []string{}
	names := map[string]map[int64]string{}
	ids := []int64{}
	for _, list := range groups {
		for _, r := range list {
			class := r.Model.Class
			if names[class] == nil {
				names[class] = map[int64]string{}
			}
			names[class][r.ID()] = r.Text("name")
			ids = append(ids, r.ID())
		}
	}
	if len(ids) > 0 {
		links, err := models.List[models.SecretManagerLink](u.Ctx, "id", `resourceable_id=ANY($1) AND integration_token_id IN
 (SELECT id FROM integration_tokens WHERE team_id=$2 AND restrict_to_environments)`, ids, team)
		if err != nil {
			return nil, err
		}
		for _, link := range links {
			if name, ok := names[link.ResourceableType][link.ResourceableID]; ok {
				omitted = append(omitted, name+" / "+link.Name)
			}
		}
	}
	return omitted, nil
}
