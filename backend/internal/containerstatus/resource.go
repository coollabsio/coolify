package containerstatus

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"app/internal/handoff"
	"app/internal/serverstate"
)

// Resource is an application, a preview, a part of a service or a standalone database.
type Resource struct {
	Model string // The class below App\Models.
	Table string
	ID    int64
	UUID  string
	Name  string

	rawStatus    string
	restarts     int64
	maxRestarts  int64
	limitReached bool
	lastRestart  sql.NullTime
	present      bool // container_present of an application
	compose      string
	public       bool

	application int64 // of a preview or of a database in a Compose application
	pullRequest int64
	primary     bool     // The application has its main destination on this server.
	additional  []string // The stored status of an application on each additional server.
	merged      bool     // complexCheck ran, see status.
}

// Service is a service with its parts.
type Service struct {
	ID           int64
	UUID         string
	compose      string
	Applications []*Resource
	Databases    []*Resource
}

func (r *Resource) ref() handoff.ModelRef { return handoff.Model(r.Model, r.ID) }

// hasHealth tells whether the model adds the health to its status.
func (r *Resource) hasHealth() bool {
	return r.Model == "Application" || strings.HasPrefix(r.Model, "Standalone")
}

// status is $resource->status.
func (r *Resource) status() string {
	switch {
	case len(r.additional) > 0:
		return r.statusOfServers()
	case r.hasHealth():
		return withHealth(r.rawStatus)
	}
	return r.rawStatus
}

// statusOfServers joins the status on the main server with the status on the additional servers. In PHP,
// ComplexStatusCheck adds the main server to the additional ones, without a status. From then on, the state is always
// degraded.
func (r *Resource) statusOfServers() string {
	mainState, mainHealth := cutStatus(r.rawStatus)
	state, health := mainState, mainHealth
	for _, status := range r.additional {
		otherState, otherHealth := cutStatus(status)
		if otherState != mainState {
			state = "degraded"
		}
		if strings.Contains(status, ":") && otherHealth != mainHealth {
			health = "unhealthy"
		}
	}
	if r.merged {
		state = "degraded"
	}
	return state + ":" + health
}

func cutStatus(status string) (state, health string) {
	state, health, found := strings.Cut(status, ":")
	if !found {
		health = status
	}
	return state, health
}

func withHealth(status string) string {
	state, health := status, "unhealthy"
	if before, after, found := strings.Cut(status, "("); found {
		after, _, _ = strings.Cut(after, ")")
		state, health = strings.TrimSpace(before), strings.TrimSpace(after)
	} else if before, after, found := strings.Cut(status, ":"); found {
		state, health = strings.TrimSpace(before), strings.TrimSpace(after)
	}
	return state + ":" + health
}

func (r *Resource) exited() bool { return strings.HasPrefix(r.status(), "exited") }

func (r *Resource) stoppedAfterRestartLimit() bool {
	return r.exited() && r.limitReached
}

var databases = []struct{ model, table string }{
	{"StandalonePostgresql", "standalone_postgresqls"}, {"StandaloneRedis", "standalone_redis"}, {"StandaloneMongodb", "standalone_mongodbs"},
	{"StandaloneMysql", "standalone_mysqls"}, {"StandaloneMariadb", "standalone_mariadbs"}, {"StandaloneKeydb", "standalone_keydbs"},
	{"StandaloneDragonfly", "standalone_dragonflies"}, {"StandaloneClickhouse", "standalone_clickhouses"},
	{"StandaloneInfluxdb", "standalone_influxdbs"}, {"StandaloneSqlite", "standalone_sqlites"},
}

// onServer matches the rows whose destination is on the server $1.
const onServer = `((r.destination_type = 'App\Models\StandaloneDocker' AND r.destination_id IN (SELECT id FROM standalone_dockers WHERE server_id = $1))
	OR (r.destination_type = 'App\Models\SwarmDocker' AND r.destination_id IN (SELECT id FROM swarm_dockers WHERE server_id = $1)))`

const restartColumns = `r.restart_count, r.max_restart_count, r.restart_limit_reached, r.last_restart_at`

// scanner is one row.
type scanner interface{ Scan(...any) error }

func query(ctx context.Context, db *sql.DB, statement string, args []any, scan func(scanner) error) error {
	rows, err := db.QueryContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// applications are the applications with a main or an additional destination on the server.
func loadApplications(ctx context.Context, db *sql.DB, where string, id int64) (list []*Resource, err error) {
	err = query(ctx, db, `SELECT r.id, r.uuid, r.name, coalesce(r.status, ''), `+restartColumns+`, coalesce(r.container_present, false), coalesce(r.docker_compose_raw, ''), `+onServer+`,
			(SELECT coalesce(json_agg(coalesce(a.status, '')), '[]') FROM additional_destinations a JOIN servers x ON x.id = a.server_id AND x.deleted_at IS NULL WHERE a.application_id = r.id)
		FROM applications r WHERE r.deleted_at IS NULL AND `+where+` ORDER BY r.id`, []any{id}, func(rows scanner) error {
		r := &Resource{Model: "Application", Table: "applications"}
		var max sql.NullInt64
		var additional []byte
		if err := rows.Scan(&r.ID, &r.UUID, &r.Name, &r.rawStatus, &r.restarts, &max, &r.limitReached, &r.lastRestart, &r.present, &r.compose, &r.primary, &additional); err != nil {
			return err
		}
		if err := json.Unmarshal(additional, &r.additional); err != nil {
			return err
		}
		r.maxRestarts = max.Int64
		list = append(list, r)
		return nil
	})
	return list, err
}

// serverResources are the resources with containers on one server.
type serverResources struct {
	applications []*Resource
	previews     []*Resource
	databases    []*Resource
	services     []*Service
}

func (s *serverResources) application(id int64) *Resource {
	return find(s.applications, func(r *Resource) bool { return r.ID == id })
}

func (s *serverResources) preview(application int64, pullRequest string) *Resource {
	return find(s.previews, func(r *Resource) bool {
		return r.application == application && fmt.Sprint(r.pullRequest) == pullRequest
	})
}

func (s *serverResources) database(uuid string) *Resource {
	return find(s.databases, func(r *Resource) bool { return r.UUID == uuid })
}

func find(list []*Resource, match func(*Resource) bool) *Resource {
	if i := slices.IndexFunc(list, match); i >= 0 {
		return list[i]
	}
	return nil
}

func load(ctx context.Context, db *sql.DB, server int64) (*serverResources, error) {
	s := &serverResources{}
	var err error
	if s.applications, err = loadApplications(ctx, db, `(`+onServer+` OR r.id IN (SELECT application_id FROM additional_destinations WHERE server_id = $1))`, server); err != nil {
		return nil, err
	}
	err = query(ctx, db, `SELECT p.id, coalesce(p.status, ''), p.application_id, p.pull_request_id, `+strings.ReplaceAll(restartColumns, "r.", "p.")+`
		FROM application_previews p JOIN applications r ON r.id = p.application_id WHERE p.deleted_at IS NULL AND r.deleted_at IS NULL AND `+onServer+` ORDER BY p.id`,
		[]any{server}, func(rows scanner) error {
			r := &Resource{Model: "ApplicationPreview", Table: "application_previews"}
			var max sql.NullInt64
			err := rows.Scan(&r.ID, &r.rawStatus, &r.application, &r.pullRequest, &r.restarts, &max, &r.limitReached, &r.lastRestart)
			r.maxRestarts = max.Int64
			s.previews = append(s.previews, r)
			return err
		})
	if err != nil {
		return nil, err
	}
	for _, kind := range databases {
		err := query(ctx, db, `SELECT r.id, r.uuid, r.name, coalesce(r.status, ''), r.restart_count, r.last_restart_at, r.is_public FROM `+kind.table+` r WHERE r.deleted_at IS NULL AND `+onServer+` ORDER BY r.id`,
			[]any{server}, func(rows scanner) error {
				r := &Resource{Model: kind.model, Table: kind.table}
				var restarts sql.NullInt64
				if err := rows.Scan(&r.ID, &r.UUID, &r.Name, &r.rawStatus, &restarts, &r.lastRestart, &r.public); err != nil {
					return err
				}
				r.restarts = restarts.Int64
				// Row 0 is the database of Coolify itself.
				if r.Model != "StandalonePostgresql" || r.ID != 0 {
					s.databases = append(s.databases, r)
				}
				return nil
			})
		if err != nil {
			return nil, err
		}
	}
	return s, s.loadServices(ctx, db, server)
}

func (s *serverResources) loadServices(ctx context.Context, db *sql.DB, server int64) error {
	byID := map[int64]*Service{}
	err := query(ctx, db, `SELECT id, uuid, coalesce(docker_compose_raw, '') FROM services WHERE deleted_at IS NULL AND server_id = $1 ORDER BY id`, []any{server}, func(rows scanner) error {
		service := &Service{}
		if err := rows.Scan(&service.ID, &service.UUID, &service.compose); err != nil {
			return err
		}
		byID[service.ID] = service
		s.services = append(s.services, service)
		return nil
	})
	if err != nil {
		return err
	}
	const on = ` WHERE r.deleted_at IS NULL AND r.service_id IN (SELECT id FROM services WHERE deleted_at IS NULL AND server_id = $1) ORDER BY r.id`
	err = query(ctx, db, `SELECT r.service_id, r.id, r.uuid, r.name, coalesce(r.status, ''), `+restartColumns+` FROM service_applications r`+on, []any{server}, func(rows scanner) error {
		r := &Resource{Model: "ServiceApplication", Table: "service_applications"}
		var service int64
		var max sql.NullInt64
		if err := rows.Scan(&service, &r.ID, &r.UUID, &r.Name, &r.rawStatus, &r.restarts, &max, &r.limitReached, &r.lastRestart); err != nil {
			return err
		}
		r.maxRestarts = max.Int64
		byID[service].Applications = append(byID[service].Applications, r)
		return nil
	})
	if err != nil {
		return err
	}
	return query(ctx, db, `SELECT r.service_id, r.id, r.uuid, r.name, coalesce(r.status, ''), r.is_public FROM service_databases r`+on, []any{server}, func(rows scanner) error {
		r := &Resource{Model: "ServiceDatabase", Table: "service_databases"}
		var service int64
		if err := rows.Scan(&service, &r.ID, &r.UUID, &r.Name, &r.rawStatus, &r.public); err != nil {
			return err
		}
		byID[service].Databases = append(byID[service].Databases, r)
		return nil
	})
}

// changes are the columns of one save.
type changes struct {
	status       *string
	present      *bool
	limitReached *bool
	restarts     *int64 // It also writes last_restart_at and last_restart_type.
	seen         bool   // last_online_at = now()
}

func to[T any](value T) *T { return &value }

// save is $resource->update(). Only a change is written. A new status also writes last_online_at.
func (r *Resource) save(ctx context.Context, env *serverstate.Env, c changes) error {
	now := env.Now().UTC().Format(time.DateTime)
	sets, args := []string{"updated_at = $2"}, []any{r.ID, now}
	set := func(column string, value any) {
		args = append(args, value)
		sets = append(sets, fmt.Sprintf("%s = $%d", column, len(args)))
	}
	if c.status != nil {
		status := *c.status
		if r.hasHealth() {
			status = withHealth(status)
		}
		if status != r.rawStatus {
			r.rawStatus = status
			c.seen = true
			set("status", status)
		}
	}
	if c.seen {
		set("last_online_at", now)
	}
	if c.present != nil && *c.present != r.present {
		r.present = *c.present
		set("container_present", r.present)
	}
	if c.limitReached != nil && *c.limitReached != r.limitReached {
		r.limitReached = *c.limitReached
		set("restart_limit_reached", r.limitReached)
	}
	if c.restarts != nil {
		r.restarts = *c.restarts
		set("restart_count", r.restarts)
		if r.lastRestart = (sql.NullTime{}); r.restarts > 0 {
			r.lastRestart = sql.NullTime{Time: env.Now(), Valid: true}
			set("last_restart_at", now)
			set("last_restart_type", "crash")
		} else {
			set("last_restart_at", nil)
			set("last_restart_type", nil)
		}
	}
	if len(sets) == 1 {
		return nil
	}
	_, err := env.DB.ExecContext(ctx, "UPDATE "+r.Table+" SET "+strings.Join(sets, ", ")+" WHERE id = $1", args...)
	return err
}

// trackRestarts is trackRestartCount() without the claim: it saves a higher count.
func (r *Resource) trackRestarts(ctx context.Context, env *serverstate.Env, observed int64) (limit bool, err error) {
	if observed > r.restarts {
		err = r.save(ctx, env, changes{restarts: &observed})
	}
	return r.maxRestarts > 0 && observed >= r.maxRestarts, err
}

// claimRestartLimit reports true only for the run that sets the mark.
func (r *Resource) claimRestartLimit(ctx context.Context, env *serverstate.Env) (bool, error) {
	result, err := env.DB.ExecContext(ctx, "UPDATE "+r.Table+" SET restart_limit_reached = true, updated_at = $2 WHERE id = $1 AND restart_limit_reached = false", r.ID, env.Now().UTC().Format(time.DateTime))
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if n == 1 {
		r.limitReached = true
	}
	return n == 1, err
}

// refresh reads the state of an application again.
func (r *Resource) refresh(ctx context.Context, env *serverstate.Env) error {
	return env.DB.QueryRowContext(ctx, `SELECT coalesce(status, ''), restart_count, restart_limit_reached, last_restart_at, coalesce(container_present, false) FROM applications WHERE id = $1`, r.ID).
		Scan(&r.rawStatus, &r.restarts, &r.limitReached, &r.lastRestart, &r.present)
}

// team is the team of the project of the resource, or nil.
func (r *Resource) team(ctx context.Context, env *serverstate.Env) (*int64, error) {
	from := map[string]string{
		"Application":        `applications r JOIN environments e ON e.id = r.environment_id`,
		"ApplicationPreview": `application_previews r JOIN applications a ON a.id = r.application_id JOIN environments e ON e.id = a.environment_id`,
		"ServiceApplication": `service_applications r JOIN services a ON a.id = r.service_id JOIN environments e ON e.id = a.environment_id`,
	}[r.Model]
	var team int64
	err := env.DB.QueryRowContext(ctx, `SELECT p.team_id FROM `+from+` JOIN projects p ON p.id = e.project_id WHERE r.id = $1`, r.ID).Scan(&team)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &team, err
}
