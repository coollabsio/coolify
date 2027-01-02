package webauth

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"

	"app/internal/sqltext"
)

// canUpdateResource is App\Http\Middleware\CanUpdateResource for the pages of a project, an environment or a server.
// It uses the access in the team of the record.
func (c *Context) canUpdateResource() error {
	missing := &Abort{Status: http.StatusNotFound, Message: "Resource not found."}
	denied := &Abort{Status: http.StatusForbidden, Message: "You do not have permission to update this resource."}
	var team int64
	var project, environment string
	query, uuid := sqltext.SQL(`SELECT p.team_id,p.uuid,'' FROM projects p WHERE p.uuid=$1`), c.Params["project_uuid"]
	server := c.Params["server_uuid"] != ""
	switch {
	case server:
		query, uuid = `SELECT team_id,'','' FROM servers WHERE uuid=$1 AND deleted_at IS NULL`, c.Params["server_uuid"]
	case c.Params["environment_uuid"] != "":
		query, uuid = `SELECT p.team_id,p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.uuid=$1`, c.Params["environment_uuid"]
	}
	err := c.App.DB.QueryRowContext(c, query, uuid).Scan(&team, &project, &environment)
	if errors.Is(err, sql.ErrNoRows) && !server && c.Params["environment_uuid"] != "" {
		// Without the environment, PHP takes the next record of the route.
		err = c.App.DB.QueryRowContext(c, `SELECT p.team_id,p.uuid,'' FROM projects p WHERE p.uuid=$1`, c.Params["project_uuid"]).Scan(&team, &project, &environment)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return missing
	}
	if err != nil {
		return err
	}
	if server {
		switch membership := c.User.TeamByID(team); {
		case membership == nil:
			return missing
		case !membership.Admin():
			return denied
		}
		return nil
	}
	access, err := c.AccessTo(team)
	if err != nil {
		return err
	}
	if opens := access.OpensProject(project); !opens || environment != "" && !access.OpensEnvironment(project, environment) {
		return missing
	}
	if !access.Allows("write", project, environment, "") {
		return denied
	}
	return nil
}

// canCreateResources is App\Http\Middleware\CanCreateResources. An environment outside the current team passes: the
// page answers it.
func (c *Context) canCreateResources() error {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return err
	}
	project, environment := "", c.Params["environment_uuid"]
	if environment != "" {
		err := c.App.DB.QueryRowContext(c, `SELECT p.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.uuid=$1 AND p.uuid=$2 AND p.team_id=$3`,
			environment, c.Params["project_uuid"], c.Team.ID).Scan(&project)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !access.OpensEnvironment(project, environment) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	if !access.Allows("write", project, environment, "") {
		return &Abort{Status: http.StatusForbidden, Message: "You do not have permission to create resources."}
	}
	return nil
}

// updatesResource tells whether canUpdateResource knows the record in the URI.
func (r *Route) updatesResource() bool {
	return !slices.ContainsFunc([]string{"{application_uuid}", "{database_uuid}", "{service_uuid}", "{stack_service_uuid}"},
		func(parameter string) bool { return strings.Contains(r.URI, parameter) })
}
