// Package stopping ports App\Actions\Application\StopApplication, Database\StopDatabase,
// Database\StopDatabaseProxy and Service\StopService. The delete job and the stop actions share it.
package stopping

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/sqltext"
	"github.com/redis/go-redis/v9"
)

// Deps are the connections of the caller.
type Deps struct{ *serverstate.Env }

// Server is a server with the settings that a stop needs.
type Server struct {
	*serverstate.Server
	DockerVersion string
}

// LoadServer reads a server. It returns nil when the server is gone, or in the trash unless trashed is set.
func LoadServer(ctx context.Context, db *sqltext.DB, id int64, trashed bool) (*Server, error) {
	s := &Server{}
	var err error
	if s.Server, err = serverstate.Load(ctx, db, id); err == nil {
		var deleted bool
		err = db.QueryRowContext(ctx, `SELECT coalesce(t.docker_version, ''), s.deleted_at IS NOT NULL FROM servers s
 JOIN server_settings t ON t.server_id=s.id WHERE t.id=$1`, s.Settings.ID).Scan(&s.DockerVersion, &deleted)
		if err == nil && deleted && !trashed {
			return nil, nil
		}
	}
	if errors.Is(err, remote.ErrServerNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (d Deps) functional(s *Server) bool { return s != nil && d.Functional(s.Server) }

// Resource is an application, a service or a standalone database.
type Resource struct {
	Class  string // App\Models\StandaloneRedis
	Table  string
	ID     int64
	UUID   string
	Name   string
	Server *Server // Nil when the destination has no server anymore.
	TeamID *int64
}

// ErrNoServer is the Error that PHP throws for $destination->server->isFunctional() on null.
var ErrNoServer = errors.New("Call to a member function isFunctional() on null")

const (
	expectedStop   = 300 * time.Second // NotifyResourceStoppedJob::EXPECTED_STOP_SECONDS
	progressExtra  = 120 * time.Second // StopProgress::EXTRA_SECONDS
	stopTimeout    = 30
	missingMessage = "No such container:"
)

// ExpectStop keeps the "resource stopped" notification away while Coolify replaces the container of a database.
func (d Deps) ExpectStop(ctx context.Context, class string, id int64) error {
	return d.expectStop(ctx, class, id, stopTimeout)
}

// expectStop keeps the "resource stopped" notification away while Coolify stops the containers.
func (d Deps) expectStop(ctx context.Context, class string, id int64, seconds int) error {
	key := fmt.Sprintf("%sresource-stop-expected:%s:%d", d.Cache.Prefix, class, id)
	return d.Cache.Values.Set(ctx, key, "b:1;", time.Duration(seconds)*time.Second+expectedStop).Err()
}

func (d Deps) progressKey(r *Resource) string {
	return fmt.Sprintf("%sstop-progress:%s:%d", d.Cache.Prefix, r.Class, r.ID)
}

// startProgress is StopProgress::start(). The first record wins.
func (d Deps) startProgress(ctx context.Context, r *Resource, seconds int) error {
	value := fmt.Sprintf(`a:2:{s:10:"started_at";i:%d;s:7:"timeout";i:%d;}`, d.Now().Unix(), seconds)
	err := d.Cache.Values.SetArgs(ctx, d.progressKey(r), value, redis.SetArgs{Mode: "NX", TTL: time.Duration(seconds)*time.Second + progressExtra}).Err()
	if errors.Is(err, redis.Nil) {
		return nil
	}
	return err
}

func (d Deps) finishProgress(ctx context.Context, r *Resource) {
	if err := d.Cache.Values.Del(ctx, d.progressKey(r)).Err(); err != nil {
		log.Print("cannot clear the stop progress of a resource")
	}
}

// broadcast queues an event for open pages. A failure must not change the result of the stop.
func (d Deps) broadcast(ctx context.Context, event string, args handoff.Args) {
	if err := d.Queue.Push(ctx, handoff.Job{Class: `App\Events\` + event, Args: args}); err != nil {
		log.Printf("cannot broadcast %s", event)
	}
}

func (d Deps) statusChanged(ctx context.Context, team *int64) {
	if team != nil {
		d.broadcast(ctx, "ServiceStatusChanged", handoff.Args{"teamId": *team})
	}
}

// cleanupAfterStop is CleanupDocker::dispatchAfterStop().
func (d Deps) cleanupAfterStop(ctx context.Context, s *Server) error {
	recent, err := d.Cache.Values.Exists(ctx, d.Cache.Prefix+"docker-cleanup-last-run-"+s.UUID).Result()
	if err != nil || recent > 0 {
		return err
	}
	return d.Queue.Push(ctx, handoff.Job{Class: `App\Actions\Server\CleanupDocker`, Args: handoff.Args{
		"server": handoff.Model("Server", s.ID), "deleteUnusedVolumes": false, "deleteUnusedNetworks": false, "onlyAboveThreshold": true}})
}

// now is the form in which Eloquent stores a time.
func (d Deps) now() string { return d.Now().UTC().Format(time.DateTime) }

// markExited is update(['status' => 'exited']) with the saving hook of the models. The status setter of a standalone
// database adds the health.
func (d Deps) markExited(ctx context.Context, table, where sqltext.SQL, args ...any) error {
	status := sqltext.SQL("exited")
	if strings.HasPrefix(string(table), "standalone_") {
		status = "exited:unhealthy"
	}
	_, err := d.DB.ExecContext(ctx, `UPDATE `+table+` SET status='`+status+`', last_online_at=$1::timestamp, updated_at=$1::timestamp WHERE status IS DISTINCT FROM '`+status+`' AND `+where, append([]any{d.now()}, args...)...)
	return err
}

// resetRestarts clears the restart tracking. withLimit also clears restart_limit_reached, which databases do not have here.
func (d Deps) resetRestarts(ctx context.Context, table, where sqltext.SQL, withLimit bool, args ...any) error {
	set, dirty := sqltext.SQL(""), sqltext.SQL("")
	if withLimit {
		set, dirty = ", restart_limit_reached=false", " OR restart_limit_reached IS DISTINCT FROM false"
	}
	_, err := d.DB.ExecContext(ctx, `UPDATE `+table+` SET restart_count=0, last_restart_at=NULL, last_restart_type=NULL`+set+`, updated_at=$1::timestamp
 WHERE (restart_count IS DISTINCT FROM 0 OR last_restart_at IS NOT NULL OR last_restart_type IS NOT NULL`+dirty+`) AND `+where, append([]any{d.now()}, args...)...)
	return err
}

// DatabaseOptions are the arguments of StopDatabase::handle(). The zero value removes the container and resets the restart count.
// The caller answers keepAnonymousDataVolume: a ClickHouse container with an unnamed data volume must stay.
type DatabaseOptions struct {
	DockerCleanup    bool
	KeepRestartCount bool
	KeepContainer    bool
}

// Database is StopDatabase. The text is the message that PHP returns, empty on success. The error is what PHP throws.
func (d Deps) Database(ctx context.Context, r *Resource, o DatabaseOptions) (string, error) {
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		d.finishProgress(ctx, r)
		d.statusChanged(ctx, r.TeamID)
	}()
	if r.Server == nil {
		return "", ErrNoServer
	}
	if !d.functional(r.Server) {
		return "Server is not functional", nil
	}
	if err := d.stopDatabase(ctx, r, o); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "Database stop failed: " + err.Error(), nil
	}
	return "", nil
}

func (d Deps) stopDatabase(ctx context.Context, r *Resource, o DatabaseOptions) error {
	if err := d.expectStop(ctx, r.Class, r.ID, stopTimeout); err != nil {
		return err
	}
	if err := d.startProgress(ctx, r, stopTimeout); err != nil {
		return err
	}
	stop := IgnoringError(StopCommand(stopTimeout, remote.Quote(r.UUID), r.Server.DockerVersion), missingMessage)
	if err := d.run(ctx, r.Server, stop); err != nil {
		return err
	}
	if err := d.markExited(ctx, sqltext.Name(r.Table), "id=$2", r.ID); err != nil {
		return err
	}
	if !o.KeepRestartCount {
		if err := d.resetRestarts(ctx, sqltext.Name(r.Table), "id=$2", false, r.ID); err != nil {
			return err
		}
	}
	// Also for a private database: its proxy can still run when an earlier removal failed. SQLite never has one.
	if r.Table != "standalone_sqlites" {
		if err := d.DatabaseProxy(ctx, r.UUID, r.Server); err != nil {
			return err
		}
	}
	// The container is stopped now, so a failed removal keeps the exited status.
	if !o.KeepContainer {
		if err := d.run(ctx, r.Server, RemoveCommand(r.UUID)); err != nil {
			return err
		}
	}
	if o.DockerCleanup {
		return d.cleanupAfterStop(ctx, r.Server)
	}
	return nil
}

// DatabaseProxy is StopDatabaseProxy, also for the databases of a service.
func (d Deps) DatabaseProxy(ctx context.Context, uuid string, s *Server) error {
	if err := d.WhileProxyLocked(ctx, uuid, func(ctx context.Context) error {
		_, err := d.Remote.Run(ctx, s.Server.Server, []string{RemoveCommand(uuid + "-proxy")}, remote.Opts{Timeout: LockedProxyTimeout})
		return err
	}); err != nil {
		return err
	}
	d.broadcast(ctx, "DatabaseProxyStopped", handoff.Args{"teamId": s.TeamID})
	return nil
}

func (d Deps) run(ctx context.Context, s *Server, commands ...string) error {
	_, err := d.Remote.Run(ctx, s.Server.Server, commands, remote.Opts{})
	return err
}

// Service is StopService. networks also removes the network of the service.
func (d Deps) Service(ctx context.Context, r *Resource, networks, dockerCleanup bool) (string, error) {
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		d.finishProgress(ctx, r)
		d.statusChanged(ctx, r.TeamID)
	}()
	if err := d.cancelStarts(ctx, r.UUID); err != nil {
		return err.Error(), nil
	}
	if !d.functional(r.Server) {
		return "Server is not functional", nil
	}
	if err := d.stopService(ctx, r, networks, dockerCleanup); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return err.Error(), nil
	}
	return "", nil
}

// cancelStarts ends the start activities of a service, so that its status does not stay at "starting".
func (d Deps) cancelStarts(ctx context.Context, uuid string) error {
	_, err := d.DB.ExecContext(ctx, `UPDATE activity_log SET properties=jsonb_set(properties::jsonb, '{status}', '"cancelled"')::json, updated_at=$2::timestamp
 WHERE properties->>'type_uuid'=$1 AND properties->>'status' IN ('in_progress','queued')`, uuid, d.now())
	return err
}

func (d Deps) stopService(ctx context.Context, r *Resource, networks, dockerCleanup bool) error {
	var containers []string
	for _, part := range []struct {
		class string
		table sqltext.SQL
	}{{`App\Models\ServiceApplication`, "service_applications"}, {`App\Models\ServiceDatabase`, "service_databases"}} {
		parts, err := d.parts(ctx, part.table, r.ID)
		if err != nil {
			return err
		}
		for _, p := range parts {
			if err := d.expectStop(ctx, part.class, p.id, stopTimeout); err != nil {
				return err
			}
			containers = append(containers, p.name+"-"+r.UUID)
		}
	}
	timeout := serviceStopTimeout(len(containers))
	list := remote.QuoteAll(containers)
	if len(containers) > 0 {
		if err := d.startProgress(ctx, r, timeout); err != nil {
			return err
		}
		if err := d.run(ctx, r.Server, IgnoringError(StopCommand(timeout, list, r.Server.DockerVersion), missingMessage)); err != nil {
			return err
		}
	}
	for _, table := range []sqltext.SQL{"service_applications", "service_databases"} {
		if err := d.markExited(ctx, table, "service_id=$2 AND deleted_at IS NULL", r.ID); err != nil {
			return err
		}
	}
	if err := d.resetRestarts(ctx, "service_applications", "service_id=$2 AND deleted_at IS NULL", true, r.ID); err != nil {
		return err
	}
	if len(containers) > 0 {
		if err := d.run(ctx, r.Server, IgnoringError("docker rm -f "+list, missingMessage)); err != nil {
			return err
		}
	}
	if networks {
		if err := d.RemoveNetwork(ctx, r.UUID, r.Server); err != nil {
			return err
		}
	}
	if dockerCleanup {
		return d.cleanupAfterStop(ctx, r.Server)
	}
	return nil
}

type part struct {
	id   int64
	name string
}

// parts reads in the order of the primary key. PHP has no order here, so it gets the storage order.
func (d Deps) parts(ctx context.Context, table sqltext.SQL, service int64) ([]part, error) {
	rows, err := d.DB.QueryContext(ctx, "SELECT id, name FROM "+table+" WHERE service_id=$1 AND deleted_at IS NULL ORDER BY id", service)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []part
	for rows.Next() {
		var p part
		if err := rows.Scan(&p.id, &p.name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RemoveNetwork is deleteConnectedNetworks() of an application or a service. PHP ignores failed commands.
func (d Deps) RemoveNetwork(ctx context.Context, uuid string, s *Server) error {
	for _, command := range []string{"docker network disconnect " + uuid + " coolify-proxy", "docker network rm " + uuid} {
		if _, err := d.Remote.Run(ctx, s.Server.Server, []string{command}, remote.Opts{IgnoreErrors: true}); err != nil {
			return err
		}
	}
	return nil
}

// Container is one line of docker ps --format '{{json .}}'.
type Container struct {
	ID, Names, Labels string
	State, Status     string
	CreatedAt, Image  string
}

// ComposeService is the last label com.docker.compose.service, as in format_docker_labels_to_json().
func (c Container) ComposeService() string {
	name := ""
	for label := range strings.SplitSeq(c.Labels, ",") {
		if value, ok := strings.CutPrefix(label, "com.docker.compose.service="); ok {
			name = value
		}
	}
	return name
}

// ApplicationContainers is getCurrentApplicationContainerStatus(). all includes the containers of every pull request.
// Without it, pullRequest 0 means the application itself. PHP throws when the server does not answer.
// Lines that are not JSON are skipped. A JSON line that cannot be read is an error.
func (d Deps) ApplicationContainers(ctx context.Context, s *Server, uuid string, pullRequest int64, all bool) ([]Container, error) {
	if s.IsSwarm() {
		return nil, nil
	}
	out, err := d.Remote.Run(ctx, s.Server.Server, OwnerCommands("application", uuid, nil, nil, "{{json .}}"), remote.Opts{})
	if err != nil {
		return nil, err
	}
	containers, err := parseContainers(out.Text, pullRequest, all)
	if err != nil {
		return nil, fmt.Errorf("cannot read the container list of %s: %w", uuid, err)
	}
	return containers, nil
}

func parseContainers(text string, pullRequest int64, all bool) ([]Container, error) {
	var containers []Container
	seen := map[string]bool{}
	for line := range strings.SplitSeq(text, "\n") {
		// A warning or a login banner is no container. PHP drops the whole list for such a line, so a stop leaves the containers.
		if line = strings.TrimSpace(line); !strings.HasPrefix(line, "{") {
			continue
		}
		var c Container
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			// A cut line hides a container, and "nothing runs" is the wrong answer for the callers that stop or replace containers.
			return nil, err
		}
		if c.ID == "" || seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		previews := previewIDs(c.Labels)
		if all || len(previews) == 0 && pullRequest == 0 || pullRequest != 0 && previews[pullRequest] {
			containers = append(containers, c)
		}
	}
	return containers, nil
}

var previewLabel = "coolify.pullRequestId="

func previewIDs(labels string) map[int64]bool {
	ids := map[int64]bool{}
	for label := range strings.SplitSeq(labels, ",") {
		if value, ok := strings.CutPrefix(label, previewLabel); ok {
			digits := value[:len(value)-len(strings.TrimLeft(value, "0123456789"))]
			if id, err := strconv.ParseInt(digits, 10, 64); err == nil && id != 0 {
				ids[id] = true
			}
		}
	}
	return ids
}
