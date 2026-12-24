package projects

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apiwrite"
	"go.laravel.com/crypt"
)

func auditValue(text *string) *string {
	if text == nil {
		return nil
	}
	value := apiwrite.StripURLCredentials(*text)
	return &value
}

func projectEffects(ctx context.Context, tx *sql.Tx, p access.Principal, before, after summary, r *http.Request, effects *access.Effects, cloud bool, audit *crypt.Encrypter) error {
	fields := []string{}
	changes := make(map[string]any)
	if before.Name != after.Name {
		fields = append(fields, "name")
		changes["name"] = map[string]string{"old": apiwrite.StripURLCredentials(before.Name), "new": apiwrite.StripURLCredentials(after.Name)}
	}
	old, next := before.Description, after.Description
	if !sameDescription(old, next) {
		fields = append(fields, "description")
		changes["description"] = map[string]*string{"old": auditValue(old), "new": auditValue(next)}
	}
	if len(fields) == 0 {
		return nil
	}
	return writeAudit(ctx, tx, p, r, effects, cloud, audit, p.ModelSource()+".project.updated", "project", "updated", after, map[string]any{"changed_fields": fields}, changes)
}

func writeAudit(ctx context.Context, tx *sql.Tx, p access.Principal, r *http.Request, effects *access.Effects, cloud bool, audit *crypt.Encrypter, event, resource, action string, item summary, meta, changes map[string]any) error {
	// Eloquent's encrypted:array cast encrypts JSON without PHP serialization.
	var encrypted *string
	if len(changes) > 0 {
		payload, err := audit.Encrypt(changes)
		if err != nil {
			return err
		}
		encrypted = &payload
	}
	name := apiwrite.StripURLCredentials(item.Name)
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
	source, _, _ := strings.Cut(event, ".")
	actor := "api_token"
	if source == "mcp" {
		actor = "mcp"
	}
	var ip any
	if addr := access.ClientIP(r, trusted, cloud); addr.IsValid() {
		ip = addr.String()
	}
	result, err := tx.ExecContext(ctx, `
 INSERT INTO audit_events(team_id,event,source,action,level,actor_type,actor_id,actor_name,actor_email,
 actor_token_id,actor_token_name,resource_type,resource_uuid,resource_name,description,metadata,changes,ip_address,user_agent,created_at)
 SELECT $1,$11,$14,$12,'info',$15,u.id,u.name,u.email,
 t.id,COALESCE(NULLIF($17,''),t.name),$13,$4,$5,$6,$7,$8,$9,NULLIF(left($10,200),''),$16
 FROM users u LEFT JOIN personal_access_tokens t ON t.id=$2 AND t.tokenable_id=u.id AND t.team_id=$1::bigint::text
 WHERE u.id=$3 AND (t.id IS NOT NULL OR $17<>'')`,
		p.TeamID, p.TokenID, p.UserID, item.UUID, name, strings.TrimSpace(name+" "+strings.Join(title, " ")), metadata, encrypted, ip, strings.ToValidUTF8(r.UserAgent(), "�"), event, action, resource, source, actor, stamp(effects), p.TokenName)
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

// stamp is the time for a row.
func stamp(effects *access.Effects) string {
	now := time.Now
	if effects != nil && effects.Clock != nil {
		now = effects.Clock
	}
	return now().UTC().Format(time.DateTime)
}

// Match BuildSearchIndex::cacheKey, including the root team's zero ID.
func clearProjectCache(ctx context.Context, e *access.Effects, p access.Principal) error {
	key := e.Prefix + "global_search_items_" + strconv.FormatInt(p.TeamID, 10)
	return e.Redis.Del(ctx, key).Err()
}
