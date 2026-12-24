package access

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"

	"app/internal/scopes"
)

// ForSession is the token that PHP makes in memory for a signed-in user of the canvas (UseSessionTeamApiToken). It has no
// row and no ID. grants is team_user.access, or nil for a member without stored grants.
func ForSession(ctx context.Context, db *sql.DB, user, team int64, role string, grants []byte) (Principal, error) {
	p := Principal{UserID: user, TeamID: team, TokenName: "deploy-canvas-session", Admin: role == "admin" || role == "owner"}
	if string(grants) == "null" {
		grants = nil
	}
	layers, valid, err := p.memberLayers(ctx, db, role, grants)
	if err != nil {
		return p, err
	}
	if !valid {
		layers = [][]scopes.Location{nil}
	}
	p.Layers = layers
	held := map[string]bool{}
	for _, g := range p.members {
		if !slices.Contains([]string{"team", "project", "environment", "resource"}, g.Scope) || g.Scope != "team" && g.UUID == "" {
			continue
		}
		for _, level := range g.Levels {
			for _, included := range includes[level] {
				held[included] = true
			}
		}
	}
	for _, ability := range []string{"read", "write", "deploy", "read:sensitive"} {
		if p.Admin || held[ability] {
			p.abilities = append(p.abilities, ability)
		}
	}
	p.Sensitive = p.Admin
	p.ServerSensitive = p.Admin
	return p, nil
}

// DenyAbility is the refusal of the ApiAbility middleware for a token without the ability.
func (e *Effects) DenyAbility(w http.ResponseWriter, r *http.Request, db *sql.DB, cloud bool, p Principal, ability string) {
	e.audit(r, db, cloud, &p, "ability_denied", "Auth Ability Denied", map[string]any{
		"token_id": p.tokenID(), "required_abilities": []string{ability}, "reason": "Invalid ability provided.",
	})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": "Missing required permissions: " + ability})
}

// tokenID is nil for a token without a row.
func (p Principal) tokenID() any {
	if p.TokenName != "" {
		return nil
	}
	return p.TokenID
}

// ModelSource is the first part of the audit events of changed models. PHP sees only a stored token as the API.
func (p Principal) ModelSource() string {
	if p.TokenName != "" {
		return "ui"
	}
	return "api"
}
