package misc

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/sqltext"
	"app/internal/stopping"
	"app/models"
)

func init() {
	live.Register("DeleteResourceJob", deleteResourceJob)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

var safeUUID = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// configFolder is the folder of the resource below /data/coolify/<kind>. An empty uuid or one such as ".." would point
// at the folder of all resources or at its parent, so it is refused.
func (t *target) configFolder(kind string) (string, error) {
	if !safeUUID.MatchString(t.UUID) {
		return "", errors.New("The configuration folder was not deleted, because the UUID of the resource is not valid.")
	}
	return "/data/coolify/" + kind + "/" + t.UUID, nil
}

// deletion has the options of DeleteResourceJob.
type deletion struct {
	DeleteVolumes           bool
	DeleteConnectedNetworks bool
	DeleteConfigurations    bool
	DockerCleanup           bool
	DeleteFromCoolifyOnly   bool
	DeleteBackups           bool
}

var defaultDeletion = deletion{DeleteVolumes: true, DeleteConnectedNetworks: true, DeleteConfigurations: true, DockerCleanup: true}

func deleteResourceJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	args := struct {
		Resource handoff.ModelRef
		deletion
	}{deletion: defaultDeletion}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &args.deletion); err != nil {
		return err
	}
	if args.Resource.Model == "ApplicationPreview" {
		return deletePreview(ctx, d, args.Resource.ID)
	}
	r, err := loadTarget(ctx, d, args.Resource.Model, args.Resource.ID, nil)
	if err != nil {
		return err
	}
	return r.delete(ctx, d, args.deletion)
}

// target is a resource to delete.
type target struct {
	stopping.Resource
	app *stopping.Application // Only for an application.
	// own is the server_id of a service. PHP uses it for the containers and the volumes, and the server of the
	// destination for the rest.
	own         *stopping.Server
	trashed     bool
	maintenance bool
}

// The project can be gone before the job runs. Stop events still require the project team.
func (t *target) cleanupTeam() *int64 {
	if t.TeamID == nil && t.Server != nil {
		return &t.Server.TeamID
	}
	return t.TeamID
}

func loadTarget(ctx context.Context, d *live.Deps, model string, id int64, on *stopping.Server) (*target, error) {
	r, err := stopping.LoadResource(ctx, d.DB, model, id, on)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, live.ErrMissingModel
	}
	t := &target{Resource: *r}
	server := sqltext.SQL("NULL::bigint")
	if model == "Service" {
		server = "server_id"
	}
	var own *int64
	if err := d.DB.QueryRowContext(ctx, `SELECT `+server+`, deleted_at IS NOT NULL, coalesce((to_jsonb(r)->>'is_maintenance_enabled')::boolean, false)
 FROM `+sqltext.Name(r.Table)+` r WHERE id=$1`, id).Scan(&own, &t.trashed, &t.maintenance); err != nil {
		return nil, err
	}
	switch {
	case own == nil:
	case on != nil:
		t.own = on // DeleteServer sets this relation.
	default:
		if t.own, err = stopping.LoadServer(ctx, d.DB, *own, false); err != nil {
			return nil, err
		}
	}
	if model == "Application" {
		if t.app, err = stopping.LoadApplication(ctx, stopping.Deps{Env: d.ServerEnv()}, id); err != nil {
			return nil, err
		}
		t.app.Server = t.Server
	}
	return t, nil
}

// servers has the server of the destination and the additional servers.
func (t *target) servers() []*stopping.Server {
	var out []*stopping.Server
	all := []*stopping.Server{t.Server}
	if t.app != nil {
		all = append(all, t.app.Additional...)
	}
	for _, s := range all {
		if s != nil && !slices.ContainsFunc(out, func(o *stopping.Server) bool { return o.ID == s.ID }) {
			out = append(out, s)
		}
	}
	return out
}

func (t *target) delete(ctx context.Context, d *live.Deps, o deletion) error {
	if o.DeleteFromCoolifyOnly {
		return deleteRows(ctx, d, &t.Resource)
	}
	if err := t.cleanUp(ctx, d, o); err != nil {
		// A resource can always be deleted from Coolify, also when its server does not respond.
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if t.Class == `App\Models\Service` {
			d.Remote.Log.Warn("Remote cleanup failed while deleting resource; continuing with local deletion.",
				"resource_id", t.ID, "resource_type", "service", "error", remote.Redact(err.Error(), nil, nil))
		} else {
			warn("remote cleanup of %s %d failed; the rows are deleted", t.Class, t.ID)
		}
		// A deleted server has nothing left to clean up.
		if t.Server != nil {
			if err := tell(ctx, d, t.cleanupTeam(), "'"+t.Name+"' was removed from Coolify, but its Docker resources could not be removed from server '"+t.Server.Name+
				"' and may still exist there. Error: "+remote.Redact(err.Error(), nil, nil)); err != nil {
				return err
			}
		}
	}
	if o.DeleteBackups {
		server := t.own
		if server == nil {
			server = t.Server
		}
		if err := deleteBackupFiles(ctx, d, &t.Resource, server); err != nil {
			return err
		}
	}
	if err := deleteRows(ctx, d, &t.Resource); err != nil || !t.maintenance {
		return err
	}
	// Removes the maintenance route of the resource.
	if err := t.syncMaintenance(ctx, d.ServerEnv()); ctx.Err() != nil {
		return ctx.Err()
	} else if err != nil {
		warn("maintenance page cleanup of %s %d failed", t.Class, t.ID)
	}
	return nil
}

func (t *target) syncMaintenance(ctx context.Context, env *serverstate.Env) error {
	servers := t.servers()
	if t.app == nil {
		servers = []*stopping.Server{t.own}
	}
	for _, s := range servers {
		if s != nil {
			if err := proxy.SyncMaintenance(ctx, env, s.Server); err != nil {
				return err
			}
		}
	}
	return nil
}

// cleanUp removes what the resource has on its servers.
func (t *target) cleanUp(ctx context.Context, d *live.Deps, o deletion) error {
	stops := stopping.Deps{Env: d.ServerEnv()}
	switch {
	case t.app != nil:
		return t.cleanUpApplication(ctx, d, stops, o)
	case t.Class == `App\Models\Service`:
		if err := outcome(stops.Service(ctx, &t.Resource, o.DeleteConnectedNetworks, o.DockerCleanup)); err != nil {
			return err
		}
		return t.cleanUpService(ctx, d, stops, o)
	}
	if err := outcome(stops.Database(ctx, &t.Resource, stopping.DatabaseOptions{DockerCleanup: o.DockerCleanup})); err != nil {
		return err
	}
	// A refused folder does not keep the volumes on the server. The error tells the team about the folder.
	var refused error
	if o.DeleteConfigurations {
		folder, err := t.configFolder("databases")
		if err != nil {
			refused = err
		} else if _, err := run(ctx, d, t.Server, true, "rm -rf "+folder); err != nil {
			return err
		}
	}
	if o.DeleteVolumes {
		if err := t.removeVolumes(ctx, d, t.Server); err != nil {
			return err
		}
	}
	return refused
}

// outcome makes an error of the message that a stop action returns.
func outcome(message string, err error) error {
	if err == nil && message != "" {
		return errors.New(message)
	}
	return err
}

func (t *target) cleanUpApplication(ctx context.Context, d *live.Deps, stops stopping.Deps, o deletion) error {
	if err := cancelDeployments(ctx, d, t); err != nil {
		return err
	}
	failed, err := stops.Application(ctx, t.app, stopping.ApplicationOptions{Previews: true, DockerCleanup: o.DockerCleanup})
	if err != nil {
		return err
	}
	var skip []int64
	for _, s := range failed.Servers {
		skip = append(skip, s.ID)
	}
	// A stop error on the main server blocks the cleanup. An additional server where the stop failed is skipped.
	blocking := failed.Take(t.Server.ID)
	if len(failed.Servers) > 0 {
		var names []string
		for _, s := range failed.Servers {
			names = append(names, s.Name)
		}
		if err := tell(ctx, d, t.cleanupTeam(), "'"+t.Name+"' was removed from Coolify, but it could not be stopped on server '"+strings.Join(names, "', '")+
			"', and its containers may still exist there. Error: "+remote.Redact(failed.String(), nil, nil)); err != nil {
			return err
		}
	}
	if blocking != "" {
		return errors.New(blocking)
	}
	// A refused folder does not keep the volumes and the network on the server. The error tells the team about the folder.
	folder, refused := "", error(nil)
	if o.DeleteConfigurations {
		folder, refused = t.configFolder("applications")
	}
	for _, s := range t.servers() {
		if slices.Contains(skip, s.ID) {
			continue
		}
		if o.DeleteConfigurations && refused == nil {
			previews, err := models.Pluck[models.ApplicationPreview, int64](models.WithTrashed(d.Write.Context(ctx)), "pull_request_id", "pull_request_id DESC", "application_id=$1", t.ID)
			if err != nil {
				return err
			}
			folders := []string{folder}
			for _, id := range previews {
				folders = append(folders, withPreview(folder, id))
			}
			if _, err := run(ctx, d, s, true, "rm -rf "+remote.QuoteAll(folders)); err != nil {
				return err
			}
		}
		if o.DeleteVolumes {
			if err := t.removeVolumes(ctx, d, s); err != nil {
				return err
			}
		}
		if o.DeleteConnectedNetworks {
			if err := stops.RemoveNetwork(ctx, t.UUID, s); err != nil {
				return err
			}
		}
	}
	return refused
}

// withPreview is addPreviewDeploymentSuffix().
func withPreview(name string, pullRequest int64) string {
	if pullRequest == 0 {
		return name
	}
	return name + "-pr-" + itoa(pullRequest)
}

type volume struct {
	name             string
	external, linked bool // linked: the volume of a connected SQLite database
}

func (t *target) volumes(ctx context.Context, d *live.Deps) ([]volume, error) {
	rows, err := d.DB.QueryContext(ctx, `SELECT v.name, v.external, v.sqlite IS NOT NULL FROM (`+storagesOf+`) v WHERE v.kind=0 ORDER BY v.n, v.id`, t.Class, t.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []volume
	for rows.Next() {
		var v volume
		if err := rows.Scan(&v.name, &v.external, &v.linked); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// removeVolumes is deleteVolumes() of an application or a database. It keeps external and shared volumes.
func (t *target) removeVolumes(ctx context.Context, d *live.Deps, s *stopping.Server) error {
	volumes, err := t.volumes(ctx, d)
	if err != nil {
		return err
	}
	for _, v := range volumes {
		shared := v.linked && (t.app != nil || t.Class == `App\Models\StandaloneSqlite`)
		if !shared && t.Class == `App\Models\StandaloneSqlite` {
			if shared, err = t.usedByOthers(ctx, d, v.name); err != nil {
				return err
			}
		}
		if v.external || shared {
			continue
		}
		if _, err := run(ctx, d, s, true, "docker volume rm -f "+remote.Quote(v.name)); err != nil {
			return err
		}
	}
	return nil
}

// usedByOthers reports whether an application uses a volume of this SQLite database.
func (t *target) usedByOthers(ctx context.Context, d *live.Deps, name string) (found bool, err error) {
	found, err = models.Exists[models.LocalPersistentVolume](d.Write.Context(ctx), "standalone_sqlite_id=$1 AND name=$2", t.ID, name)
	if err != nil || found || t.Server == nil {
		return found, err
	}
	files, err := apiwrite.Column[string](ctx, d.DB, `SELECT coalesce(r.docker_compose_raw, '') FROM applications r JOIN environments e ON e.id=r.environment_id
 JOIN projects p ON p.id=e.project_id`+apiwrite.DestinationJoins+`
 WHERE r.build_pack='dockercompose' AND r.deleted_at IS NULL AND p.team_id=$1 AND coalesce(d.server_id, w.server_id)=$2`, *t.cleanupTeam(), t.Server.ID)
	return slices.ContainsFunc(files, func(raw string) bool { return slices.Contains(compose.ExternalVolumeNames(raw), name) }), err
}

// cleanUpService is DeleteService::cleanupRemote().
func (t *target) cleanUpService(ctx context.Context, d *live.Deps, stops stopping.Deps, o deletion) error {
	if t.own == nil || !stops.Functional(t.own.Server) {
		return errors.New("Server is not functional.")
	}
	// One sh -c line, so that a non-root user runs the whole script with sudo.
	script := "container_ids=$({ " + strings.Join(stopping.OwnerCommands("service", t.UUID, nil, nil, "{{.ID}}"), "; ") +
		`; } | sort -u); [ -z "$container_ids" ] || docker rm -f $container_ids`
	commands := []string{"sh -c " + remote.Quote(script)}
	databaseUUIDs := func() ([]string, error) {
		return models.Pluck[models.ServiceDatabase, string](d.Write.Context(ctx), "uuid", "", "service_id=$1", t.ID)
	}
	databases, err := databaseUUIDs()
	if err != nil {
		return err
	}
	// The public port proxy of a database is a container without the owner labels.
	for _, uuid := range databases {
		commands = append(commands, stopping.RemoveCommand(uuid+"-proxy"))
	}
	if _, err := run(ctx, d, t.own, false, commands...); err != nil {
		return err
	}
	var failed, order []string
	messages := map[string]string{}
	if o.DeleteVolumes {
		volumes, err := t.volumes(ctx, d)
		if err != nil {
			return err
		}
		for _, v := range volumes {
			if v.external {
				continue
			}
			// A volume that another container uses does not stop the removal of the others.
			if _, err := run(ctx, d, t.own, false, "docker volume rm -f "+remote.Quote(v.name)); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if _, found := messages[v.name]; !found {
					order = append(order, v.name)
				}
				messages[v.name] = remote.Redact(err.Error(), nil, nil)
			}
		}
		for _, name := range order {
			failed = append(failed, name+" ("+messages[name]+")")
		}
	}
	if o.DeleteConnectedNetworks {
		if err := stops.RemoveNetwork(ctx, t.UUID, t.Server); err != nil {
			return err
		}
	}
	// The directory has the .env file with secrets, so it goes also when a volume stays.
	if o.DeleteConfigurations {
		folder, err := t.configFolder("services")
		if err != nil {
			return err
		}
		if _, err := run(ctx, d, t.Server, true, "rm -rf "+folder); err != nil {
			return err
		}
		// A part can change while the remote commands run.
		databases, err := databaseUUIDs()
		if err != nil {
			return err
		}
		stops.RemoveProxyFolders(ctx, t.own.Server, t.UUID, databases...)
	}
	if len(failed) > 0 {
		d.Remote.Log.Warn("Could not remove all volumes of a deleted service.",
			"service_uuid", t.UUID, "server_uuid", t.own.UUID, "volumes", messages)
		return errors.New("Could not remove these volumes: " + strings.Join(failed, ", "))
	}
	return nil
}
