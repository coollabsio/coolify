package access

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"app/internal/scopes"
)

// AllowGuest is ApiAllowed for a route without a token: the API is enabled and
// the client is in the IP allowlist. It writes the refusal.
func AllowGuest(w http.ResponseWriter, r *http.Request, db *sql.DB, cloud bool) bool {
	if cloud {
		return true
	}
	code, message := instanceDenial(r, db, true)
	if code == 0 {
		return true
	}
	body := map[string]any{"message": message}
	if code == http.StatusForbidden {
		body["success"] = false
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(body)
	return false
}

// UserHolds tells if a user has every ability on every scope in the team now, as
// AccessResolver::userHolds(). Null scopes mean the whole team. write:sensitive
// needs an admin of the team.
func UserHolds(ctx context.Context, db *sql.DB, user, team int64, abilities []string, stored []byte) (bool, error) {
	var role sql.NullString
	var memberAccess []byte
	err := db.QueryRowContext(ctx, "SELECT role, access FROM team_user WHERE user_id=$1 AND team_id=$2 ORDER BY id LIMIT 1", user, team).Scan(&role, &memberAccess)
	member := !errors.Is(err, sql.ErrNoRows)
	if err != nil && member {
		return false, err
	}
	if role.String == "admin" || role.String == "owner" {
		return true, nil
	}
	if slices.Contains(abilities, "write:sensitive") {
		return false, nil
	}
	var members []grant
	switch {
	case !member:
	case memberAccess == nil || string(memberAccess) == "null":
		members = []grant{{Scope: "team", Levels: []string{"read"}}}
	case json.Unmarshal(memberAccess, &members) != nil:
		return false, nil
	}
	levels := slices.DeleteFunc(slices.Clone(abilities), func(ability string) bool { return !knownLevel(ability) })
	wanted := []grant{{Scope: "team"}}
	if stored != nil && string(stored) != "null" {
		wanted = nil
		if json.Unmarshal(stored, &wanted) != nil {
			return false, nil
		}
	}
	for _, g := range wanted {
		if g.Scope != "team" && g.UUID == "" || !slices.Contains([]string{"team", "project", "environment", "resource", "server"}, g.Scope) {
			continue
		}
		loc, err := scopes.Resolve(ctx, db, team, g.Scope, g.UUID)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !holds(members, loc, levels) {
			return false, nil
		}
	}
	return true, nil
}
