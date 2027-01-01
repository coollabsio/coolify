package webauth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"app/internal/scopes"
)

// Access levels of a member grant and the levels that each one includes.
var levels = map[string][]string{
	"root":           {"root", "delete", "write", "deploy", "read:sensitive", "read"},
	"write":          {"write", "deploy", "read:sensitive", "read"},
	"delete":         {"delete", "read"},
	"deploy":         {"deploy", "read"},
	"read:sensitive": {"read:sensitive", "read"},
	"read":           {"read"},
}

// Access is what a user can do in one team. It mirrors AccessResolver for a browser session. Take it from the team of
// the loaded record, never from the session team, when the record can belong to another team.
type Access struct {
	team   []string // levels on the whole team
	grants []accessGrant
	held   []string // levels of all grants, also of those whose record is gone
}

type accessGrant struct {
	scopes.Location
	levels []string
}

// AccessTo returns the access of the user in a team. Without a membership it allows nothing.
func (c *Context) AccessTo(teamID int64) (*Access, error) {
	if c.User == nil {
		return &Access{}, nil
	}
	return resolveAccess(c, c.App.DB, c.User.TeamByID(teamID))
}

// MenuAccess is the access that decides about the links of the menu. A team that still waits for the two-factor
// authentication of the user has its full menu. Its records stay closed: use AccessTo for them.
func (c *Context) MenuAccess() (*Access, error) {
	return resolveAccess(c, c.App.DB, c.User.Membership(c.Team.ID))
}

// StoredAccess is the access of a user in a team for a job, which has no session.
func StoredAccess(ctx context.Context, db *sql.DB, user, team int64) (*Access, error) {
	found := &Team{ID: team}
	err := db.QueryRowContext(ctx, "SELECT role, access FROM team_user WHERE user_id=$1 AND team_id=$2", user, team).Scan(&found.Role, &found.access)
	if errors.Is(err, sql.ErrNoRows) {
		return &Access{}, nil
	}
	if err != nil {
		return nil, err
	}
	return resolveAccess(ctx, db, found)
}

func resolveAccess(ctx context.Context, db *sql.DB, team *Team) (*Access, error) {
	a := &Access{}
	if team == nil {
		return a, nil
	}
	if team.Admin() {
		a.team, a.held = levels["root"], levels["root"]
		return a, nil
	}
	if team.access == nil || string(team.access) == "null" {
		a.team, a.held = levels["read"], levels["read"]
		return a, nil
	}
	var stored []struct {
		Scope  string   `json:"scope"`
		UUID   string   `json:"uuid"`
		Levels []string `json:"levels"`
	}
	if json.Unmarshal(team.access, &stored) != nil {
		return a, nil
	}
	for _, grant := range stored {
		var expanded []string
		for _, level := range grant.Levels {
			expanded = append(expanded, levels[level]...)
		}
		if len(expanded) == 0 {
			continue
		}
		switch grant.Scope {
		case "team":
			a.team, a.held = append(a.team, expanded...), append(a.held, expanded...)
		case "project", "environment", "resource":
			if grant.UUID != "" {
				a.held = append(a.held, expanded...)
			}
			location, err := scopes.Resolve(ctx, db, team.ID, grant.Scope, grant.UUID)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, err
			}
			a.grants = append(a.grants, accessGrant{location, expanded})
		}
	}
	return a, nil
}

// WholeTeam tells whether a grant covers the team. Routes with EnsureTeamWideAccess need it.
func (a *Access) WholeTeam() bool { return len(a.team) > 0 }

// HoldsSomewhere tells whether any grant has the level. The scope of the grant does not count.
func (a *Access) HoldsSomewhere(level string) bool { return slices.Contains(a.held, level) }

// Allows checks a level on a record. Leave environment and resource empty for a project, and all three empty for a
// team-wide action.
func (a *Access) Allows(level, project, environment, resource string) bool {
	if slices.Contains(a.team, level) {
		return true
	}
	return slices.ContainsFunc(a.grants, func(g accessGrant) bool {
		return g.Project != "" && slices.Contains(g.levels, level) && g.Project == project &&
			(g.Environment == "" || g.Environment == environment) && (g.Resource == "" || g.Resource == resource)
	})
}

// OpensProject tells whether the user sees the project page: a grant on the project or on something in it.
func (a *Access) OpensProject(project string) bool {
	return a.WholeTeam() || slices.ContainsFunc(a.grants, func(g accessGrant) bool { return project != "" && g.Project == project })
}

// OpensEnvironment tells whether the user sees the environment: a grant on it, on its project or on a resource in it.
func (a *Access) OpensEnvironment(project, environment string) bool {
	return a.WholeTeam() || slices.ContainsFunc(a.grants, func(g accessGrant) bool {
		return environment != "" && g.Project == project && (g.Environment == "" || g.Environment == environment)
	})
}

// Scope returns the UUIDs that a query must use for a user without team-wide access.
func (a *Access) Scope() (projects, environments, resources []string) {
	projects, environments, resources = []string{}, []string{}, []string{}
	for _, g := range a.grants {
		switch {
		case g.Resource != "":
			resources = append(resources, g.Resource)
		case g.Environment != "":
			environments = append(environments, g.Environment)
		default:
			projects = append(projects, g.Project)
		}
	}
	return projects, environments, resources
}

// ReadsAny tells whether the user can read the shared variables of any project, and of any environment. A grant on an
// environment opens its project only for navigation.
func (a *Access) ReadsAny(ctx context.Context, db *sql.DB) (project, environment bool, err error) {
	projects := []string{}
	for _, g := range a.grants {
		if g.Resource != "" || !slices.Contains(g.levels, "read") {
			continue
		}
		if g.Environment != "" {
			environment = true
		} else {
			project, projects = true, append(projects, g.Project)
		}
	}
	if project && !environment {
		err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM environments e JOIN projects p ON p.id=e.project_id WHERE p.uuid=ANY($1))`, projects).Scan(&environment)
	}
	return project, environment, err
}
