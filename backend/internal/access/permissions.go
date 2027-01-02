package access

import (
	"slices"

	"app/internal/scopes"
)

// HasAbility mirrors the Sanctum token middleware. Root does not replace a
// terminal grant. Scope and policy checks must still use the resource's team.
func (p Principal) HasAbility(ability string) bool {
	return slices.Contains(p.abilities, ability) || slices.Contains(p.abilities, "*") ||
		(ability != "terminal" && slices.Contains(p.abilities, "root"))
}

// A wildcard can pass the route middleware, but on a scoped token it does not
// expand to write or delete grants. Authentication already checked that the
// member holds every explicit token level at every granted location.
func (p Principal) permits(level string) bool {
	return slices.Contains(p.abilities, level) || slices.Contains(p.abilities, "root") ||
		(!p.scoped && slices.Contains(p.abilities, "*"))
}

// permitsAt is permits at one place. A stored token has only levels that its member holds at every place of the token, but
// a session token has each level that the member holds at some place.
func (p Principal) permitsAt(level, project, environment, resource string) bool {
	return p.permits(level) && p.holdsAt(level, project, environment, resource)
}

func (p Principal) holdsAt(level, project, environment, resource string) bool {
	return p.TokenName == "" || p.Admin || holds(p.members, scopes.Location{Project: project, Environment: environment, Resource: resource}, []string{level})
}

// Use the UUIDs of a team-filtered database row. A child grant grants
// navigation to its parent, but cannot authorize actions on the parent.
func (p Principal) covers(project, environment, resource string) bool {
	if project == "" {
		return false
	}
	for _, layer := range p.Layers {
		if !slices.ContainsFunc(layer, func(loc scopes.Location) bool {
			return loc.Project == project &&
				(loc.Environment == "" || loc.Environment == environment) &&
				(loc.Resource == "" || loc.Resource == resource)
		}) {
			return false
		}
	}
	return true
}

// CanOpen mirrors AccessResolver::canOpen for a project, or an environment of it: a grant on a child also shows its
// parents. A place that the user cannot open does not exist for them.
func (p Principal) CanOpen(project, environment string) bool {
	for _, layer := range p.Layers {
		if !slices.ContainsFunc(layer, func(loc scopes.Location) bool {
			return loc.Project == project && (environment == "" || loc.Environment == "" || loc.Environment == environment)
		}) {
			return false
		}
	}
	return true
}

// Allows mirrors AccessResolver::allows and, without a project, allowsTeamWide.
// Unlike the route-specific checks below, it also holds when the policy needs
// another level than the ability of the route.
func (p Principal) Allows(level, project, environment, resource string) bool {
	if project == "" && len(p.Layers) != 0 || project != "" && !p.covers(project, environment, resource) {
		return false
	}
	if p.scoped && !slices.ContainsFunc(p.abilities, func(a string) bool { return slices.Contains(includes[a], level) }) {
		return false
	}
	return p.Admin || holds(p.members, scopes.Location{Project: project, Environment: environment, Resource: resource}, []string{level})
}

func (p Principal) CanWriteTeam() bool {
	return len(p.Layers) == 0 && p.permitsAt("write", "", "", "")
}

func (p Principal) CanReadProject(project string) bool {
	return p.covers(project, "", "")
}

func (p Principal) CanWriteProject(project string) bool {
	return p.permitsAt("write", project, "", "") && p.CanReadProject(project)
}

func (p Principal) CanDeleteProject(project string) bool {
	return p.permitsAt("delete", project, "", "") && p.CanReadProject(project)
}

func (p Principal) CanReadEnvironment(project, environment string) bool {
	return environment != "" && p.covers(project, environment, "")
}

func (p Principal) CanWriteEnvironment(project, environment string) bool {
	return p.permitsAt("write", project, environment, "") && p.CanReadEnvironment(project, environment)
}

func (p Principal) CanDeleteEnvironment(project, environment string) bool {
	return p.permitsAt("delete", project, environment, "") && p.CanReadEnvironment(project, environment)
}

// CanReadResource checks visibility after the route ability check. It also
// applies to deploy and write routes that must first locate the resource.
func (p Principal) CanReadResource(project, environment, resource string) bool {
	return environment != "" && resource != "" && p.covers(project, environment, resource)
}

func (p Principal) CanWriteResource(project, environment, resource string) bool {
	return p.permitsAt("write", project, environment, resource) && p.CanReadResource(project, environment, resource)
}

// CanManageEnvironment checks the PHP policy on reads that require Write.
// Only scoped tokens constrain the owner's grants inside AccessResolver.
func (p Principal) CanManageEnvironment(project, environment, resource string) bool {
	if !p.CanReadResource(project, environment, resource) || (p.scoped && !p.permits("write")) {
		return false
	}
	loc := scopes.Location{Project: project, Environment: environment, Resource: resource}
	return p.Admin || holds(p.members, loc, []string{"write"})
}

func (p Principal) CanReadResourceSecrets(project, environment, resource string) bool {
	return p.HasAbility("read:sensitive") && p.holdsAt("read:sensitive", project, environment, resource) && p.CanReadResource(project, environment, resource)
}

// CanAccessServer checks only the server grant. The caller must filter
// servers by TeamID and apply the endpoint policy and ServerSensitive mask.
func (p Principal) CanAccessServer(uuid string) bool {
	return uuid != "" && (len(p.Layers) == 0 || slices.Contains(p.servers, uuid))
}

// CanUseTeamCredentials is the team-wide Write policy, independent of the
// route's ability. For example, an admin with an unscoped read token can
// see the credential choices for a resource they can view.
func (p Principal) CanUseTeamCredentials() bool {
	if len(p.Layers) != 0 || (p.scoped && !p.permits("write")) {
		return false
	}
	return p.Admin || holds(p.members, scopes.Location{}, []string{"write"})
}
