// Package webplace finds the application, database or service of a web page and checks what the user can do with it. It
// ports App\Http\Controllers\Web\Resource\ConfigurationResource and the resource policies for a browser session.
package webplace

import (
	"database/sql"
	"errors"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

// Place is a resource with its project and environment.
type Place struct {
	// Type is application, database or service.
	Type                 string
	Resource             *apiwrite.Record
	Team                 int64
	Project, Environment Parent
	// Access is the access of the user in the team of the resource, which can differ from the session team.
	Access *webauth.Access

	unit *apiwrite.Unit
	c    *webauth.Context
}

// Parent is a project or an environment.
type Parent struct {
	ID         int64
	UUID, Name string
}

var kinds = map[string][]string{"application": {"application"}, "service": {"service"}, "database": apiwrite.Databases}

// noModel is the 404 of a lookup in several models.
func noModel() error {
	return &webauth.Abort{Status: http.StatusNotFound, Message: `No query results for model [Illuminate\Database\Eloquent\Model].`}
}

// FromRoute is ConfigurationResource::fromRequest(): the project in the session team, its environment, and the resource
// in it. A record outside the grants of the user does not exist for the user.
func FromRoute(c *webauth.Context, u *apiwrite.Unit) (*Place, error) {
	p := &Place{unit: u, c: c}
	for _, kind := range []string{"application", "database", "service"} {
		if c.Params[kind+"_uuid"] != "" {
			p.Type = kind
			break
		}
	}
	if p.Type == "" {
		return nil, webauth.Missing("Application")
	}
	if c.Team == nil {
		return nil, webauth.Missing("Project")
	}
	p.Team = c.Team.ID
	var err error
	if p.Access, err = c.AccessTo(p.Team); err != nil {
		return nil, err
	}
	found, err := p.parent(&p.Project, "projects", "team_id", p.Team, c.Params["project_uuid"])
	if err != nil {
		return nil, err
	}
	if !found || !p.Access.OpensProject(p.Project.UUID) {
		return nil, webauth.Missing("Project")
	}
	if found, err = p.parent(&p.Environment, "environments", "project_id", p.Project.ID, c.Params["environment_uuid"]); err != nil {
		return nil, err
	}
	if !found || !p.Access.OpensEnvironment(p.Project.UUID, p.Environment.UUID) {
		return nil, webauth.Missing("Environment")
	}
	for _, kind := range kinds[p.Type] {
		if p.Resource, err = First(u, kind, "id", "environment_id=$1 AND uuid=$2", p.Environment.ID, c.Params[p.Type+"_uuid"]); err != nil {
			return nil, err
		}
		if p.Resource != nil && p.Allows("read") {
			return p, nil
		}
	}
	switch p.Type {
	case "application":
		return nil, webauth.Missing("Application")
	case "service":
		return nil, webauth.Missing("Service")
	}
	return nil, noModel()
}

func (p *Place) parent(into *Parent, table, column string, owner int64, uuid string) (bool, error) {
	err := p.unit.Tx.QueryRowContext(p.unit.Ctx, "SELECT id,uuid,name FROM "+table+" WHERE "+column+"=$1 AND uuid=$2", owner, uuid).
		Scan(&into.ID, &into.UUID, &into.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// FromUUID is ConfigurationResource::fromUuid(): the resource in any team of the user, so that a page keeps working after
// the user changed the team in another tab.
func FromUUID(c *webauth.Context, u *apiwrite.Unit, kind, uuid string) (*Place, error) {
	for _, model := range kinds[kind] {
		record, err := First(u, model, "id", "uuid=$1", uuid)
		if err != nil {
			return nil, err
		}
		if record == nil {
			continue
		}
		p, err := Of(c, u, kind, record)
		if err != nil {
			return nil, err
		}
		if p != nil {
			return p, nil
		}
	}
	return nil, noModel()
}

// Of is the place of a loaded resource. It is nil when the resource is in no team of the user or outside the grants.
func Of(c *webauth.Context, u *apiwrite.Unit, kind string, record *apiwrite.Record) (*Place, error) {
	p := &Place{Type: kind, Resource: record, unit: u, c: c}
	err := u.Tx.QueryRowContext(u.Ctx, `SELECT p.team_id,p.id,p.uuid,p.name,e.id,e.uuid,e.name FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1`,
		record.Raw("environment_id")).Scan(&p.Team, &p.Project.ID, &p.Project.UUID, &p.Project.Name, &p.Environment.ID, &p.Environment.UUID, &p.Environment.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if c.User.TeamByID(p.Team) == nil {
		return nil, nil
	}
	if p.Access, err = c.AccessTo(p.Team); err != nil {
		return nil, err
	}
	if !p.Allows("read") {
		return nil, nil
	}
	return p, nil
}

// First is $query->orderBy($order)->first(). Unlike Unit.Load, it takes no lock, so a page can use it.
func First(u *apiwrite.Unit, kind, order, where string, args ...any) (*apiwrite.Record, error) {
	records, err := u.List(kind, order, where, args...)
	if err != nil || len(records) == 0 {
		return nil, err
	}
	return records[0], nil
}

// Allows checks an access level (read, read:sensitive, deploy, write, delete) on the resource.
func (p *Place) Allows(level string) bool {
	// PHP DatabasePolicy lets a member read the instance database only with a team-wide read grant, and
	// change it only as an admin of the root team. It has no environment grant that grants that access.
	if p.Type == "database" && p.Resource.ID() == 0 {
		if level != "read" && (p.c == nil || p.c.User == nil || p.c.User.TeamByID(0) == nil || !p.c.User.TeamByID(0).Admin()) {
			return false
		}
		return p.Access.Allows(level, "", "", "")
	}
	return p.Access.Allows(level, p.Project.UUID, p.Environment.UUID, p.Resource.UUID())
}

var levels = map[string]string{
	"view": "read", "viewSensitive": "read:sensitive", "delete": "delete", "deploy": "deploy", "stop": "deploy",
	"update": "write", "manage": "write", "manageEnvironment": "write", "manageBackups": "write", "uploadBackup": "write",
}

// Authorize is $this->authorize($ability, $resource). Its error is the 403 with the message of the policy.
func (p *Place) Authorize(ability string) error {
	level := levels[ability]
	if level == "" {
		panic("webplace: unknown ability " + ability)
	}
	if ability == "update" {
		reason, err := p.Managed()
		if err != nil {
			return err
		}
		if reason != "" {
			return denied(reason)
		}
	}
	if p.Allows(level) {
		return nil
	}
	if p.Type != "service" {
		switch ability {
		case "update":
			return denied("You need at least admin or owner permissions to update this " + p.Type + ".")
		case "uploadBackup":
			return denied("You need at least admin or owner permissions to upload backups for this " + p.Type + ".")
		}
	}
	return webauth.Forbidden
}

func denied(message string) error { return webauth.Translated(apiwrite.Denied(message)) }

// Can is $user->can($ability, $resource).
func (p *Place) Can(ability string) (bool, error) {
	err := p.Authorize(ability)
	var abort *webauth.Abort
	if errors.As(err, &abort) {
		return false, nil
	}
	return err == nil, err
}

// Managed is ManagedResources::denyReason(), or "" for a resource that no coolify.json manages.
func (p *Place) Managed() (string, error) {
	if p.Resource.Raw("config_key") == nil {
		return "", nil
	}
	link, err := models.First[models.EnvironmentConfigLink](p.unit.Ctx, "id", "environment_id=$1", p.Environment.ID)
	if err != nil || link == nil || link.SuspendedAt != nil {
		return "", err
	}
	canRead := p.Access.Allows("read", p.Project.UUID, p.Environment.UUID, "")
	return apiwrite.ManagedReason(canRead, link.Mode, link.FilePath, phpvalue.OrEmpty(link.Branch)), nil
}

// Parameters are the route parameters of the pages of the resource, for Context.Path.
func (p *Place) Parameters(more ...string) []string {
	return append([]string{"project_uuid", p.Project.UUID, "environment_uuid", p.Environment.UUID, p.Type + "_uuid", p.Resource.UUID()}, more...)
}

// Unit is the transaction that loaded the resource.
func (p *Place) Unit() *apiwrite.Unit { return p.unit }

// Context is the request.
func (p *Place) Context() *webauth.Context { return p.c }
