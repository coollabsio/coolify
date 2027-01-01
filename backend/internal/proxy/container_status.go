package proxy

import (
	"context"
	"time"

	"app/internal/remote"
	"app/internal/serverstate"
)

// ContainerStatus is getContainerStatus(): the state of a container, or of a service on a Swarm manager. It is "exited"
// when the command fails.
func ContainerStatus(ctx context.Context, runner *remote.Runner, server *serverstate.Server, name string) (string, error) {
	command, read := "docker inspect --format '{{json .}}' "+remote.Quote(name), containerState
	if server.IsSwarm() {
		command, read = "docker service ls --filter "+remote.Quote("name="+name)+" --format '{{json .}}' ", serviceState
	}
	out, err := runner.Run(ctx, server.Server, []string{"timeout -k 5s 20s " + command}, remote.Opts{IgnoreErrors: true, Timeout: 30 * time.Second})
	if err != nil {
		return "", err
	}
	return read(out.Text), nil
}
