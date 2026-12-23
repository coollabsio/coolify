package projects

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"app/internal/access"
	"go.laravel.com/crypt"
)

// Match AuditEvent::stripUrlCredentials for the two permitted text fields.
// The project itself keeps its original values.
var urlCredentials = regexp.MustCompile(`\b([a-zA-Z][a-zA-Z0-9+.-]*://)[^/?#\s\v]+@`)

func auditText(text string) string {
	return urlCredentials.ReplaceAllString(text, "$1")
}

func auditValue(text *string) *string {
	if text == nil {
		return nil
	}
	value := auditText(*text)
	return &value
}

func projectEffects(ctx context.Context, tx *sql.Tx, p access.Principal, before, after summary, r *http.Request, cloud bool, audit *crypt.Encrypter) error {
	fields := []string{}
	changes := make(map[string]any)
	if before.Name != after.Name {
		fields = append(fields, "name")
		changes["name"] = map[string]string{"old": auditText(before.Name), "new": auditText(after.Name)}
	}
	old, next := before.Description, after.Description
	if !sameDescription(old, next) {
		fields = append(fields, "description")
		changes["description"] = map[string]*string{"old": auditValue(old), "new": auditValue(next)}
	}
	if len(fields) == 0 {
		return nil
	}
	return writeAudit(ctx, tx, p, r, cloud, audit, "project", "updated", after, map[string]any{"changed_fields": fields}, changes)
}

func writeAudit(ctx context.Context, tx *sql.Tx, p access.Principal, r *http.Request, cloud bool, audit *crypt.Encrypter, resource, action string, item summary, meta, changes map[string]any) error {
	// Eloquent's encrypted:array cast encrypts JSON without PHP serialization.
	var encrypted *string
	if len(changes) > 0 {
		payload, err := audit.Encrypt(changes)
		if err != nil {
			return err
		}
		encrypted = &payload
	}
	name := auditText(item.Name)
	meta["team_id"] = p.TeamID
	meta[resource+"_uuid"] = item.UUID
	if _, ok := meta["environment_name"]; !ok {
		meta[resource+"_name"] = name
	}
	title := strings.Split(action, "_")
	for i, word := range title {
		title[i] = strings.ToUpper(word[:1]) + word[1:]
	}
	metadata, err := json.Marshal(meta)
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
 SELECT $1,$11,'api',$12,'info','api_token',u.id,u.name,u.email,
 t.id,t.name,$13,$4,$5,$6,$7,$8,$9,NULLIF(left($10,200),'')
 FROM personal_access_tokens t JOIN users u ON u.id=t.tokenable_id
 WHERE t.id=$2 AND u.id=$3 AND t.team_id=$1::bigint::text`,
		p.TeamID, p.TokenID, p.UserID, item.UUID, name, strings.TrimSpace(name+" "+strings.Join(title, " ")), metadata, encrypted, ip, strings.ToValidUTF8(r.UserAgent(), "�"), "api."+resource+"."+action, action, resource)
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
