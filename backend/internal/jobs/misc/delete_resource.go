package misc

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/compose"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/remote"
	"app/internal/stopping"
)

func init() {
	live.Register("DeleteResourceJob", deleteResourceJob)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

var safeUUID = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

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
	if err := r.supported(ctx, d, args.deletion); err != nil {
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
	own *stopping.Server
	// Only for SQLite. PHP finds no owner of the volume when the database is in the trash.
	trashed     bool
	maintenance bool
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
	server := "NULL::bigint"
	if model == "Service" {
		server = "server_id"
	}
	var own *int64
	if err := d.DB.QueryRowContext(ctx, `SELECT `+server+`, deleted_at IS NOT NULL, coalesce((to_jsonb(r)->>'is_maintenance_enabled')::boolean, false)
 FROM `+r.Table+` r WHERE id=$1`, id).Scan(&own, &t.trashed, &t.maintenance); err != nil {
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
		if t.app, err = stopping.LoadApplication(ctx, stopping.Deps{Env: environment(d)}, id); err != nil {
			return nil, err
		}
		t.app.Server = t.Server
	}
	return t, nil
}

// supported returns live.ErrRunInPHP for a deletion that needs a feature that Go does not have. Nothing has changed yet.
func (t *target) supported(ctx context.Context, d *live.Deps, o deletion) error {
	if o.DeleteFromCoolifyOnly {
		return nil
	}
	if t.maintenance {
		for _, s := range t.servers() {
			if s.Functional() && !s.IsSwarm() && slices.Contains([]string{"TRAEFIK", "CADDY"}, s.ProxyType()) {
				return live.ErrRunInPHP
			}
		}
	}
	if o.DeleteBackups {
		schedules, err := backupSchedules(ctx, d, &t.Resource)
		if err != nil {
			return err
		}
		if found, err := usesFileStorage(ctx, d, schedules); err != nil || found {
			return errors.Join(err, live.ErrRunInPHP)
		}
	}
	return nil
}

// servers is maintenanceServers(): the server of the destination and the additional servers.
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
		warn("remote cleanup of %s %d failed; the rows are deleted", t.Class, t.ID)
		// A deleted server has nothing left to clean up.
		if t.Server != nil {
			if err := tell(ctx, d, t.TeamID, "'"+t.Name+"' was removed from Coolify, but its Docker resources could not be removed from server '"+t.Server.Name+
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
	return deleteRows(ctx, d, &t.Resource)
}

// cleanUp removes what the resource has on its servers.
func (t *target) cleanUp(ctx context.Context, d *live.Deps, o deletion) error {
	stops := stopping.Deps{Env: environment(d)}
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
	if o.DeleteConfigurations {
		if _, err := run(ctx, d, t.Server, true, "rm -rf /data/coolify/databases/"+t.UUID); err != nil {
			return err
		}
	}
	if o.DeleteVolumes {
		return t.removeVolumes(ctx, d, t.Server)
	}
	return nil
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
		if err := tell(ctx, d, t.TeamID, "'"+t.Name+"' was removed from Coolify, but it could not be stopped on server '"+strings.Join(names, "', '")+
			"', and its containers may still exist there. Error: "+remote.Redact(failed.String(), nil, nil)); err != nil {
			return err
		}
	}
	if blocking != "" {
		return errors.New(blocking)
	}
	for _, s := range t.servers() {
		if slices.Contains(skip, s.ID) {
			continue
		}
		// A uuid such as ".." would point the folder at its parent.
		if o.DeleteConfigurations && safeUUID.MatchString(t.UUID) {
			folder := "/data/coolify/applications/" + t.UUID
			previews, err := column[int64](ctx, d.DB, `SELECT pull_request_id FROM application_previews WHERE application_id=$1 ORDER BY pull_request_id DESC`, t.ID)
			if err != nil {
				return err
			}
			folders := []string{folder}
			for _, id := range previews {
				folders = append(folders, withPreview(folder, id))
			}
			if _, err := run(ctx, d, s, true, "rm -rf "+stopping.QuoteAll(folders)); err != nil {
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
	return nil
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
	err = d.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM local_persistent_volumes WHERE standalone_sqlite_id=$1 AND name=$2)`, t.ID, name).Scan(&found)
	if err != nil || found || t.trashed || t.Server == nil || t.TeamID == nil {
		return found, err
	}
	files, err := column[string](ctx, d.DB, `SELECT coalesce(a.docker_compose_raw, '') FROM applications a JOIN environments e ON e.id=a.environment_id
 JOIN projects p ON p.id=e.project_id LEFT JOIN standalone_dockers s ON s.id=a.destination_id AND a.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=a.destination_id AND a.destination_type='App\Models\SwarmDocker'
 WHERE a.build_pack='dockercompose' AND a.deleted_at IS NULL AND p.team_id=$1 AND coalesce(s.server_id, w.server_id)=$2`, *t.TeamID, t.Server.ID)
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
	databases, err := column[string](ctx, d.DB, `SELECT uuid FROM service_databases WHERE service_id=$1 AND deleted_at IS NULL ORDER BY id`, t.ID)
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
	if o.DeleteVolumes {
		volumes, err := t.volumes(ctx, d)
		if err != nil {
			return err
		}
		messages := map[string]string{}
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
				messages[v.name] = err.Error()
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
		if _, err := run(ctx, d, t.Server, true, "rm -rf /data/coolify/services/"+t.UUID); err != nil {
			return err
		}
	}
	if len(failed) > 0 {
		return errors.New("Could not remove these volumes: " + strings.Join(failed, ", "))
	}
	return nil
}
