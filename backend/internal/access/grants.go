package access

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"app/internal/scopes"
)

type grant struct {
	Scope  string   `json:"scope"`
	UUID   string   `json:"uuid"`
	Levels []string `json:"levels"`
}

// These implications apply to a member's grants. A bearer token still needs
// the literal read, root or wildcard ability in ApiAbility.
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

func visibility(ctx context.Context, db *sql.DB, teamID int64, role string, abilities []string, tokenScopes, memberAccess []byte) ([][]scopes.Location, bool, error) {
	var layers [][]scopes.Location
	var members []grant
	admin := role == "owner" || role == "admin"
	if !admin {
		for _, ability := range abilities {
			if _, known := includes[ability]; !known {
				return nil, false, nil
			}
		}
		if memberAccess == nil {
			members = []grant{{Scope: "team", Levels: []string{"read"}}}
		} else if json.Unmarshal(memberAccess, &members) != nil {
			return nil, false, nil
		}

		var layer []scopes.Location
		wholeTeam := false
		for _, g := range members {
			if !slices.ContainsFunc(g.Levels, knownLevel) || g.Scope == "server" {
				continue
			}
			if g.Scope == "team" {
				wholeTeam = true
				break
			}
			loc, err := scopes.Resolve(ctx, db, teamID, g.Scope, g.UUID)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, false, err
			}
			layer = append(layer, loc)
		}
		if !wholeTeam {
			layers = append(layers, layer)
		}
	}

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
		loc, err := scopes.Resolve(ctx, db, teamID, g.Scope, g.UUID)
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
		case "server": // Server grants only authorize server endpoints.
		default:
			layer = append(layer, loc)
		}
	}
	if !wholeTeam {
		layers = append(layers, layer)
	}
	return layers, true, nil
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
