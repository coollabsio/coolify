package projects

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"app/internal/access"
)

// The PHP model owns redaction and encryption. Only Go writes the audit row,
// in the same transaction that changed the project.
func projectEffects(ctx context.Context, tx *sql.Tx, p access.Principal, before, after summary, r *http.Request, cloud bool, encode func(*http.Request, map[string]any) ([]byte, error)) error {
	fields := []string{}
	changes := make(map[string]any)
	if before.Name != after.Name {
		fields = append(fields, "name")
		changes["name"] = map[string]string{"old": before.Name, "new": after.Name}
	}
	old, next := before.Description, after.Description
	if !sameDescription(old, next) {
		fields = append(fields, "description")
		changes["description"] = map[string]*string{"old": old, "new": next}
	}
	if len(fields) == 0 {
		return nil
	}
	out, err := encode(r, map[string]any{"project_name": after.Name, "changes": changes})
	if err != nil {
		return err
	}
	var audit struct {
		Name    *string `json:"project_name"`
		Changes string  `json:"changes"`
	}
	if json.Unmarshal(out, &audit) != nil || audit.Changes == "" || audit.Name == nil {
		return errors.New("invalid project audit response")
	}
	metadata, err := json.Marshal(map[string]any{"team_id": p.TeamID, "project_uuid": after.UUID, "project_name": *audit.Name, "changed_fields": fields})
	if err != nil {
		return err
	}

	var trusted string
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(trusted_proxies,'') FROM instance_settings WHERE id=0`).Scan(&trusted); err != nil {
		return err
	}
	var ip any
	if addr := access.ClientIP(r, trusted, cloud); addr.IsValid() {
		ip = addr.String()
	}
	result, err := tx.ExecContext(ctx, `
 INSERT INTO audit_events(team_id,event,source,action,level,actor_type,actor_id,actor_name,actor_email,
 actor_token_id,actor_token_name,resource_type,resource_uuid,resource_name,description,metadata,changes,ip_address,user_agent)
 SELECT $1,'api.project.updated','api','updated','info','api_token',u.id,u.name,u.email,
 t.id,t.name,'project',$4,$5,$6,$7,$8,$9,NULLIF(left($10,200),'')
 FROM personal_access_tokens t JOIN users u ON u.id=t.tokenable_id
 WHERE t.id=$2 AND u.id=$3 AND t.team_id=$1::bigint::text`,
		p.TeamID, p.TokenID, p.UserID, after.UUID, *audit.Name, strings.TrimSpace(*audit.Name+" Updated"), metadata, audit.Changes, ip, strings.ToValidUTF8(r.UserAgent(), "�"))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("project audit actor unavailable")
	}
	return nil
}

// Match BuildSearchIndex::cacheKey, including the root team's zero ID.
func clearProjectCache(ctx context.Context, e *access.Effects, p access.Principal) error {
	key := e.Prefix + "global_search_items_" + strconv.FormatInt(p.TeamID, 10)
	return e.Redis.Del(ctx, key).Err()
}
