package projects

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"math/big"
	"net/http"
	"strings"
	"time"

	"app/internal/access"
	"github.com/jackc/pgx/v5/pgconn"
	"go.laravel.com/crypt"
)

// Writer is enabled only on the opt-in development routes.
type Writer struct {
	DB      *sql.DB
	Effects *access.Effects
	Cloud   bool
	Audit   *crypt.Encrypter
}

type mutation struct {
	Writer
	r       *http.Request
	p       access.Principal
	tx      *sql.Tx
	project summary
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

func (wr Writer) Project(w http.ResponseWriter, r *http.Request, p access.Principal) {
	wr.mutate(w, r, p, false)
}

func (wr Writer) Environment(w http.ResponseWriter, r *http.Request, p access.Principal) {
	wr.mutate(w, r, p, true)
}

func (wr Writer) mutate(w http.ResponseWriter, r *http.Request, p access.Principal, environment bool) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	respond := func(result outcome) {
		if result.status == 403 {
			wr.Effects.AuditPolicyDenied(r, wr.DB, wr.Cloud, &p)
		}
		w.WriteHeader(result.status)
		json.NewEncoder(w).Encode(result.body)
	}
	create := r.Method == http.MethodPost
	if create && !environment && !p.CanWriteTeam() {
		respond(forbidden)
		return
	}
	m := mutation{Writer: wr, r: r, p: p}
	if r.Method != http.MethodDelete {
		var ok bool
		m.fields, ok = validateFields(w, r, create, !create || !environment)
		if !ok {
			return
		}
	}
	ctx := r.Context()
	tx, err := wr.Effects.Writer.BeginTx(ctx, nil)
	if err != nil {
		writeResponse(w, nil, err)
		return
	}
	defer tx.Rollback()
	m.tx = tx
	result, err := m.run(ctx, environment)
	if err != nil {
		var pg *pgconn.PgError
		if environment && errors.As(err, &pg) && pg.Code == "23505" && strings.Contains(pg.ConstraintName, "name_project_id") {
			respond(duplicateEnvironment)
		} else {
			writeResponse(w, nil, errors.New("project operation failed"))
		}
		return
	}
	if result.status >= 400 {
		tx.Rollback()
		respond(result)
		return
	}
	err = tx.Commit()
	if m.changed {
		cacheCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if clearProjectCache(cacheCtx, wr.Effects, p) != nil {
			log.Print("cannot clear project search cache")
		}
	}
	if err != nil {
		respond(message(503, "Project update outcome unknown. Read the project before retrying."))
		return
	}
	respond(result)
}

func (m *mutation) run(ctx context.Context, environment bool) (outcome, error) {
	if !environment && m.r.Method == http.MethodPost {
		return m.createProject(ctx)
	}
	uuid := m.r.PathValue("uuid")
	if uuid == "" || uuid == "0" {
		if environment {
			return message(422, "Project UUID is required."), nil
		}
		return message(422, "UUID is required."), nil
	}
	id := m.r.PathValue("environment_name_or_uuid")
	if environment && m.r.Method != http.MethodPost && (id == "" || id == "0") {
		return message(422, "Environment name or UUID is required."), nil
	}
	if !visible(m.p, uuid, "") {
		return message(404, "Project not found."), nil
	}
	// Serialize environment changes and empty-project checks in the same order.
	var icon, storage *string
	err := m.tx.QueryRowContext(ctx, `SELECT id,uuid,name,description,icon_path,icon_storage_type FROM projects
        WHERE uuid=$1 AND team_id=$2 FOR UPDATE`, uuid, m.p.TeamID).Scan(&m.project.ID, &m.project.UUID, &m.project.Name, &m.project.Description, &icon, &storage)
	if errors.Is(err, sql.ErrNoRows) {
		return message(404, "Project not found."), nil
	}
	if err != nil {
		return outcome{}, err
	}
	if !environment {
		if !m.p.CanDeleteProject(uuid) {
			return forbidden, nil
		}
		return m.deleteProject(ctx, icon, storage)
	}
	if m.r.Method == http.MethodPost {
		if !m.p.CanWriteProject(uuid) {
			return forbidden, nil
		}
		return m.createEnvironment(ctx)
	}
	// UUID has precedence, even if a different environment has that name.
	var env summary
	err = m.tx.QueryRowContext(ctx, `SELECT id,uuid,name,description FROM environments
        WHERE project_id=$1 AND (uuid=$2 OR name=$2) ORDER BY (uuid=$2) DESC NULLS LAST,id LIMIT 1 FOR UPDATE`, m.project.ID, id).Scan(&env.ID, &env.UUID, &env.Name, &env.Description)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !visible(m.p, uuid, env.UUID)) {
		return message(404, "Environment not found."), nil
	}
	if err != nil {
		return outcome{}, err
	}
	if m.r.Method == http.MethodDelete {
		if !m.p.CanDeleteEnvironment(uuid, env.UUID) {
			return forbidden, nil
		}
		return m.deleteEnvironment(ctx, env)
	}
	if !m.p.CanWriteEnvironment(uuid, env.UUID) {
		return forbidden, nil
	}
	return m.updateEnvironment(ctx, env)
}

// Match new_public_id, which lowercases 24 random base62 characters.
func publicID() (string, error) {
	const letters = "abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyz0123456789"
	limit := big.NewInt(int64(len(letters)))
	var id [24]byte
	for i := range id {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		id[i] = letters[n.Int64()]
	}
	return string(id[:]), nil
}

func (m *mutation) createProject(ctx context.Context) (outcome, error) {
	id, err := publicID()
	if err != nil {
		return outcome{}, err
	}
	p := summary{UUID: id, Name: *m.fields["name"], Description: m.fields["description"]}
	err = m.tx.QueryRowContext(ctx, `INSERT INTO projects(uuid,team_id,name,description,created_at,updated_at)
        VALUES($1,$2,$3,$4,date_trunc('second',now() AT TIME ZONE 'UTC'),date_trunc('second',now() AT TIME ZONE 'UTC')) RETURNING id`, id, m.p.TeamID, p.Name, p.Description).Scan(&p.ID)
	if err != nil {
		return outcome{}, err
	}
	m.project = p
	changes := map[string]any{"name": change(nil, &p.Name), "description": change(nil, p.Description)}
	if err = m.modelAudit(ctx, "project", "created", p, []string{}, changes); err != nil {
		return outcome{}, err
	}
	if _, err = m.tx.ExecContext(ctx, `INSERT INTO project_settings(project_id,created_at,updated_at) VALUES($1,date_trunc('second',now() AT TIME ZONE 'UTC'),date_trunc('second',now() AT TIME ZONE 'UTC'))`, p.ID); err != nil {
		return outcome{}, err
	}
	if _, err = m.insertEnvironment(ctx, "production"); err != nil {
		return outcome{}, err
	}
	return outcome{201, map[string]string{"uuid": id}}, nil
}

func (m *mutation) insertEnvironment(ctx context.Context, name string) (summary, error) {
	uuid, err := publicID()
	if err != nil {
		return summary{}, err
	}
	env := summary{UUID: uuid, Name: name}
	err = m.tx.QueryRowContext(ctx, `INSERT INTO environments(project_id,uuid,name,created_at,updated_at)
        VALUES($1,$2,$3,date_trunc('second',now() AT TIME ZONE 'UTC'),date_trunc('second',now() AT TIME ZONE 'UTC')) RETURNING id`, m.project.ID, uuid, name).Scan(&env.ID)
	if err != nil {
		return summary{}, err
	}
	return env, m.modelAudit(ctx, "environment", "created", env, []string{}, map[string]any{"name": change(nil, &name)})
}

func (m *mutation) createEnvironment(ctx context.Context) (outcome, error) {
	env, err := m.insertEnvironment(ctx, environmentName(*m.fields["name"]))
	if err != nil {
		return outcome{}, err
	}
	return outcome{201, map[string]string{"uuid": env.UUID}}, m.environmentAudit(ctx, "created", env, nil)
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
		_, err := m.tx.ExecContext(ctx, `UPDATE environments SET name=$1,description=$2,updated_at=date_trunc('second',now() AT TIME ZONE 'UTC')
            WHERE id=$3 AND project_id=$4`, env.Name, env.Description, env.ID, m.project.ID)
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

func (m *mutation) deleteProject(ctx context.Context, icon, storage *string) (outcome, error) {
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
	if _, err = m.tx.ExecContext(ctx, "DELETE FROM projects WHERE id=$1 AND team_id=$2", m.project.ID, m.p.TeamID); err != nil {
		return outcome{}, err
	}
	changes := map[string]any{
		"name":              change(&m.project.Name, nil),
		"description":       change(m.project.Description, nil),
		"icon_path":         change(icon, nil),
		"icon_storage_type": change(storage, nil),
	}
	return message(200, "Project deleted."), m.modelAudit(ctx, "project", "deleted", m.project, []string{}, changes)
}

func change(old, next *string) map[string]*string {
	return map[string]*string{"old": auditValue(old), "new": auditValue(next)}
}

func (m *mutation) modelAudit(ctx context.Context, resource, action string, item summary, fields []string, changes map[string]any) error {
	m.changed = true
	return writeAudit(ctx, m.tx, m.p, m.r, m.Cloud, m.Audit, resource, action, item, map[string]any{"changed_fields": fields}, changes)
}

// The API records a second event for explicit environment requests. Its
// resource UUID is the project's, but the display name is the environment's.
func (m *mutation) environmentAudit(ctx context.Context, action string, env summary, fields []string) error {
	meta := map[string]any{"environment_name": auditText(env.Name), "environment_uuid": env.UUID}
	if fields != nil {
		meta["changed_fields"] = fields
	}
	return writeAudit(ctx, m.tx, m.p, m.r, m.Cloud, m.Audit, "project", "environment_"+action, summary{UUID: m.project.UUID, Name: env.Name}, meta, nil)
}
