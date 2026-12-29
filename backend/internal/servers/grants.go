package servers

import "app/internal/access"

// InGrants tells whether a principal can see a resource of a project.
func InGrants(actor *access.Principal, project, environment, uuid string) bool {
	return actor == nil || len(actor.Layers) == 0 || project != "" && inGrants(actor, project, environment, uuid)
}
