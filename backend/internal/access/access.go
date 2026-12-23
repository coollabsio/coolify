// Package access authenticates read-only REST requests against Coolify's Sanctum tables.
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
	Layers [][]scopes.Location
}

const (
	exceedsMessage  = "This API token has more access than you have in this team. Revoke it and create a new token."
	disabledMessage = "API is disabled."
	ipDeniedMessage = "You are not allowed to access the API."
)

// Authenticate applies the Sanctum, membership, instance and read-ability checks in PHP order.
// The pilot database role cannot write token usage timestamps or audit events.
func Authenticate(w http.ResponseWriter, r *http.Request, db *sql.DB, cloud bool, allow func(int64) bool) (Principal, bool) {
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
	digest, id, ok := bearer(r.Header.Get("Authorization"))
	if !ok {
		return deny(401, "Unauthenticated.")
	}

	var p Principal
	var team sql.NullInt64
	var role sql.NullString
	var abilities, tokenScopes, memberAccess []byte
	// Sanctum stores team_id as varchar. Match it to the canonical numeric ID.
	err := db.QueryRowContext(r.Context(), `
 SELECT t.id, u.id, team.id, member.role, t.abilities, t.scopes, member.access
 FROM personal_access_tokens t
 JOIN users u ON u.id = t.tokenable_id
 LEFT JOIN teams team ON team.id::text = t.team_id
 LEFT JOIN team_user member ON member.team_id = team.id AND member.user_id = u.id
 WHERE t.token = $1 AND ($2::bigint IS NULL OR t.id = $2)
 AND t.tokenable_type = $3 AND t.paused_at IS NULL
 AND (t.expires_at IS NULL OR t.expires_at > (CURRENT_TIMESTAMP AT TIME ZONE 'UTC'))`,
		digest, id, `App\Models\User`).Scan(
		&p.TokenID, &p.UserID, &team, &role, &abilities, &tokenScopes, &memberAccess)
	if errors.Is(err, sql.ErrNoRows) {
		return deny(401, "Unauthenticated.")
	}
	if err != nil {
		return deny(503, unavailable)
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
	p.Layers, allowed, err = visibility(r.Context(), db, p.TeamID, role.String, levels, tokenScopes, memberAccess)
	if err != nil {
		return deny(503, unavailable)
	}
	if !allowed {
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
	if !slices.Contains(levels, "read") && !slices.Contains(levels, "root") && !slices.Contains(levels, "*") {
		return deny(403, "Missing required permissions: read")
	}
	return p, true
}

// Sanctum accepts a token alone or an ID and token separated by a pipe.
func bearer(header string) (string, *int64, bool) {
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
