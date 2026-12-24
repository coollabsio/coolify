package containerstatus

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/defaultredirect"
	"app/internal/handoff"
	"app/internal/sentinelreport"
	"app/internal/serverstate"
)

// Report is the list of containers that Sentinel sent.
type Report struct {
	containers []Container
	complete   bool // The list has all containers of the server.
}

// NewReport reads the data of PushServerUpdateJob.
func NewReport(data *apiwrite.Map) Report {
	return Report{containersOf(data.Get("containers")), sentinelreport.Complete(data)}
}

// ProxyMissing tells whether the proxy should run, and the report has no running one.
func (r Report) ProxyMissing(ctx context.Context, env *serverstate.Env, server *serverstate.Server) (bool, error) {
	if server.IsBuild() || !r.complete || !server.ProxyShouldRun() || r.hasProxy() {
		return false, nil
	}
	changing, err := env.ProxyTransition(ctx, server)
	return !changing, err
}

func (r Report) hasProxy() bool {
	return slices.ContainsFunc(r.containers, func(c Container) bool {
		l := labelsOf(c.Get("labels"))
		return c.Get("name") == "coolify-proxy" && strings.Contains(c.status(), "running") && l.Has("coolify.managed") && !l.oneOff() && !l.isOf("application") && !l.isOf("service")
	})
}

// status is the status of a container in a report.
func (c Container) status() string {
	state, health := "exited", "unknown"
	if c.Get("state") != nil {
		state = apiwrite.String(c.Get("state"))
	}
	if c.Get("health_status") != nil {
		health = apiwrite.String(c.Get("health_status"))
	}
	if state == "exited" {
		return state
	}
	return state + ":" + health
}

// running finds a running container by its name.
func (r Report) running(name string) (Container, bool) {
	i := slices.IndexFunc(r.containers, func(c Container) bool { return c.Get("name") == name && c.Get("state") == "running" })
	if i < 0 {
		return Container{}, false
	}
	return r.containers[i], true
}

// observed are the containers of one resource.
type observed struct {
	*Resource
	compose  string
	statuses containerStatuses
	restarts int64 // The highest restart count. -1 when no container has one.
}

func (o *observed) add(service, status string, restarts any) {
	if service == "" || service == "0" {
		return
	}
	o.statuses.put(service, status)
	if isNumeric(restarts) {
		o.restarts = max(o.restarts, apiwrite.Int(restarts))
	}
}

// group keeps the resources in the order of their first container.
type group struct{ list []*observed }

func (g *group) of(r *Resource, compose string) *observed {
	for _, o := range g.list {
		if o.Resource == r {
			return o
		}
	}
	o := &observed{Resource: r, compose: compose, restarts: -1}
	g.list = append(g.list, o)
	return o
}

// Apply saves the status of each resource on the server and starts the jobs that follow from it. It is the part of
// PushServerUpdateJob after the disk usage. A missing proxy is not its concern, see ProxyMissing.
func (r Report) Apply(ctx context.Context, env *serverstate.Env, server *serverstate.Server) error {
	if len(r.containers) == 0 && !r.complete {
		return nil
	}
	s, err := load(ctx, env.DB, server.ID)
	if err != nil {
		return err
	}
	var own []*Resource // The applications without additional servers.
	for _, app := range s.applications {
		if len(app.additional) == 0 {
			own = append(own, app)
		}
	}
	serviceApps, serviceDatabases := s.parts()
	before := upResources(own, s.previews, s.databases, serviceApps, serviceDatabases)

	var apps, previews, parts group
	found := map[*Resource]bool{}
	checked := map[*Resource]bool{}
	var logDrain *Container
	for _, c := range r.containers {
		l, status := labelsOf(c.Get("labels")), c.status()
		if !l.Has("coolify.managed") || l.oneOff() {
			continue
		}
		if c.Get("name") == "coolify-log-drain" && strings.Contains(status, "running") {
			logDrain = &c
		}
		service := l.text("com.docker.compose.service")
		switch {
		case l.isOf("application"):
			app := l.application(s.applications)
			if app == nil {
				continue
			}
			if pull := l.pullRequest(); pull != "0" {
				if preview := s.preview(app.ID, pull); preview != nil {
					found[preview] = true
					if preview.status() != status {
						if err := preview.save(ctx, env, changes{status: &status}); err != nil {
							return err
						}
					}
					previews.of(preview, "").add("container", status, c.Get("restart_count"))
				}
				continue
			}
			// An additional server reports only its own replica, see complexCheck.
			if !app.primary {
				continue
			}
			if err := app.save(ctx, env, changes{present: to(true)}); err != nil {
				return err
			}
			found[app] = true
			apps.of(app, app.compose).add(l.serviceKey(service), status, c.Get("restart_count"))
		case l.isOf("service"):
			owner, part := l.part(s.services)
			if part != nil {
				found[part] = true
				parts.of(part, owner.compose).add(service, status, c.Get("restart_count"))
			}
		case c.Get("name") == "coolify-proxy" && strings.Contains(status, "running"):
		case l.text("coolify.type") == "service" && strings.Contains(status, "running"):
		default:
			if database := s.database(service); database != nil && activeOrTransient(status) {
				found[database] = true
				if err := r.database(ctx, env, server, database, status, c.Get("restart_count"), checked); err != nil {
					return err
				}
			}
		}
	}
	checkedEvent := func() error {
		return env.Push(ctx, `App\Events\ServiceChecked`, handoff.Args{"teamId": server.TeamID})
	}
	if !r.complete {
		return checkedEvent()
	}
	if err := r.proxy(ctx, env, server); err != nil {
		return err
	}
	if err := s.missing(ctx, env, own, found); err != nil {
		return err
	}
	if err := syncApplicationDatabases(ctx, env, own, &apps); err != nil {
		return err
	}
	for _, app := range s.applications {
		if len(app.additional) > 0 {
			if err := complexCheck(ctx, env, app); err != nil {
				return err
			}
		}
	}
	for _, preview := range previews.list {
		if preview.restarts >= 0 {
			if _, err := preview.checkRestartLimit(ctx, env, preview.restarts); err != nil {
				return err
			}
		}
	}
	for _, app := range apps.list {
		if err := app.applicationFromReport(ctx, env); err != nil {
			return err
		}
	}
	for _, part := range parts.list {
		if part.Model == "ServiceApplication" {
			if stopped, err := part.checkRestartLimit(ctx, env, max(part.restarts, 0)); err != nil {
				return err
			} else if stopped {
				continue
			}
		}
		if status := part.statuses.aggregate(part.compose); status != part.status() {
			if err := part.save(ctx, env, changes{status: &status}); err != nil {
				return err
			}
		}
	}
	if err := before.notifyStopped(ctx, env); err != nil {
		return err
	}
	if server.FluentBitLogDrain() {
		start := logDrain == nil
		if !start {
			if start, err = ClaimLogDrainRefresh(ctx, env, server.UUID, logDrain.Get("labels")); err != nil {
				return err
			}
		}
		if start {
			if err := env.Push(ctx, `App\Actions\Server\StartLogDrain`, handoff.Args{"server": handoff.Model("Server", server.ID)}); err != nil {
				return err
			}
		}
	}
	return checkedEvent()
}

// pullRequest is "0" for a container that is not of a preview.
func (l labels) pullRequest() string {
	if !l.Has("coolify.pullRequestId") {
		return "0"
	}
	return l.text("coolify.pullRequestId")
}

func activeOrTransient(status string) bool {
	return slices.ContainsFunc([]string{"running", "restarting", "starting", "created", "paused"}, func(state string) bool { return strings.Contains(status, state) })
}

func (o *observed) applicationFromReport(ctx context.Context, env *serverstate.Env) error {
	if o.restarts >= 0 {
		limit, err := o.trackRestarts(ctx, env, o.restarts)
		if err != nil {
			return err
		}
		if limit {
			if err := o.stopAtRestartLimit(ctx, env, &o.statuses); err != nil {
				return err
			}
		}
	}
	if o.stoppedAfterRestartLimit() && o.statuses.allExited() {
		return o.save(ctx, env, changes{status: to("exited")})
	}
	if status := o.statuses.aggregate(o.compose); status != o.status() {
		return o.save(ctx, env, changes{status: &status})
	}
	return nil
}

// database is updateDatabaseStatus(). The proxy of a database is checked once in a report.
func (r Report) database(ctx context.Context, env *serverstate.Env, server *serverstate.Server, database *Resource, status string, restarts any, checked map[*Resource]bool) error {
	if database.status() != status {
		if err := database.save(ctx, env, changes{status: &status}); err != nil {
			return err
		}
	}
	if isNumeric(restarts) && apiwrite.Float(restarts) > float64(database.restarts) {
		if err := database.save(ctx, env, changes{restarts: to(apiwrite.Int(restarts))}); err != nil {
			return err
		}
	}
	if !r.complete || !strings.Contains(status, "running") || checked[database] {
		return nil
	}
	checked[database] = true
	proxy, running := r.running(database.UUID + "-proxy")
	if !database.public {
		if running {
			return databaseProxy(ctx, env, "StopDatabaseProxy", database)
		}
		return nil
	}
	if !running {
		if err := databaseProxy(ctx, env, "StartDatabaseProxy", database); err != nil {
			return err
		}
		return env.Notify(ctx, server.TeamID, `Container\ContainerRestarted`, handoff.Args{
			"name": "TCP Proxy for " + database.Name, "server": handoff.Model("Server", server.ID), "url": nil, "restartedResource": database.ref(),
		})
	}
	outdated, err := claimProxyRefresh(ctx, env, database.UUID, labelsOf(proxy.Get("labels")))
	if err != nil || !outdated {
		return err
	}
	return databaseProxy(ctx, env, "StartDatabaseProxy", database)
}

// proxy is updateProxyStatus() for a proxy that runs.
func (r Report) proxy(ctx context.Context, env *serverstate.Env, server *serverstate.Server) error {
	if !server.ProxyShouldRun() || !r.hasProxy() {
		return nil
	}
	if changing, err := env.ProxyTransition(ctx, server); err != nil || changing {
		return err
	}
	if server.Proxy.Get("status") != "running" {
		if err := env.Save(ctx, env.DB, server, nil, apiwrite.M("status", "running")); err != nil {
			return err
		}
	}
	return RefreshDefaultRedirect(ctx, env, server)
}

// RefreshDefaultRedirect starts the job that writes the catch-all file of the proxy when the server has an older one.
func RefreshDefaultRedirect(ctx context.Context, env *serverstate.Env, server *serverstate.Server) error {
	hash, err := defaultredirect.ClaimRefresh(ctx, env, server)
	if err != nil || hash == "" {
		return err
	}
	return env.Push(ctx, `App\Jobs\RefreshDefaultRedirectJob`, handoff.Args{"server": handoff.Model("Server", server.ID), "claimedHash": hash})
}

func (s *serverResources) parts() (applications, databases []*Resource) {
	for _, service := range s.services {
		applications = append(applications, service.Applications...)
		databases = append(databases, service.Databases...)
	}
	return applications, databases
}

// missing marks the resources without a container as exited.
func (s *serverResources) missing(ctx context.Context, env *serverstate.Env, own []*Resource, found map[*Resource]bool) error {
	now := env.Now().UTC().Format(time.DateTime)
	bulk := func(list []*Resource, set, where string) error {
		var ids []int64
		for _, r := range list {
			if !found[r] {
				ids = append(ids, r.ID)
			}
		}
		if len(ids) == 0 {
			return nil
		}
		_, err := env.DB.ExecContext(ctx, fmt.Sprintf("UPDATE %s SET %s, updated_at = $2 WHERE id = ANY($1) AND deleted_at IS NULL %s", list[0].Table, set, where), ids, now)
		return err
	}
	var present []int64
	for _, app := range own {
		if found[app] {
			present = append(present, app.ID)
		}
	}
	if len(present) > 0 {
		if _, err := env.DB.ExecContext(ctx, "UPDATE applications SET container_present = true, updated_at = $2 WHERE id = ANY($1)", present, now); err != nil {
			return err
		}
	}
	if err := bulk(own, "status = 'exited', container_present = false, restart_limit_reached = false", ""); err != nil {
		return err
	}
	if err := bulk(s.previews, "status = 'exited'", "AND coalesce(status, '') NOT LIKE 'exited%'"); err != nil {
		return err
	}
	for _, database := range s.databases {
		if found[database] {
			continue
		}
		if !database.exited() {
			if err := database.save(ctx, env, changes{status: to("exited"), restarts: to(int64(0))}); err != nil {
				return err
			}
		}
		if database.public {
			if err := databaseProxy(ctx, env, "StopDatabaseProxy", database); err != nil {
				return err
			}
		}
	}
	applications, databases := s.parts()
	if err := bulk(applications, "status = 'exited', restart_count = 0, last_restart_at = NULL, last_restart_type = NULL", "AND restart_limit_reached = false AND status != 'exited'"); err != nil {
		return err
	}
	return bulk(databases, "status = 'exited'", "AND status != 'exited'")
}

// syncApplicationDatabases is ServiceDatabase::syncApplicationDatabaseStatuses().
func syncApplicationDatabases(ctx context.Context, env *serverstate.Env, own []*Resource, apps *group) error {
	ids := make([]int64, 0, len(own))
	for _, app := range own {
		ids = append(ids, app.ID)
	}
	var list []*Resource
	err := query(ctx, env.DB, `SELECT id, application_id, name, coalesce(status, '') FROM service_databases WHERE deleted_at IS NULL AND application_id = ANY($1) ORDER BY id`, []any{ids}, func(rows scanner) error {
		r := &Resource{Model: "ServiceDatabase", Table: "service_databases"}
		list = append(list, r)
		return rows.Scan(&r.ID, &r.application, &r.Name, &r.rawStatus)
	})
	if err != nil {
		return err
	}
	for _, database := range list {
		status := "exited"
		if i := slices.IndexFunc(apps.list, func(o *observed) bool { return o.ID == database.application }); i >= 0 {
			status = apps.list[i].statuses.replica(database.Name)
		}
		if status != database.rawStatus {
			if err := database.save(ctx, env, changes{status: &status}); err != nil {
				return err
			}
		}
	}
	return nil
}

// replica is the status of a service with replicas: of the first one that runs, else of the first one.
func (s *containerStatuses) replica(name string) string {
	var keys []string
	for _, key := range s.names {
		if key == name || strings.HasPrefix(key, name+"#") {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	for _, key := range keys {
		if strings.HasPrefix(s.status[key], "running") {
			return s.status[key]
		}
	}
	if len(keys) == 0 {
		return "exited"
	}
	return s.status[keys[0]]
}
