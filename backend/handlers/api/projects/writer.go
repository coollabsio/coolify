package projects

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/api"
	"app/internal/apipage"
	"app/internal/apiwrite"
	"app/internal/database"
	"app/internal/sqltext"
)

// mutation is one change of a project or environment. The routes are enabled only on the opt-in development API.
type mutation struct {
	*api.Context
	tx      *sqltext.Tx
	project summary
	icon    *string
	storage *string
	fields  map[string]*string
	changed bool
}

type outcome struct {
	status int
	body   any
}

func message(status int, text string) outcome {
	return outcome{status, map[string]string{"message": text}}
}

var forbidden = outcome{403, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"}}
var duplicateEnvironment = message(409, "Environment with this name already exists.")

func Create(c *api.Context) {
	if !c.P.CanWriteTeam() {
		respond(c, forbidden)
		return
	}
	if fields, ok := validateFields(c.W, c.R, requiredName, true); ok {
		mutate(c, fields, false, (*mutation).createProject)
	}
}

func Delete(c *api.Context) {
	mutate(c, nil, false, func(m *mutation, ctx context.Context) (outcome, error) {
		uuid := c.R.PathValue("uuid")
		if uuid == "" || uuid == "0" {
			return message(422, "UUID is required."), nil
		}
		if refused, err := m.lockProject(ctx, uuid); err != nil || refused.status != 0 {
			return refused, err
		}
		if !m.P.CanDeleteProject(uuid) {
			return forbidden, nil
		}
		return m.deleteProject(ctx)
	})
}

func CreateEnvironment(c *api.Context) {
	fields, ok := validateFields(c.W, c.R, requiredName, false)
	if !ok {
		return
	}
	mutate(c, fields, true, func(m *mutation, ctx context.Context) (outcome, error) {
		uuid := c.R.PathValue("uuid")
		if uuid == "" || uuid == "0" {
			return message(422, "Project UUID is required."), nil
		}
		if refused, err := m.lockProject(ctx, uuid); err != nil || refused.status != 0 {
			return refused, err
		}
		if !m.P.CanWriteProject(uuid) {
			return forbidden, nil
		}
		return m.createEnvironment(ctx)
	})
}

func UpdateEnvironment(c *api.Context) {
	fields, ok := validateFields(c.W, c.R, optionalName, true)
	if !ok {
		return
	}
	mutate(c, fields, true, func(m *mutation, ctx context.Context) (outcome, error) {
		env, refused, err := m.lockEnvironment(ctx)
		if err != nil || refused.status != 0 {
			return refused, err
		}
		if !m.P.CanWriteEnvironment(m.project.UUID, env.UUID) {
			return forbidden, nil
		}
		return m.updateEnvironment(ctx, env)
	})
}

func DeleteEnvironment(c *api.Context) {
	mutate(c, nil, true, func(m *mutation, ctx context.Context) (outcome, error) {
		env, refused, err := m.lockEnvironment(ctx)
		if err != nil || refused.status != 0 {
			return refused, err
		}
		if !m.P.CanDeleteEnvironment(m.project.UUID, env.UUID) {
			return forbidden, nil
		}
		return m.deleteEnvironment(ctx, env)
	})
}

func respond(c *api.Context, result outcome) {
	if result.status == 403 {
		c.Effects.AuditPolicyDenied(c.R, c.DB, c.Cloud, &c.P)
	}
	apipage.Write(c.W, result.status, result.body)
}

// mutate runs a change in a transaction and answers the request.
func mutate(c *api.Context, fields map[string]*string, environment bool, run func(*mutation, context.Context) (outcome, error)) {
	ctx := c.R.Context()
	tx, err := c.Effects.Writer.BeginTx(ctx, nil)
	if err != nil {
		writeResponse(c.W, nil, err)
		return
	}
	defer tx.Rollback()
	m := &mutation{Context: c, tx: tx, fields: fields}
	result, err := run(m, ctx)
	if err != nil {
		if environment && database.Code(err) == "23505" && strings.Contains(database.Constraint(err), "name_project_id") {
			respond(c, duplicateEnvironment)
		} else {
			writeResponse(c.W, nil, errors.New("project operation failed"))
		}
		return
	}
	if result.status >= 400 {
		tx.Rollback()
		respond(c, result)
		return
	}
	err = tx.Commit()
	if m.changed {
		cacheCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if clearProjectCache(cacheCtx, c.Effects, c.P) != nil {
			log.Print("cannot clear project search cache")
		}
	}
	if err != nil {
		respond(c, message(503, "Project update outcome unknown. Read the project before retrying."))
		return
	}
	respond(c, result)
}

// lockProject loads the project of the route. The outcome has a status when the caller cannot see it.
func (m *mutation) lockProject(ctx context.Context, uuid string) (refused outcome, err error) {
	if !visible(m.P, uuid, "") {
		return message(404, "Project not found."), nil
	}
	// Serialize environment changes and empty-project checks in the same order.
	err = m.tx.QueryRowContext(ctx, `SELECT id,uuid,name,description,icon_path,icon_storage_type FROM projects
        WHERE uuid=$1 AND team_id=$2 FOR UPDATE`, uuid, m.P.TeamID).Scan(&m.project.ID, &m.project.UUID, &m.project.Name, &m.project.Description, &m.icon, &m.storage)
	if errors.Is(err, sql.ErrNoRows) {
		return message(404, "Project not found."), nil
	}
	return outcome{}, err
}

// lockEnvironment loads the project and the environment of the route. The outcome has a status when the caller cannot see them.
func (m *mutation) lockEnvironment(ctx context.Context) (env summary, refused outcome, err error) {
	uuid, id := m.R.PathValue("uuid"), m.R.PathValue("environment_name_or_uuid")
	if uuid == "" || uuid == "0" {
		return env, message(422, "Project UUID is required."), nil
	}
	if id == "" || id == "0" {
		return env, message(422, "Environment name or UUID is required."), nil
	}
	if refused, err = m.lockProject(ctx, uuid); err != nil || refused.status != 0 {
		return env, refused, err
	}
	// UUID has precedence, even if a different environment has that name.
	err = m.tx.QueryRowContext(ctx, `SELECT id,uuid,name,description FROM environments
        WHERE project_id=$1 AND (uuid=$2 OR name=$2) ORDER BY (uuid=$2) DESC NULLS LAST,id LIMIT 1 FOR UPDATE`, m.project.ID, id).Scan(&env.ID, &env.UUID, &env.Name, &env.Description)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !visible(m.P, uuid, env.UUID)) {
		return env, message(404, "Environment not found."), nil
	}
	return env, outcome{}, err
}

func (m *mutation) createProject(ctx context.Context) (outcome, error) {
	id, err := apiwrite.NewPublicID()
	if err != nil {
		return outcome{}, err
	}
	p := summary{UUID: id, Name: *m.fields["name"], Description: m.fields["description"]}
	err = m.tx.QueryRowContext(ctx, `INSERT INTO projects(uuid,team_id,name,description,created_at,updated_at)
        VALUES($1,$2,$3,$4,$5,$5) RETURNING id`, id, m.P.TeamID, p.Name, p.Description, stamp(m.Effects)).Scan(&p.ID)
	if err != nil {
		return outcome{}, err
	}
	m.project = p
	changes := map[string]any{"name": change(nil, &p.Name), "description": change(nil, p.Description)}
	if err = m.modelAudit(ctx, "project", "created", p, []string{}, changes); err != nil {
		return outcome{}, err
	}
	if _, err = m.tx.ExecContext(ctx, `INSERT INTO project_settings(project_id,created_at,updated_at) VALUES($1,$2,$2)`, p.ID, stamp(m.Effects)); err != nil {
		return outcome{}, err
	}
	if _, err = m.insertEnvironment(ctx, "production"); err != nil {
		return outcome{}, err
	}
	return outcome{201, map[string]string{"uuid": id}}, nil
}

func (m *mutation) insertEnvironment(ctx context.Context, name string) (summary, error) {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return summary{}, err
	}
	env := summary{UUID: uuid, Name: name}
	err = m.tx.QueryRowContext(ctx, `INSERT INTO environments(project_id,uuid,name,created_at,updated_at)
        VALUES($1,$2,$3,$4,$4) RETURNING id`, m.project.ID, uuid, name, stamp(m.Effects)).Scan(&env.ID)
	if err != nil {
		return summary{}, err
	}
	return env, m.modelAudit(ctx, "environment", "created", env, []string{}, map[string]any{"name": change(nil, &name)})
}

func (m *mutation) createEnvironment(ctx context.Context) (outcome, error) {
	name := environmentName(*m.fields["name"])
	if exists, err := m.environmentExists(ctx, name); err != nil || exists {
		return duplicateEnvironment, err
	}
	env, err := m.insertEnvironment(ctx, name)
	if err != nil {
		return outcome{}, err
	}
	return outcome{201, map[string]string{"uuid": env.UUID}}, m.environmentAudit(ctx, "created", env, nil)
}

func (m *mutation) environmentExists(ctx context.Context, name string) (bool, error) {
	var exists bool
	err := m.tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM environments WHERE project_id=$1 AND name=$2)", m.project.ID, name).Scan(&exists)
	return exists, err
}

func environmentName(name string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), "/", "-")
}

func (m *mutation) updateEnvironment(ctx context.Context, env summary) (outcome, error) {
	fields := []string{}
	changed := []string{}
	changes := map[string]any{}
	if name, ok := m.fields["name"]; ok {
		fields = append(fields, "name")
		next := environmentName(*name)
		if env.Name != next {
			if exists, err := m.environmentExists(ctx, next); err != nil || exists {
				return duplicateEnvironment, err
			}
			changed = append(changed, "name")
			changes["name"] = change(&env.Name, &next)
			env.Name = next
		}
	}
	if description, ok := m.fields["description"]; ok {
		fields = append(fields, "description")
		if !sameDescription(env.Description, description) {
			changed = append(changed, "description")
			changes["description"] = change(env.Description, description)
			env.Description = description
		}
	}
	if len(changed) > 0 {
		_, err := m.tx.ExecContext(ctx, `UPDATE environments SET name=$1,description=$2,updated_at=$5
            WHERE id=$3 AND project_id=$4`, env.Name, env.Description, env.ID, m.project.ID, stamp(m.Effects))
		if err != nil {
			return outcome{}, err
		}
		if err = m.modelAudit(ctx, "environment", "updated", env, changed, changes); err != nil {
			return outcome{}, err
		}
	}
	body := map[string]any{"uuid": env.UUID, "name": env.Name, "description": env.Description}
	return outcome{200, body}, m.environmentAudit(ctx, "updated", env, fields)
}

// Check all resources, including those hidden from the caller by scoped grants.
const inUse = `SELECT EXISTS (
    SELECT 1 FROM applications WHERE environment_id=$1 AND deleted_at IS NULL
    UNION ALL SELECT 1 FROM services WHERE environment_id=$1 AND deleted_at IS NULL
    UNION ALL SELECT 1 FROM standalone_postgresqls WHERE environment_id=$1 AND deleted_at IS NULL
    UNION ALL SELECT 1 FROM standalone_redis WHERE environment_id=$1 AND deleted_at IS NULL
    UNION ALL SELECT 1 FROM standalone_mongodbs WHERE environment_id=$1 AND deleted_at IS NULL
    UNION ALL SELECT 1 FROM standalone_mysqls WHERE environment_id=$1 AND deleted_at IS NULL
    UNION ALL SELECT 1 FROM standalone_mariadbs WHERE environment_id=$1 AND deleted_at IS NULL
    UNION ALL SELECT 1 FROM standalone_keydbs WHERE environment_id=$1 AND deleted_at IS NULL
    UNION ALL SELECT 1 FROM standalone_dragonflies WHERE environment_id=$1 AND deleted_at IS NULL
    UNION ALL SELECT 1 FROM standalone_clickhouses WHERE environment_id=$1 AND deleted_at IS NULL
    UNION ALL SELECT 1 FROM standalone_influxdbs WHERE environment_id=$1 AND deleted_at IS NULL
    UNION ALL SELECT 1 FROM standalone_sqlites WHERE environment_id=$1 AND deleted_at IS NULL
)`

func (m *mutation) removeEnvironment(ctx context.Context, env summary) (bool, error) {
	var busy bool
	if err := m.tx.QueryRowContext(ctx, inUse, env.ID).Scan(&busy); err != nil || busy {
		return busy, err
	}
	if _, err := m.tx.ExecContext(ctx, "DELETE FROM environments WHERE id=$1 AND project_id=$2", env.ID, m.project.ID); err != nil {
		return false, err
	}
	changes := map[string]any{"name": change(&env.Name, nil), "description": change(env.Description, nil)}
	return false, m.modelAudit(ctx, "environment", "deleted", env, []string{}, changes)
}

func (m *mutation) deleteEnvironment(ctx context.Context, env summary) (outcome, error) {
	busy, err := m.removeEnvironment(ctx, env)
	if err != nil {
		return outcome{}, err
	}
	if busy {
		return message(400, "Environment has resources, so it cannot be deleted."), nil
	}
	return message(200, "Environment deleted."), m.environmentAudit(ctx, "deleted", env, nil)
}

func (m *mutation) deleteProject(ctx context.Context) (outcome, error) {
	rows, err := m.tx.QueryContext(ctx, "SELECT id,uuid,name,description FROM environments WHERE project_id=$1 ORDER BY id FOR UPDATE", m.project.ID)
	if err != nil {
		return outcome{}, err
	}
	defer rows.Close()
	var envs []summary
	for rows.Next() {
		var e summary
		if err = rows.Scan(&e.ID, &e.UUID, &e.Name, &e.Description); err != nil {
			return outcome{}, err
		}
		envs = append(envs, e)
	}
	if err = rows.Err(); err != nil {
		return outcome{}, err
	}
	for _, env := range envs {
		busy, err := m.removeEnvironment(ctx, env)
		if err != nil {
			return outcome{}, err
		}
		if busy {
			return message(400, "Project has resources, so it cannot be deleted."), nil
		}
	}
	if _, err = m.tx.ExecContext(ctx, "DELETE FROM project_settings WHERE project_id=$1", m.project.ID); err != nil {
		return outcome{}, err
	}
	if _, err = m.tx.ExecContext(ctx, "DELETE FROM projects WHERE id=$1 AND team_id=$2", m.project.ID, m.P.TeamID); err != nil {
		return outcome{}, err
	}
	changes := map[string]any{
		"name":              change(&m.project.Name, nil),
		"description":       change(m.project.Description, nil),
		"icon_path":         change(m.icon, nil),
		"icon_storage_type": change(m.storage, nil),
	}
	return message(200, "Project deleted."), m.modelAudit(ctx, "project", "deleted", m.project, []string{}, changes)
}

func change(old, next *string) map[string]*string {
	return map[string]*string{"old": auditValue(old), "new": auditValue(next)}
}

func (m *mutation) modelAudit(ctx context.Context, resource, action string, item summary, fields []string, changes map[string]any) error {
	m.changed = true
	return writeAudit(ctx, m.Context, m.tx, m.P.ModelSource()+"."+resource+"."+action, resource, action, item, map[string]any{"changed_fields": fields}, changes)
}

// The API records a second event for explicit environment requests. MCP renames
// it, but not the events of the models. Its
// resource UUID is the project's, but the display name is the environment's.
func (m *mutation) environmentAudit(ctx context.Context, action string, env summary, fields []string) error {
	meta := map[string]any{"environment_name": apiwrite.StripURLCredentials(env.Name), "environment_uuid": env.UUID}
	if fields != nil {
		meta["changed_fields"] = fields
	}
	return writeAudit(ctx, m.Context, m.tx, access.AuditEvent(ctx, "api.project.environment_"+action), "project", "environment_"+action, summary{UUID: m.project.UUID, Name: env.Name}, meta, nil)
}
