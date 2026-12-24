package stopping

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"app/internal/handoff"
	"app/internal/remote"
)

// Application is an application with what StopApplication reads.
type Application struct {
	Resource
	BuildPack   string
	Additional  []*Server // additional_servers
	GracePeriod int       // stopGracePeriodSeconds()
}

// ApplicationOptions are the arguments of StopApplication::handle(). The zero value removes the containers and
// resets the restart count, and leaves the previews and the unused images alone.
type ApplicationOptions struct {
	Previews         bool
	DockerCleanup    bool
	KeepRestartCount bool
	KeepContainers   bool
}

// ServerErrors are the errors of a stop by server, in the order of the servers.
type ServerErrors struct {
	Servers  []*Server
	Messages []string
}

// Take removes the error of one server.
func (e *ServerErrors) Take(server int64) string {
	for i, s := range e.Servers {
		if s.ID == server {
			message := e.Messages[i]
			e.Servers = append(e.Servers[:i:i], e.Servers[i+1:]...)
			e.Messages = append(e.Messages[:i:i], e.Messages[i+1:]...)
			return message
		}
	}
	return ""
}

func (e *ServerErrors) String() string { return strings.Join(e.Messages, " ") }

// GracePeriod is stopGracePeriodSeconds() for the stop_grace_period column.
func GracePeriod(setting int64) int {
	if setting >= 1 && setting <= 3600 {
		return int(setting)
	}
	return 30
}

// LoadApplication reads an application, also one in the trash. It returns nil when the row is gone.
func LoadApplication(ctx context.Context, d Deps, id int64) (*Application, error) {
	r, err := LoadResource(ctx, d.DB, "Application", id, nil)
	if err != nil || r == nil {
		return nil, err
	}
	a := &Application{Resource: *r}
	var grace int64
	if err := d.DB.QueryRowContext(ctx, `SELECT a.build_pack, coalesce(s.stop_grace_period, 0) FROM applications a
 LEFT JOIN application_settings s ON s.application_id=a.id WHERE a.id=$1 ORDER BY s.id LIMIT 1`, id).Scan(&a.BuildPack, &grace); err != nil {
		return nil, err
	}
	a.GracePeriod = GracePeriod(grace)
	rows, err := d.DB.QueryContext(ctx, `SELECT s.id FROM additional_destinations p JOIN servers s ON s.id=p.server_id
 WHERE p.application_id=$1 AND s.deleted_at IS NULL ORDER BY p.id`, id)
	if err != nil {
		return nil, err
	}
	ids, err := scanIDs(rows)
	if err != nil {
		return nil, err
	}
	for _, server := range ids {
		s, err := LoadServer(ctx, d.DB, server, false)
		if err != nil {
			return nil, err
		}
		if s != nil {
			a.Additional = append(a.Additional, s)
		}
	}
	return a, nil
}

// Application is StopApplication::stopOnEachServer(). The result has an entry for each server where the stop failed.
func (d Deps) Application(ctx context.Context, a *Application, o ApplicationOptions) (*ServerErrors, error) {
	if err := d.expectStop(ctx, a.Class, a.ID, a.GracePeriod); err != nil {
		return nil, err
	}
	if err := d.startProgress(ctx, &a.Resource, a.GracePeriod); err != nil {
		return nil, err
	}
	present := o.KeepContainers
	errs := &ServerErrors{}
	// PHP calls isFunctional() on a missing main server, which is an Error that nothing here catches.
	if a.Server == nil {
		return nil, ErrNoServer
	}
	for _, s := range append([]*Server{a.Server}, a.Additional...) {
		if d.Functional(s.Server) && s.IsSwarm() {
			present = false
		}
		messages, err := d.stopApplicationOn(ctx, a, s, o)
		if err != nil {
			return nil, err
		}
		if len(messages) > 0 {
			errs.Servers = append(errs.Servers, s)
			errs.Messages = append(errs.Messages, strings.Join(messages, " "))
		}
	}
	d.finishProgress(ctx, &a.Resource)
	if len(errs.Servers) > 0 {
		log.Printf("failed to stop application %d on %d servers", a.ID, len(errs.Servers))
		if a.TeamID != nil {
			d.broadcast(ctx, "ApplicationStopFailed", handoff.Args{"teamId": *a.TeamID, "applicationUuid": a.UUID, "message": errs.String()})
		}
		return errs, nil
	}
	if err := d.applicationExited(ctx, a.ID, present, !o.KeepRestartCount); err != nil {
		return nil, err
	}
	d.statusChanged(ctx, a.TeamID)
	return errs, nil
}

// applicationExited is one update() in PHP. The status setter adds the health. The restart columns change only with reset.
func (d Deps) applicationExited(ctx context.Context, id int64, present, reset bool) error {
	_, err := d.DB.ExecContext(ctx, `UPDATE applications SET status='exited:unhealthy', container_present=$2::boolean,
 last_online_at=CASE WHEN status IS DISTINCT FROM 'exited:unhealthy' THEN $4::timestamp ELSE last_online_at END,
 restart_count=CASE WHEN $3::boolean THEN 0 ELSE restart_count END, last_restart_at=CASE WHEN $3::boolean THEN NULL ELSE last_restart_at END,
 last_restart_type=CASE WHEN $3::boolean THEN NULL ELSE last_restart_type END,
 restart_limit_reached=CASE WHEN $3::boolean THEN false ELSE restart_limit_reached END, updated_at=$4::timestamp
 WHERE id=$1 AND (status IS DISTINCT FROM 'exited:unhealthy' OR container_present IS DISTINCT FROM $2::boolean OR $3::boolean AND
 (restart_count IS DISTINCT FROM 0 OR last_restart_at IS NOT NULL OR last_restart_type IS NOT NULL OR restart_limit_reached IS DISTINCT FROM false))`,
		id, present, reset, d.Now().UTC().Format(time.DateTime))
	return err
}

// stopApplicationOn returns the messages of the failed steps. The error is only for a cancelled context.
func (d Deps) stopApplicationOn(ctx context.Context, a *Application, s *Server, o ApplicationOptions) (messages []string, err error) {
	caught := func(err error) ([]string, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return append(messages, err.Error()), nil
	}
	if !d.functional(s) {
		return []string{"Server " + s.Name + " is not functional."}, nil
	}
	if s.IsSwarm() {
		if err := d.run(ctx, s, "docker stack rm "+remote.Quote(a.UUID)); err != nil {
			return caught(err)
		}
		return nil, nil
	}
	containers, err := d.ApplicationContainers(ctx, s, a.UUID, 0, o.Previews)
	if err != nil {
		return caught(err)
	}
	for _, c := range containers {
		name := remote.Quote(c.Names)
		commands := []string{StopCommand(a.GracePeriod, name, s.DockerVersion)}
		if !o.KeepContainers {
			commands = append(commands, "docker rm -f "+name)
		}
		if err := d.run(ctx, s, commands...); err != nil {
			if messages, err = caught(err); err != nil {
				return nil, err
			}
		}
	}
	if !o.KeepContainers && a.BuildPack == "dockercompose" {
		if err := d.RemoveNetwork(ctx, a.UUID, s); err != nil {
			return caught(err)
		}
	}
	if o.DockerCleanup {
		if err := d.cleanupAfterStop(ctx, s); err != nil {
			return caught(err)
		}
	}
	return messages, nil
}

// ApplicationOnServer is StopApplicationOneServer: it stops the containers of an application on one of its servers. The
// first container that does not stop is an error.
func (d Deps) ApplicationOnServer(ctx context.Context, application, server int64) error {
	app, err := LoadApplication(ctx, d, application)
	if err != nil || app == nil {
		return err
	}
	if app.Server == nil {
		return ErrNoServer
	}
	if app.Server.IsSwarm() {
		return nil
	}
	target, err := LoadServer(ctx, d.DB, server, false)
	if err != nil {
		return err
	}
	if target == nil || !d.Functional(target.Server) {
		return fmt.Errorf("server %d is not functional", server)
	}
	containers, err := d.ApplicationContainers(ctx, target, app.UUID, 0, false)
	if err != nil {
		return err
	}
	for _, container := range containers {
		if container.Names == "" {
			continue
		}
		if _, err := d.Remote.Run(ctx, target.Server.Server, []string{
			StopCommand(app.GracePeriod, remote.Quote(container.Names), target.DockerVersion), RemoveCommand(container.Names),
		}, remote.Opts{}); err != nil {
			return err
		}
	}
	return nil
}

var errUnknownResource = errors.New("not a resource with a stop action")
