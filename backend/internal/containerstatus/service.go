package containerstatus

import (
	"context"
	"strings"
	"time"

	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
)

const (
	healthAttempts = 8 // ResourceStatusRefresher::HEALTH_WAIT_ATTEMPTS
	healthInterval = 2 * time.Second
)

// RefreshService is ResourceStatusRefresher::refreshService(): it stores the status of the containers of a service that just
// started, and waits a short time while the first health check runs.
func RefreshService(ctx context.Context, env *serverstate.Env, server *serverstate.Server, id int64) error {
	if !env.Functional(server) || server.IsSwarm() {
		return nil
	}
	loaded := &serverResources{}
	if err := loaded.loadServices(ctx, env.DB, server.ID); err != nil {
		return err
	}
	var service *Service
	for _, s := range loaded.services {
		if s.ID == id {
			service = s
		}
	}
	if service == nil {
		return nil
	}
	script := "container_ids=$({ " + strings.Join(stopping.OwnerCommands("service", service.UUID, nil, nil, "{{.ID}}"), "; ") +
		`; } | sort -u); [ -z "$container_ids" ] || docker container inspect $container_ids --format '{{json .}}'`
	for attempt := 1; ; attempt++ {
		out, err := env.Remote.Run(ctx, server.Server, []string{"sh -c " + remote.Quote(script)}, remote.Opts{IgnoreErrors: true})
		if err != nil {
			return err
		}
		starting := false
		statuses, order := map[*Resource]*containerStatuses{}, []*Resource{}
		for _, c := range decodeLines(out.Text) {
			starting = starting || c.path("State", "Health", "Status") == "starting"
			l := labelsOf(c.Labels())
			if l.oneOff() || !l.filled("com.docker.compose.service") {
				continue
			}
			_, part := l.part([]*Service{service})
			if part == nil {
				continue
			}
			if statuses[part] == nil {
				statuses[part], order = &containerStatuses{}, append(order, part)
			}
			statuses[part].put(l.text("com.docker.compose.service"), c.inspectedStatus())
		}
		for _, part := range order {
			if err := part.saveStatus(ctx, env, statuses[part].aggregate(service.compose)); err != nil {
				return err
			}
		}
		if !starting || attempt >= healthAttempts {
			return nil
		}
		if err := env.Remote.Sleep(ctx, healthInterval); err != nil {
			return err
		}
	}
}
