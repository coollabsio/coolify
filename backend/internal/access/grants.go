package access

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"app/internal/scopes"
	"app/internal/sqltext"
)

type grant struct {
	Scope  string   `json:"scope"`
	UUID   string   `json:"uuid"`
	Levels []string `json:"levels"`
}

// These implications apply to a member's grants. A bearer token still needs
// the literal route ability, root or wildcard in ApiAbility.
var includes = map[string][]string{
	"root":           {"root", "delete", "write", "deploy", "read:sensitive", "read"},
	"write":          {"write", "deploy", "read:sensitive", "read"},
	"delete":         {"delete", "read"},
	"deploy":         {"deploy", "read"},
	"read:sensitive": {"read:sensitive", "read"},
	"read":           {"read"},
}

func knownLevel(level string) bool {
	_, ok := includes[level]
	return ok
}

func (p *Principal) visibility(ctx context.Context, db *sqltext.DB, role string, abilities []string, tokenScopes, memberAccess []byte) ([][]scopes.Location, bool, error) {
	admin := role == "owner" || role == "admin"
	if !admin {
		for _, ability := range abilities {
			if _, known := includes[ability]; !known {
				return nil, false, nil
			}
		}
	}
	layers, valid, err := p.memberLayers(ctx, db, role, memberAccess)
	if err != nil || !valid {
		return nil, false, err
	}
	members := p.members

	// A null scope is a team grant. An empty list grants no projects.
	var token []grant
	if tokenScopes == nil {
		token = []grant{{Scope: "team"}}
	} else if !slices.ContainsFunc(abilities, knownLevel) && !slices.Contains(abilities, "terminal") {
		// A wildcard passes the ability check but does not expand into scoped grants.
		return append(layers, nil), true, nil
	} else if json.Unmarshal(tokenScopes, &token) != nil {
		return nil, false, nil
	}
	var layer []scopes.Location
	wholeTeam := false
	for _, g := range token {
		loc, err := scopes.Resolve(ctx, db, p.TeamID, g.Scope, g.UUID)
		if errors.Is(err, sql.ErrNoRows) {
			if admin {
				continue
			}
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if !admin && !holds(members, loc, abilities) {
			return nil, false, nil
		}
		switch g.Scope {
		case "team":
			wholeTeam = true
		case "server":
			// Members cannot hold server grants. Every member layer must
			// already cover the whole team for a token server grant to apply.
			if len(layers) == 0 && g.UUID != "" {
				p.servers = append(p.servers, g.UUID)
			}
		default:
			layer = append(layer, loc)
		}
	}
	if !wholeTeam {
		layers = append(layers, layer)
		if len(p.servers) != 0 {
			// PHP resolves server grants in the token team before admitting
			// the list route or checking a server-specific section.
			rows, err := db.QueryContext(ctx, `SELECT uuid FROM servers
				WHERE team_id=$1 AND uuid=ANY($2) AND deleted_at IS NULL`, p.TeamID, p.servers)
			if err != nil {
				return nil, false, err
			}
			defer rows.Close()
			p.servers = nil
			for rows.Next() {
				var uuid string
				if err := rows.Scan(&uuid); err != nil {
					return nil, false, err
				}
				p.servers = append(p.servers, uuid)
			}
			if err := rows.Err(); err != nil {
				return nil, false, err
			}
		}
	}
	return layers, true, nil
}

// memberLayers reads the grants of a member. An owner or an admin has no limit, so no layer.
func (p *Principal) memberLayers(ctx context.Context, db *sqltext.DB, role string, stored []byte) (layers [][]scopes.Location, valid bool, err error) {
	if role == "owner" || role == "admin" {
		return nil, true, nil
	}
	var members []grant
	if stored == nil {
		members = []grant{{Scope: "team", Levels: []string{"read"}}}
	} else if json.Unmarshal(stored, &members) != nil {
		return nil, false, nil
	}
	p.members = members
	var layer []scopes.Location
	for _, g := range members {
		if !slices.ContainsFunc(g.Levels, knownLevel) || g.Scope == "server" {
			continue
		}
		if g.Scope == "team" {
			return nil, true, nil
		}
		loc, err := scopes.Resolve(ctx, db, p.TeamID, g.Scope, g.UUID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, false, err
		}
		layer = append(layer, loc)
	}
	return [][]scopes.Location{layer}, true, nil
}

// Each token ability must be covered at the requested scope or an ancestor.
func holds(members []grant, loc scopes.Location, abilities []string) bool {
	held := make(map[string]bool)
	for _, g := range members {
		if !g.covers(loc) {
			continue
		}
		for _, level := range g.Levels {
			for _, included := range includes[level] {
				held[included] = true
			}
		}
	}
	for _, ability := range abilities {
		if !held[ability] {
			return false
		}
	}
	return true
}

func (g grant) covers(loc scopes.Location) bool {
	switch g.Scope {
	case "team":
		return true
	case "project":
		return g.UUID != "" && g.UUID == loc.Project
	case "environment":
		return g.UUID != "" && g.UUID == loc.Environment
	case "resource":
		return g.UUID != "" && g.UUID == loc.Resource
	default:
		return false
	}
}
