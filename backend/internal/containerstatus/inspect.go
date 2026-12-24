package containerstatus

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/dbstart"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
)

// Inspected are the containers of a server, or the services of a Swarm manager, from docker inspect.
type Inspected struct {
	containers []Container
	swarm      bool
}

// Inspect is Server::getContainers(). A failed command gives no containers.
func Inspect(ctx context.Context, env *serverstate.Env, server *serverstate.Server) (Inspected, error) {
	run := func(command string) ([]Container, error) {
		out, err := env.Remote.Run(ctx, server.Server, []string{command}, remote.Opts{IgnoreErrors: true, Short: true})
		return decodeLines(out.Text), err
	}
	if !server.IsSwarm() {
		containers, err := run("timeout -k 5s 15s docker container inspect $(timeout -k 5s 10s docker container ls -aq) --format '{{json .}}'")
		return Inspected{containers: containers}, err
	}
	services, err := run("timeout -k 5s 15s docker service inspect $(timeout -k 5s 10s docker service ls -q) --format '{{json .}}'")
	if err != nil {
		return Inspected{}, err
	}
	replicas, err := run("timeout -k 5s 20s docker service ls --format '{{json .}}'")
	if err != nil {
		return Inspected{}, err
	}
	for _, replica := range replicas {
		state, health := "starting", "unhealthy"
		if counts := strings.Split(apiwrite.String(replica.Get("Replicas")), "/"); len(counts) > 1 && counts[0] == counts[1] {
			state, health = "running", "healthy"
		}
		for _, service := range services {
			if service.path("Spec", "Name") == replica.Get("Name") {
				service.Set("State", apiwrite.M("Status", state, "Health", apiwrite.M("Status", health)))
			}
		}
	}
	return Inspected{services, true}, nil
}

// Named finds a container, or the service of the Swarm stack coolify-proxy. The name of the container has no slash.
func (i Inspected) Named(container, swarmService string) *Container {
	for _, c := range i.containers {
		if i.swarm && c.path("Spec", "Name") == swarmService || !i.swarm && c.Get("Name") == "/"+container {
			return &c
		}
	}
	return nil
}

func (i Inspected) labels(c Container) labels {
	if i.swarm {
		return labelsOf(c.path("Spec", "Labels"))
	}
	return labelsOf(c.path("Config", "Labels"))
}

// State is State.Status of a container.
func (c Container) State() any { return c.path("State", "Status") }

// Labels are the labels of a container that is not a Swarm service.
func (c Container) Labels() any { return c.path("Config", "Labels") }

func (c Container) inspectedStatus() string {
	state := apiwrite.String(c.State())
	if state == "exited" {
		return state
	}
	health := "unknown"
	if value := c.path("State", "Health", "Status"); value != nil {
		health = apiwrite.String(value)
	}
	return state + ":" + health
}

func (c Container) restarts() int64 { return apiwrite.Int(c.Get("RestartCount")) }

// save writes a new status, or that the resource is still up.
func (r *Resource) saveStatus(ctx context.Context, env *serverstate.Env, status string) error {
	if r.status() == status {
		return r.save(ctx, env, changes{seen: true})
	}
	return r.save(ctx, env, changes{status: &status})
}

// Update is GetContainersStatus: it saves the status of each resource on the server, and starts and stops the public
// proxies of the databases. Without containers, it reads them.
func Update(ctx context.Context, env *serverstate.Env, server *serverstate.Server, containers *Inspected) error {
	s, err := load(ctx, env.DB, server.ID)
	if err != nil {
		return err
	}
	var own []*Resource // The applications without additional servers.
	for _, app := range s.applications {
		if len(app.additional) == 0 {
			own = append(own, app)
		} else if err := complexCheck(ctx, env, app); err != nil {
			return err
		}
	}
	if containers == nil {
		inspected, err := Inspect(ctx, env, server)
		if err != nil {
			return err
		}
		containers = &inspected
	}
	return containers.apply(ctx, env, server, s, own)
}

func (i Inspected) apply(ctx context.Context, env *serverstate.Env, server *serverstate.Server, s *serverResources, own []*Resource) error {
	serviceApps, serviceDatabases := s.parts()
	before := upResources(own, s.previews, s.databases, serviceApps, serviceDatabases)

	var apps, previews, parts group
	found := map[*Resource]bool{}
	foundDatabases := map[int64]bool{}
	for _, c := range i.containers {
		l, status := i.labels(c), c.inspectedStatus()
		if l.oneOff() {
			continue
		}
		service := l.text("com.docker.compose.service")
		if l.isOf("application") {
			if err := i.application(ctx, env, s, own, c, found, &apps, &previews); err != nil {
				return err
			}
		} else {
			if service != "" && service != "0" && l.text("coolify.type") != "service" {
				if database := s.database(service); database != nil {
					foundDatabases[database.ID] = true
					if err := i.database(ctx, env, server, database, c); err != nil {
						return err
					}
				}
			}
			if _, part := l.part(s.services); part != nil && service != "" && service != "0" && l.text("coolify.type") == "service" && part.Model == "ServiceDatabase" {
				if err := i.publicProxy(ctx, env, server, part); err != nil {
					return err
				}
			}
		}
		if l.isOf("service") {
			if owner, part := l.part(s.services); part != nil {
				found[part] = true
				observed := parts.of(part, owner.compose)
				observed.add(service, status, c.restarts())
			}
		}
	}
	// No containers at all can mean that the command failed.
	if len(i.containers) > 0 {
		if err := i.missing(ctx, env, server, s, own, found, foundDatabases); err != nil {
			return err
		}
	}
	for _, preview := range previews.list {
		if _, err := preview.checkRestartLimit(ctx, env, preview.restarts); err != nil {
			return err
		}
	}
	for _, app := range apps.list {
		limit, err := app.trackRestarts(ctx, env, max(app.restarts, 0))
		if err != nil {
			return err
		}
		if err := app.saveStatus(ctx, env, app.statuses.aggregate(app.compose)); err != nil {
			return err
		}
		if limit {
			if err := app.stopAtRestartLimit(ctx, env, &app.statuses); err != nil {
				return err
			}
		}
	}
	if len(i.containers) > 0 {
		if err := syncApplicationDatabases(ctx, env, own, &apps); err != nil {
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
		if err := part.saveStatus(ctx, env, part.statuses.aggregate(part.compose)); err != nil {
			return err
		}
	}
	if err := before.notifyStopped(ctx, env); err != nil {
		return err
	}
	return env.Push(ctx, `App\Events\ServiceChecked`, handoff.Args{"teamId": server.TeamID})
}

func (i Inspected) application(ctx context.Context, env *serverstate.Env, s *serverResources, own []*Resource, c Container, found map[*Resource]bool, apps, previews *group) error {
	l, status := i.labels(c), c.inspectedStatus()
	if pull := l.text("coolify.pullRequestId"); pull != "" && pull != "0" {
		app := l.application(s.applications)
		if app == nil {
			return nil
		}
		preview := s.preview(app.ID, pull)
		if preview == nil {
			return nil
		}
		found[preview] = true
		if err := preview.saveStatus(ctx, env, status); err != nil {
			return err
		}
		previews.of(preview, "").add("container", status, c.restarts())
		return nil
	}
	app := l.application(own)
	if app == nil {
		return nil
	}
	found[app] = true
	if err := app.save(ctx, env, changes{present: to(true)}); err != nil {
		return err
	}
	service := l.text("com.docker.compose.service")
	if i.swarm && (service == "" || service == "0") {
		for _, name := range []string{"coolify.serviceName", "coolify.name", "com.docker.stack.namespace"} {
			if l.Get(name) != nil {
				service = l.text(name)
				break
			}
		}
	}
	apps.of(app, app.compose).add(l.serviceKey(service), status, c.restarts())
	return nil
}

func (i Inspected) database(ctx context.Context, env *serverstate.Env, server *serverstate.Server, database *Resource, c Container) error {
	if err := database.saveStatus(ctx, env, c.inspectedStatus()); err != nil {
		return err
	}
	if restarts := c.restarts(); restarts > database.restarts {
		if err := database.save(ctx, env, changes{restarts: &restarts}); err != nil {
			return err
		}
	}
	return i.publicProxy(ctx, env, server, database)
}

// publicProxy starts the proxy of a public database when it is missing or old, and stops the one of a private database.
func (i Inspected) publicProxy(ctx context.Context, env *serverstate.Env, server *serverstate.Server, database *Resource) error {
	proxy := i.Named(database.UUID+"-proxy", "coolify-proxy_"+database.UUID)
	if !database.public {
		if proxy == nil {
			return nil
		}
		return stopPublicProxy(ctx, env, server, database)
	}
	if proxy != nil {
		if i.swarm {
			return nil
		}
		if outdated, err := claimProxyRefresh(ctx, env, database.UUID, i.labels(*proxy)); err != nil || !outdated {
			return err
		}
	}
	deps := dbstart.Deps{Env: env}
	var public *dbstart.Public
	var err error
	if database.Model == "ServiceDatabase" {
		public, err = dbstart.LoadServiceDatabase(ctx, deps, database.ID)
	} else {
		var row *dbstart.Database
		if row, err = dbstart.Load(ctx, deps, database.Model, database.ID); err == nil {
			public = row.Public()
		}
	}
	if err == nil {
		err = deps.StartProxy(ctx, public)
	}
	if errors.Is(err, dbstart.ErrRunInPHP) {
		return databaseProxy(ctx, env, "StartDatabaseProxy", database)
	}
	return err
}

func stopPublicProxy(ctx context.Context, env *serverstate.Env, server *serverstate.Server, database *Resource) error {
	on, err := stopping.LoadServer(ctx, env.DB, server.ID, true)
	if err != nil {
		return err
	}
	return stopping.Deps{Env: env}.DatabaseProxy(ctx, database.UUID, on)
}

// missing marks the resources without a container as exited.
func (i Inspected) missing(ctx context.Context, env *serverstate.Env, server *serverstate.Server, s *serverResources, own []*Resource, found map[*Resource]bool, foundDatabases map[int64]bool) error {
	exited := func() changes { return changes{status: to("exited"), restarts: to(int64(0)), limitReached: to(false)} }
	for _, service := range s.services {
		for _, part := range slices.Concat(service.Applications, service.Databases) {
			if found[part] || part.exited() {
				continue
			}
			change := exited()
			if part.Model == "ServiceDatabase" {
				change = changes{status: to("exited")}
			}
			if err := part.save(ctx, env, change); err != nil {
				return err
			}
		}
	}
	for _, app := range own {
		if found[app] {
			continue
		}
		change := exited()
		change.present = to(false)
		if app.exited() {
			change = changes{present: to(false), limitReached: to(false)}
		} else if app.restarts > 0 && app.lastRestart.Valid && app.lastRestart.Time.After(env.Now().Add(-30*time.Second)) {
			// A container in a crash loop is away for a moment when Docker replaces it.
			change = changes{status: to("degraded:unhealthy")}
		}
		if err := app.save(ctx, env, change); err != nil {
			return err
		}
	}
	for _, preview := range s.previews {
		if found[preview] || preview.exited() {
			continue
		}
		if err := preview.save(ctx, env, changes{status: to("exited")}); err != nil {
			return err
		}
	}
	for _, missing := range s.databases {
		// As in PHP, databases of different types with one id count as one database.
		if foundDatabases[missing.ID] {
			continue
		}
		database := find(s.databases, func(r *Resource) bool { return r.ID == missing.ID })
		if database.exited() {
			continue
		}
		if err := database.save(ctx, env, changes{status: to("exited"), restarts: to(int64(0))}); err != nil {
			return err
		}
		if database.public {
			if err := stopPublicProxy(ctx, env, server, database); err != nil {
				return err
			}
		}
	}
	return nil
}

// MarkExited is Server::markResourcesAsExited(), for a server that Coolify cannot reach.
func MarkExited(ctx context.Context, env *serverstate.Env, server int64) error {
	s, err := load(ctx, env.DB, server)
	if err != nil {
		return err
	}
	applications, databases := s.parts()
	for _, r := range slices.Concat(s.applications, s.previews, s.databases, applications, databases) {
		if r.Model == "Application" && !r.primary {
			continue
		}
		if err := r.save(ctx, env, changes{status: to("exited")}); err != nil {
			return fmt.Errorf("mark %s %d as exited: %w", r.Model, r.ID, err)
		}
	}
	_, err = env.DB.ExecContext(ctx, `UPDATE additional_destinations SET status = 'exited' WHERE server_id = $1`, server)
	return err
}
