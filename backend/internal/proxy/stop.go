package proxy

import (
	"context"
	"errors"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/stopping"
	"app/models"
)

// Stop is StopProxy. forceStop keeps the server checks from starting the proxy again.
func (p *Proxy) Stop(forceStop bool, timeout int, restarting bool) error {
	failure := p.stop(forceStop, timeout, restarting)
	cache, err := p.U.Cache()
	if err == nil {
		err = cache.Forget(p.U.Ctx, dashboardKey(p.State.ID))
	}
	if err != nil {
		return errors.Join(failure, err)
	}
	if !restarting {
		p.changed()
	}
	return errors.Join(failure, p.U.Commit())
}

func (p *Proxy) stop(forceStop bool, timeout int, restarting bool) error {
	name := container
	if p.State.IsSwarm() {
		name += "_traefik"
	}
	if err := p.save("status", "stopping"); err != nil {
		return err
	}
	if !restarting {
		p.updated(nil)
	}
	server, err := stopping.LoadServer(p.U.Ctx, p.U.DB, p.State.ID, true)
	if err != nil {
		return err
	}
	if server == nil {
		return remote.ErrServerNotFound
	}
	commands := []string{
		stopping.StopCommand(timeout, name, server.DockerVersion) + noFailure,
		"docker rm -f " + name + noFailure,
		// The sidecar must not outlive the proxy.
		"docker rm -f " + rotationContainer + noFailure,
	}
	if !p.State.IsSwarm() {
		commands = append(commands, "docker rm -f "+pageContainer+noFailure)
	}
	if _, err := p.run(true, append(commands,
		"# Wait for container to be fully removed",
		"for i in {1..10}; do",
		`    if ! docker ps -a --format "{{.Names}}" | grep -q "^`+name+`$"; then`,
		"        break",
		"    fi",
		"    sleep 1",
		"done",
	)...); err != nil {
		return err
	}
	return p.save("force_stop", forceStop, "status", "exited")
}

// Announce tells the browsers of the team to read the state of the proxy again.
func (p *Proxy) Announce() { p.updated(nil) }

// changed queues ProxyStatusChanged, whose listener is Changed.
func (p *Proxy) changed() {
	p.U.Dispatch(handoff.Job{Class: `App\Events\ProxyStatusChanged`, Args: handoff.Args{"data": p.eventData()}})
}

func (p *Proxy) eventData() *apiwrite.Map {
	return apiwrite.M("server_id", p.State.ID, "team_id", p.State.TeamID)
}

// Changed is ProxyStatusChangedNotification: it stores the state of the proxy container after a start or a stop, and
// writes the dynamic files of a running proxy. announce tells the browsers, or starts a job that does.
func (p *Proxy) Changed(ctx context.Context, files Files, announce func() error) error {
	if err := files.Env.Cache.Forget(ctx, transitionKey(p.State.UUID)); err != nil {
		return err
	}
	status, err := p.status(container)
	if err != nil {
		return err
	}
	if err := p.save("status", status); err != nil {
		return err
	}
	if err := p.U.Commit(); err != nil {
		return err
	}
	if status != "running" {
		p.updated(nil)
		if status == "created" {
			_, err = p.run(false, stopping.RemoveCommand(container))
		}
		return err
	}
	for _, write := range []func(context.Context) error{files.SetupDefaultRedirect, files.SetupMaintenancePages, files.SetupDashboard} {
		if err := write(ctx); err != nil {
			return err
		}
	}
	// The first of them stored its hash in the row.
	if err := models.Refresh(p.U.Ctx, p.Server); err != nil {
		return err
	}
	if err := p.save("force_stop", false); err != nil {
		return err
	}
	if p.kind() != Traefik {
		p.updated(nil)
		return nil
	}
	return announce()
}
