// Package access authenticates REST requests against Coolify's Sanctum tables.
package access

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"app/internal/apipage"
	"app/internal/scopes"
)

// Principal contains the identity and visibility constraints for this request only.
type Principal struct {
	UserID, TeamID, TokenID int64
	// TokenName is set only for a token without a row. See ForSession.
	TokenName string
	// Each layer must independently permit a row. An empty layer grants nothing.
	Layers [][]scopes.Location
	// Admin refers to role in the token team, including team zero.
	// Sensitive mirrors can_read_sensitive. Server secrets additionally
	// require team-wide scope. Resource secrets have their own policy.
	Admin, Sensitive, ServerSensitive bool
	abilities                         []string
	scoped                            bool
	members                           []grant
	servers                           []string
}

const (
	exceedsMessage        = "This API token has more access than you have in this team. Revoke it and create a new token."
	disabledMessage       = "API is disabled."
	ipDeniedMessage       = "You are not allowed to access the API."
	teamLevelAdminMessage = "Only team owners and admins can change team-level settings and infrastructure."
)

// scopedAccessRoutes are the first path segments after /api/v1/ of the routes that
// work on projects and their resources. Other routes are team-level.
var scopedAccessRoutes = []string{
	"applications", "cluster-applications", "cluster-databases", "cluster-stacks", "services",
	"databases", "projects", "deploy", "deployments", "resources", "version", "vulnerabilities",
}

// serverScopeSections are the path segments after /api/v1/servers/{uuid}/ that a
// token with a server grant can use on that server.
var serverScopeSections = []string{
	"domains", "resources", "metrics", "docker-cleanup", "log-drains", "sentinel", "image-scanning",
	"cloudflare-tunnel", "proxy", "validate", "host-key", "destinations", "exec",
}

// Authenticate applies the Sanctum, membership, instance and ability checks in PHP order.
// Pass nil effects to keep the pilot read-only.
func Authenticate(w http.ResponseWriter, r *http.Request, db *sql.DB, cloud bool, allow func(Principal) bool, effects *Effects, required ...string) (Principal, bool) {
	deny := func(code int, msg string) (Principal, bool) {
		body := map[string]any{"message": msg}
		if msg == disabledMessage || msg == ipDeniedMessage {
			body["success"] = false
		}
		apipage.Write(w, code, body)
		return Principal{}, false
	}
	failed := func(err error) (Principal, bool) {
		logFailure(err)
		return deny(503, unavailable)
	}
	unauthenticated := func() (Principal, bool) {
		if r.URL.Path != mcpPath {
			effects.audit(r, db, cloud, nil, "unauthenticated", "Auth Unauthenticated", map[string]any{
				"reason": "Unauthenticated.", "guards": []string{"sanctum"},
			})
		}
		return deny(http.StatusUnauthorized, "Unauthenticated.")
	}
	// The API and MCP switches use ApiIpAllowed, which Laravel runs after
	// Sanctum and the throttle. They remain reachable with the API off and
	// still require a write token.
	ipOnly := r.URL.Path == "/api/v1/disable" ||
		(r.Method == http.MethodPost && (r.URL.Path == "/api/v1/mcp/disable" || r.URL.Path == "/api/v1/mcp/enable"))
	// The caller of the MCP route checks its switches and the address.
	mcp, bridge := r.URL.Path == mcpPath, BridgeOf(r.Context())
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
		return failed(err)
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
			return failed(err)
		}
	}
	// PHP throttles authenticated requests before checking membership and abilities.
	p.TeamID = team.Int64
	if !allow(p) {
		return Principal{}, false
	}
	if !cloud && ipOnly {
		if code, message := instanceDenial(r, db, false); code != 0 {
			return deny(code, message)
		}
	}
	if !team.Valid || !role.Valid {
		return deny(401, "Invalid token.")
	}
	var levels []string
	if abilities != nil && json.Unmarshal(abilities, &levels) != nil {
		return deny(401, "Invalid token.")
	}
	var allowed bool
	p.Layers, allowed, err = p.visibility(r.Context(), db, role.String, levels, tokenScopes, memberAccess)
	if err != nil {
		return failed(err)
	}
	if !allowed {
		effects.audit(r, db, cloud, &p, "token_exceeds_access", "Auth Token Exceeds Access", map[string]any{
			"token_id": p.TokenID, "team_id": p.TeamID, "abilities": levels,
		})
		if mcp {
			denyMCP(w, r)
			return Principal{}, false
		}
		return deny(403, exceedsMessage)
	}

	if !cloud && !ipOnly && !mcp {
		if code, message := instanceDenial(r, db, bridge == nil); code != 0 {
			return deny(code, message)
		}
	}
	if !mcp && !p.allowsRoute(r) {
		effects.audit(r, db, cloud, &p, "scope_denied", "Auth Scope Denied", map[string]any{
			"token_id": p.TokenID, "path": strings.Trim(r.URL.Path, "/"),
		})
		return deny(403, "This API token is limited to selected projects, environments, resources, or servers, so it cannot use this endpoint.")
	}

	p.abilities = levels
	p.scoped = tokenScopes != nil
	p.Admin = role.String == "admin" || role.String == "owner"
	p.Sensitive = !ipOnly && p.Admin && p.HasAbility("read:sensitive")
	p.ServerSensitive = p.Sensitive && len(p.Layers) == 0
	if bridge != nil {
		bridge.Sensitive = p.Sensitive
	}
	if mcp {
		return p, true // Each tool checks its ability.
	}

	if len(required) == 0 {
		required = routeAbilities(r)
	}
	if group := teamLevelDenied(r, p, required); group != "" {
		effects.audit(r, db, cloud, &p, "team_level_denied", "Auth Team Level Denied", map[string]any{
			"token_id": p.TokenID, "path": strings.Trim(r.URL.Path, "/"), "required_abilities": strings.Split(group, ","),
		})
		return deny(http.StatusForbidden, teamLevelAdminMessage)
	}
	for _, group := range required {
		abilities := strings.Split(group, ",")
		if !slices.ContainsFunc(abilities, p.HasAbility) {
			effects.audit(r, db, cloud, &p, "ability_denied", "Auth Ability Denied", map[string]any{
				"token_id": p.TokenID, "required_abilities": abilities, "reason": "Invalid ability provided.",
			})
			return deny(403, "Missing required permissions: "+strings.Join(abilities, ", "))
		}
	}
	return p, true
}

const unavailable = "Service unavailable."

// logFailure tells the administrator why requests get a 503. A caller that went away is no failure.
func logFailure(err error) {
	if !errors.Is(err, context.Canceled) {
		log.Printf("api: the access check failed: %v", err)
	}
}

func instanceDenial(r *http.Request, db *sql.DB, requireEnabled bool) (int, string) {
	var enabled bool
	var ips, trusted string
	err := db.QueryRowContext(r.Context(), `
 SELECT is_api_enabled, COALESCE(allowed_ips,''), COALESCE(trusted_proxies,'')
 FROM instance_settings WHERE id = 0`).Scan(&enabled, &ips, &trusted)
	if err != nil {
		logFailure(err)
		return 503, unavailable
	}
	if requireEnabled && !enabled {
		return 403, disabledMessage
	}
	if strings.TrimSpace(ips) != "" && !allowedIP(ClientIP(r, trusted, false), ips) {
		return 403, ipDeniedMessage
	}
	return 0, ""
}

// Scoped tokens need an explicit route exception before the ability check.
func (p Principal) allowsRoute(r *http.Request) bool {
	if len(p.Layers) == 0 {
		return true
	}
	section, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/v1/"), "/")
	if slices.Contains(scopedAccessRoutes, section) {
		return true
	}
	if section != "servers" || len(p.servers) == 0 {
		return false
	}

	// An encoded separator cannot change which server or section a grant covers.
	if strings.Contains(strings.ToLower(r.URL.RawPath), "%2f") {
		return false
	}
	uuid, endpoint, _ := strings.Cut(rest, "/")
	get := r.Method == http.MethodGet || r.Method == http.MethodHead
	if uuid == "" {
		return get && rest == ""
	}
	if !p.CanAccessServer(uuid) {
		return false
	}
	subsection, _, _ := strings.Cut(endpoint, "/")
	switch subsection {
	case "resources", "domains", "metrics":
		if !get {
			return false
		}
	case "":
		if !get && r.Method != http.MethodPatch {
			return false
		}
	case "destinations", "docker-cleanup", "log-drains", "sentinel", "image-scanning", "cloudflare-tunnel", "proxy", "validate", "host-key", "exec":
	default:
		return false
	}
	return true
}

// teamLevelDenied returns the ability group that needs a team admin, or "".
// Write abilities on team-level routes, except the coolify.json routes and the
// server endpoints of a server grant, belong to team owners and admins only.
func teamLevelDenied(r *http.Request, p Principal, required []string) string {
	if !teamLevelRoute(r) {
		return ""
	}
	if p.Admin || allowedByServerGrant(r, p) || memberWriteRoute(r.URL.Path) {
		return ""
	}
	for _, group := range required {
		if !slices.Contains(strings.Split(group, ","), "read") {
			return group
		}
	}
	return ""
}

// teamLevelRoute tells whether the first path segment after /api/v1/ is not a
// resource route that access grants and token scopes can limit.
func teamLevelRoute(r *http.Request) bool {
	path, ok := strings.CutPrefix(r.URL.Path, "/api/v1/")
	if !ok {
		return false
	}
	section, _, _ := strings.Cut(path, "/")
	return !slices.Contains(scopedAccessRoutes, section)
}

// allowedByServerGrant mirrors ApiAbility::allowedByServerGrant: a token with
// server grants can list its servers and use GET or PATCH of a server and the
// sections of that server that are in serverScopeSections.
func allowedByServerGrant(r *http.Request, p Principal) bool {
	path, ok := strings.CutPrefix(strings.Trim(r.URL.Path, "/"), "api/v1/")
	if !ok {
		return false
	}
	parts := strings.Split(path, "/")
	if len(parts) == 0 || parts[0] != "servers" {
		return false
	}
	get := r.Method == http.MethodGet || r.Method == http.MethodHead
	if len(parts) == 1 {
		return get && len(p.servers) != 0
	}
	allowed := len(parts) == 2 && (get || r.Method == http.MethodPatch)
	if len(parts) > 2 {
		allowed = slices.Contains(serverScopeSections, parts[2])
	}
	return allowed && slices.Contains(p.servers, parts[1])
}

// memberWriteRoute mirrors ApiAbility::MEMBER_WRITE_ROUTES: the paths whose
// controller checks the environment itself instead of a team admin.
func memberWriteRoute(path string) bool {
	rest, ok := strings.CutPrefix(path, "/api/v1/")
	if !ok {
		return false
	}
	if strings.HasPrefix(rest, "config/") {
		return true
	}
	after, ok := strings.CutPrefix(rest, "environments/")
	if !ok {
		return false
	}
	before, _, found := strings.Cut(after, "/config/")
	return found && before != ""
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
