package access

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"app/internal/sqltext"
)

// Effects enables Sanctum usage tracking and the database audit channel.
// Prefix combines the Redis connection and Laravel cache prefixes.
type Effects struct {
	Writer   *sqltext.DB
	Redis    *redis.Client
	Prefix   string
	LogAudit func(*http.Request, int64)
	// Clock is time.Now when nil. The comparison of write routes freezes it.
	Clock func() time.Time
}

// AuditPolicyDenied mirrors the API authorization exception handler.
func (e *Effects) AuditPolicyDenied(r *http.Request, db *sqltext.DB, cloud bool, p *Principal) {
	e.AuditPolicyDeniedReason(r, db, cloud, p, "This action is unauthorized.")
}

// AuditPolicyDeniedReason records the message that the policy gave.
func (e *Effects) AuditPolicyDeniedReason(r *http.Request, db *sqltext.DB, cloud bool, p *Principal, reason string) {
	if p != nil && p.TokenName != "" {
		return // PHP records it only below /api.
	}
	e.audit(r, db, cloud, p, "policy_denied", "Auth Policy Denied", map[string]any{
		"reason": reason, "route": strings.Trim(r.URL.Path, "/"),
	})
}

func (e *Effects) audit(r *http.Request, db *sqltext.DB, cloud bool, p *Principal, action, description string, metadata map[string]any) {
	if e == nil || e.Writer == nil {
		return
	}
	ctx := r.Context()
	event := AuditEvent(ctx, "api.auth."+action)
	origin, _, _ := strings.Cut(event, ".")
	var trusted string
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(trusted_proxies,'') FROM instance_settings WHERE id=0`).Scan(&trusted); err != nil {
		log.Print("audit: cannot read trusted proxy settings")
	}
	var ip any
	if addr := ClientIP(r, trusted, cloud); addr.IsValid() {
		ip = addr.String()
	}
	if e.Redis != nil && (action == "unauthenticated" || action == "ability_denied" || action == "scope_denied") {
		// Match shouldRecordAuditEvent in bootstrap/helpers/audit.php across both runtimes.
		source := ip
		if p != nil && p.TokenName == "" {
			source = nil
		}
		data, _ := json.Marshal([]any{event, source, metadata["reason"], nil, nil, nil, "", metadata["token_id"], metadata["required_abilities"], nil, nil})
		key := fmt.Sprintf("%saudit-failure-dedup:%x", e.Prefix, sha256.Sum256(data))
		fresh, err := e.Redis.SetNX(ctx, key, "b:1;", 5*time.Minute).Result()
		if err == nil && !fresh {
			return
		}
	}
	actor := "system"
	var userID, teamID, tokenID any
	var name, email, tokenName sql.NullString
	if p != nil {
		if actor = "api_token"; origin == "mcp" {
			actor = origin
		}
		userID, teamID, tokenID = p.UserID, p.TeamID, p.tokenID()
		err := db.QueryRowContext(ctx, `SELECT u.name,u.email,COALESCE(NULLIF($3,''),t.name) FROM users u
 LEFT JOIN personal_access_tokens t ON t.id=$1 AND t.tokenable_id=u.id WHERE u.id=$2`, tokenID, userID, p.TokenName).Scan(&name, &email, &tokenName)
		if err != nil {
			log.Print("audit: cannot read actor details")
		}
	}
	payload, _ := json.Marshal(metadata)
	now := time.Now
	if e.Clock != nil {
		now = e.Clock
	}
	var id int64
	err := e.Writer.QueryRowContext(ctx, `
 INSERT INTO audit_events(team_id,event,source,action,level,actor_type,actor_id,actor_name,actor_email,
 actor_token_id,actor_token_name,resource_type,description,metadata,ip_address,user_agent,created_at)
 VALUES ($1,$2,$15,$3,'warning',$4,$5,$6,$7,$8,$9,'auth',$10,$11,$12,NULLIF(left($13,200),''),$14) RETURNING id`,
		teamID, event, action, actor, userID, name, email, tokenID, tokenName, description, payload, ip, strings.ToValidUTF8(r.UserAgent(), "�"), now().UTC().Format(time.DateTime), origin).Scan(&id)
	if err != nil {
		log.Print("audit: cannot save authentication failure")
	} else if e.LogAudit != nil {
		e.LogAudit(r, id)
	}
}
