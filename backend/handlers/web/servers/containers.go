package servers

import (
	"net/http"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/remote"
	"app/internal/stopping"
	"app/internal/webaction"
	"app/internal/webauth"
)

func containerFailure(c *webauth.Context, err error) (*webauth.Response, error) {
	text, ok := webaction.Message(err)
	if !ok {
		return nil, err
	}
	return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", text))
}

// Unmanaged is ServerResourcesController::unmanaged(): the containers without the coolify.managed label.
func Unmanaged(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	rows, err := s.unmanaged(c)
	if err != nil {
		return containerFailure(c, err)
	}
	return c.JSON(http.StatusOK, inertia.P("containers", rows))
}

func (s *Server) unmanaged(c *webauth.Context) ([]inertia.Props, error) {
	containers, err := s.UnmanagedContainers(c)
	if err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, container := range containers {
		state := "unknown"
		if container.Has("State") {
			state = apiwrite.String(container.Get("State"))
		}
		out = append(out, inertia.P("id", apiwrite.String(container.Get("ID")), "name", apiwrite.String(container.Get("Names")), "image", apiwrite.String(container.Get("Image")),
			"state", state, "stateLabel", apiwrite.Headline(state)))
	}
	return out, nil
}

// UnmanagedContainers is Server::loadUnmanagedContainers(): the rows of docker ps.
func (s *Server) UnmanagedContainers(c *webauth.Context) ([]*apiwrite.Map, error) {
	if !s.Functional() {
		return nil, nil
	}
	listed, err := c.App.Write.Remote.Run(c, s.Server.Server, []string{"timeout -k 5s 30s docker ps -a --format '{{json .}}'"}, remote.Opts{Timeout: 45 * time.Second})
	if err != nil {
		return nil, err
	}
	var out []*apiwrite.Map
	for line := range strings.Lines(listed.Text) {
		container, _ := decoded(strings.TrimSpace(line)).(*apiwrite.Map)
		if container == nil || strings.Contains(apiwrite.String(container.Get("Labels")), "coolify.managed") {
			continue
		}
		out = append(out, container)
	}
	return out, nil
}

var (
	containerID      = apiwrite.PatternOf("CONTAINER_NAME_PATTERN")
	containerActions = map[string]string{"start": "Container started.", "stop": "Container stopped.", "restart": "Container restarted."}
)

// ContainerAction is ServerResourcesController::containerAction().
func ContainerAction(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	if err := s.Authorize(c); err != nil {
		return containerFailure(c, err)
	}
	id, _ := c.Input["id"].(string)
	if !containerID.Match(id) {
		return containerFailure(c, webaction.Refusal("Invalid container identifier."))
	}
	action, _ := c.Input["action"].(string)
	message := containerActions[action]
	if message == "" {
		return containerFailure(c, webaction.Refusal("Invalid container action."))
	}
	command := "docker " + action + " " + remote.Quote(id)
	if action == "stop" {
		command = stopping.StopCommand(0, remote.Quote(id), s.Setting("docker_version"))
	}
	if _, err := c.App.Write.Remote.Run(c, s.Server.Server, []string{command}, remote.Opts{}); err != nil {
		return containerFailure(c, err)
	}
	rows, err := s.unmanaged(c)
	if err != nil {
		return containerFailure(c, err)
	}
	return c.JSON(http.StatusOK, inertia.P("message", message, "containers", rows))
}
