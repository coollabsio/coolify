// Package sharedvariables has the owners of shared variables and the references to them.
package sharedvariables

import (
	"regexp"
	"slices"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/sqltext"
	"app/internal/webauth"
	"app/models"
)

var Scopes = []string{"team", "project", "environment", "server"}

// BuiltIn are the server variables that Coolify creates. Only the editor of the server shows them.
var BuiltIn = []string{"COOLIFY_SERVER_UUID", "COOLIFY_SERVER_NAME"}

// Owner is a team, project, environment or server with shared variables, in the current team.
type Owner struct {
	Scope      string
	ID         int64
	UUID, Name string
	Place      *places.Place // for a project or an environment
	Access     *webauth.Access
	Admin      bool
}

// FindOwner finds the owner in the route, or gives a 404.
func FindOwner(c *webauth.Context) (*Owner, error) {
	o := &Owner{Scope: "team", ID: c.Team.ID, Name: c.Team.Name, Admin: c.Team.Admin()}
	var err error
	if o.Access, err = c.AccessTo(c.Team.ID); err != nil {
		return nil, err
	}
	if uuid := c.Params["server_uuid"]; uuid != "" {
		o.Scope, o.UUID = "server", uuid
		server, err := models.FirstOwned[models.Server](c, c.Team.ID, "", "uuid=$2", uuid)
		if err != nil {
			return nil, err
		}
		if server == nil {
			return nil, webauth.Missing("Server")
		}
		o.ID, o.Name = server.ID, server.Name
		return o, nil
	}
	if c.Params["project_uuid"] == "" {
		return o, nil
	}
	if o.Place, err = places.Find(c, false); err != nil {
		return nil, err
	}
	o.Scope, o.ID, o.UUID, o.Name = "project", o.Place.Project.ID, o.Place.Project.UUID, o.Place.Project.Name
	if e := o.Place.Environment; e != nil {
		o.Scope, o.ID, o.UUID, o.Name = "environment", e.ID, e.UUID, e.Name
	}
	return o, nil
}

// Reads is viewSharedVariables.
func (o *Owner) Reads() bool {
	if o.Place != nil {
		return o.Place.Allows("read")
	}
	return o.Access.Allows("read", "", "", "")
}

func (o *Owner) Updates() bool {
	if o.Place != nil {
		return o.Place.Allows("write")
	}
	return o.Admin
}

// Allows is the policy of a variable of the owner.
func (o *Owner) Allows(level string) bool {
	if o.Place != nil {
		return o.Place.Allows(level)
	}
	return (level == "read" || o.Admin) && o.Access.Allows(level, "", "", "")
}

func (o *Owner) Params() []string {
	switch o.Scope {
	case "server":
		return []string{"server_uuid", o.UUID}
	case "team":
		return nil
	}
	return o.Place.Params()
}

func (o *Owner) Page() string {
	if o.Scope == "team" {
		return "shared-variables.team.index"
	}
	return "shared-variables." + o.Scope + ".show"
}

func (o *Owner) Canvas(c *webauth.Context) string {
	return c.Path("shared-variables."+o.Scope+".canvas", o.Params()...)
}

func (o *Owner) Variables(u *apiwrite.Unit) ([]*models.SharedEnvironmentVariable, error) {
	return models.List[models.SharedEnvironmentVariable](u.Ctx, "ctid", "type=$1 AND "+sqltext.Name(o.Scope)+"_id=$2", o.Scope, o.ID)
}

// Breadcrumbs are the switchers of a project or an environment, or nil.
func (o *Owner) Breadcrumbs(c *webauth.Context) (inertia.Props, error) {
	switch o.Scope {
	case "project":
		return places.BreadcrumbsTo(c, o.Place, "shared-variables.project.show")
	case "environment":
		return places.Breadcrumbs(c, o.Place)
	}
	return nil, nil
}

// references finds {{scope.KEY}} in a value, for each scope.
var references = func() map[string]*regexp.Regexp {
	out := map[string]*regexp.Regexp{}
	for _, scope := range Scopes {
		out[scope] = regexp.MustCompile(`\{\{[\s\v]*` + scope + `\.([^\n]+?)[\s\v]*\}\}`)
	}
	return out
}()

func ReferencedKeys(scope, value string) []string {
	var keys []string
	if !phpvalue.Filled(value) {
		return nil
	}
	for _, match := range references[scope].FindAllStringSubmatch(value, -1) {
		if !slices.Contains(keys, match[1]) {
			keys = append(keys, match[1])
		}
	}
	return keys
}
