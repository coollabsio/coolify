// Package access authenticates REST requests against Coolify's Sanctum tables.
package access

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"app/internal/scopes"
)

// Principal contains the identity and visibility constraints for this request only.
type Principal struct {
	UserID, TeamID, TokenID int64
	// Each layer must independently permit a row. An empty layer grants nothing.
	Layers  [][]scopes.Location
	write   bool
	servers []string
}

// CanWriteProject requires a grant on the project itself in every layer.
// visibility already checked that the member holds every token ability at
// each token scope. A child grant only makes its parent visible.
func (p Principal) CanWriteProject(uuid string) bool {
	if !p.write || uuid == "" {
		return false
	}
	for _, layer := range p.Layers {
		if !slices.Contains(layer, scopes.Location{Project: uuid}) {
			return false
		}
	}
	return true
}

const (
	exceedsMessage  = "This API token has more access than you have in this team. Revoke it and create a new token."
	disabledMessage = "API is disabled."
	ipDeniedMessage = "You are not allowed to access the API."
)

// Authenticate applies the Sanctum, membership, instance and ability checks in PHP order.
// Pass nil effects to keep the pilot read-only.
func Authenticate(w http.ResponseWriter, r *http.Request, db *sql.DB, cloud bool, allow func(int64) bool, effects *Effects) (Principal, bool) {
	deny := func(code int, msg string) (Principal, bool) {
		body := map[string]any{"message": msg}
		if msg == disabledMessage || msg == ipDeniedMessage {
			body["success"] = false
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-cache, private")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(body)
		return Principal{}, false
	}
	const unavailable = "Service unavailable."
	unauthenticated := func() (Principal, bool) {
		effects.audit(r, db, cloud, nil, "unauthenticated", "Auth Unauthenticated", map[string]any{
			"reason": "Unauthenticated.", "guards": []string{"sanctum"},
		})
		return deny(http.StatusUnauthorized, "Unauthenticated.")
	}
	digest, id, ok := Bearer(r.Header.Get("Authorization"))
	if !ok {
		return unauthenticated()
	}

	var p Principal
	var team sql.NullInt64
	var touch bool
	var role sql.NullString
	var abilities, tokenScopes, memberAccess []byte
	// Sanctum stores team_id as varchar. Match it to the canonical numeric ID.
	err := db.QueryRowContext(r.Context(), `
 SELECT t.id, u.id, team.id, member.role, t.abilities, t.scopes, member.access,
 t.last_used_at IS NULL OR t.last_used_at < date_trunc('second', CURRENT_TIMESTAMP AT TIME ZONE 'UTC')
 FROM personal_access_tokens t
 JOIN users u ON u.id = t.tokenable_id
 LEFT JOIN teams team ON team.id::text = t.team_id
 LEFT JOIN team_user member ON member.team_id = team.id AND member.user_id = u.id
 WHERE t.token = $1 AND ($2::bigint IS NULL OR t.id = $2)
 AND t.tokenable_type = $3 AND t.paused_at IS NULL
 AND (t.expires_at IS NULL OR t.expires_at > (CURRENT_TIMESTAMP AT TIME ZONE 'UTC'))`,
		digest, id, `App\Models\User`).Scan(
		&p.TokenID, &p.UserID, &team, &role, &abilities, &tokenScopes, &memberAccess, &touch)
	if errors.Is(err, sql.ErrNoRows) {
		return unauthenticated()
	}
	if err != nil {
		return deny(503, unavailable)
	}
	if touch && effects != nil && effects.Writer != nil {
		// Sanctum touches the token before throttling. Avoid repeat writes in the same second.
		_, err = effects.Writer.ExecContext(r.Context(), `
 UPDATE personal_access_tokens
 SET last_used_at = date_trunc('second', CURRENT_TIMESTAMP AT TIME ZONE 'UTC'),
     updated_at = date_trunc('second', CURRENT_TIMESTAMP AT TIME ZONE 'UTC')
 WHERE id=$1 AND token=$2
 AND (last_used_at IS NULL OR last_used_at < date_trunc('second', CURRENT_TIMESTAMP AT TIME ZONE 'UTC'))`, p.TokenID, digest)
		if err != nil {
			return deny(503, unavailable)
		}
	}
	// PHP throttles authenticated requests before checking membership and abilities.
	if !allow(p.UserID) {
		return Principal{}, false
	}
	if !team.Valid || !role.Valid {
		return deny(401, "Invalid token.")
	}
	p.TeamID = team.Int64
	var levels []string
	if abilities != nil && json.Unmarshal(abilities, &levels) != nil {
		return deny(401, "Invalid token.")
	}
	var allowed bool
	p.Layers, allowed, err = p.visibility(r.Context(), db, role.String, levels, tokenScopes, memberAccess)
	if err != nil {
		return deny(503, unavailable)
	}
	if !allowed {
		effects.audit(r, db, cloud, &p, "token_exceeds_access", "Auth Token Exceeds Access", map[string]any{
			"token_id": p.TokenID, "team_id": p.TeamID, "abilities": levels,
		})
		return deny(403, exceedsMessage)
	}

	if !cloud {
		var enabled bool
		var ips, trusted string
		err = db.QueryRowContext(r.Context(), `
 SELECT is_api_enabled, COALESCE(allowed_ips,''), COALESCE(trusted_proxies,'')
 FROM instance_settings WHERE id = 0`).Scan(&enabled, &ips, &trusted)
		if err != nil {
			return deny(503, unavailable)
		}
		if !enabled {
			return deny(403, disabledMessage)
		}
		if strings.TrimSpace(ips) != "" && !allowedIP(ClientIP(r, trusted, false), ips) {
			return deny(403, ipDeniedMessage)
		}
	}
	allowed, err = p.allowsRoute(r, db)
	if err != nil {
		return deny(503, unavailable)
	}
	if !allowed {
		effects.audit(r, db, cloud, &p, "scope_denied", "Auth Scope Denied", map[string]any{
			"token_id": p.TokenID, "path": strings.Trim(r.URL.Path, "/"),
		})
		return deny(403, "This API token is limited to selected projects, environments, resources, or servers, so it cannot use this endpoint.")
	}

	ability := "read"
	if r.Method == http.MethodPatch {
		ability = "write"
	}
	explicit := slices.Contains(levels, ability) || slices.Contains(levels, "root")
	if !explicit && !slices.Contains(levels, "*") {
		effects.audit(r, db, cloud, &p, "ability_denied", "Auth Ability Denied", map[string]any{
			"token_id": p.TokenID, "required_abilities": []string{ability}, "reason": "Invalid ability provided.",
		})
		return deny(403, "Missing required permissions: "+ability)
	}
	// A wildcard passes Sanctum but is not a scoped AccessLevel.
	p.write = ability == "write" && (explicit || tokenScopes == nil)
	return p, true
}

// Scoped tokens need an explicit route exception before the ability check.
func (p Principal) allowsRoute(r *http.Request, db *sql.DB) (bool, error) {
	section, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/v1/"), "/")
	if len(p.Layers) == 0 || section == "projects" || section == "version" {
		return true, nil
	}
	if section != "servers" || r.Method != http.MethodGet {
		return false, nil
	}
	uuid, endpoint, _ := strings.Cut(rest, "/")
	if endpoint != "resources" || !slices.Contains(p.servers, uuid) {
		return false, nil
	}
	// A stale or foreign grant is ignored by PHP before the controller runs.
	var found bool
	err := db.QueryRowContext(r.Context(), `SELECT EXISTS (
        SELECT 1 FROM servers WHERE team_id=$1 AND uuid=$2 AND deleted_at IS NULL
    )`, p.TeamID, uuid).Scan(&found)
	return found, err
}

// Bearer returns the digest and optional ID. Sanctum accepts a token alone or an ID and token separated by a pipe.
func Bearer(header string) (string, *int64, bool) {
	scheme, secret, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || secret == "" {
		return "", nil, false
	}
	var id *int64
	if prefix, token, found := strings.Cut(secret, "|"); found {
		number, err := strconv.ParseUint(prefix, 10, 63)
		if err != nil || token == "" {
			return "", nil, false
		}
		value := int64(number)
		id = &value
		secret = token
	}
	digest := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(digest[:]), id, true
}
