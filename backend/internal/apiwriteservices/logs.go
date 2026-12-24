package apiwriteservices

import (
	"encoding/json"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/containerlogs"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
)

// containerLogs reads the logs with the secrets of the service removed.
func containerLogs(c *apiwrite.Call, server *serverstate.Server, service *apiwrite.Record, container string, timestamps bool) (*apiwrite.Response, error) {
	options, err := containerlogs.Parse(c)
	if err != nil {
		return nil, err
	}
	options.Timestamps = options.Timestamps && timestamps
	logs, err := containerlogs.Read(c.Ctx, c.DB, c.Remote, server, container, options, service, false)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("logs", logs))
}

// Logs is logs_by_uuid() of a service: the logs of one of its containers.
func Logs(c *apiwrite.Call) (*apiwrite.Response, error) {
	name := containerlogs.Query(c, "sub_service_name")
	if name == "" || name == "0" {
		return nil, apiwrite.FailMessage(400, "Sub service name is required.")
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	service, err := find(c, in)
	if err != nil {
		return nil, err
	}
	server, err := target{service: service}.server(c)
	if err != nil {
		return nil, err
	}
	if err := unlock(c); err != nil {
		return nil, err
	}
	var id string
	if !server.IsSwarm() {
		output, err := c.Remote.Run(c.Ctx, server.Server, stopping.OwnerCommands("service", service.UUID(), nil, nil, "{{json .}}"), remote.Opts{})
		if err != nil {
			return nil, err
		}
		id = containerNamed(output.Text, name+"-"+service.UUID())
	}
	if id == "" {
		return nil, apiwrite.NotFound("Container")
	}
	return containerLogs(c, server, service.Record, id, true)
}

// containerNamed finds the container with the label coolify.name in the output of docker ps.
func containerNamed(output, name string) string {
	id := ""
	for line := range strings.SplitSeq(output, "\n") {
		if line == "" || line == "0" {
			continue
		}
		var container struct{ ID, Labels string }
		if json.Unmarshal([]byte(line), &container) != nil {
			return "" // PHP drops the whole list.
		}
		label := ""
		for pair := range strings.SplitSeq(container.Labels, ",") {
			if key, value, ok := strings.Cut(pair, "="); ok && key == "coolify.name" {
				label = value
			}
		}
		if id == "" && label == name {
			id = container.ID
		}
	}
	return id
}

// Logs gives the logs of a part.
func (p Part) Logs() apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		part, err := p.find(c, "view")
		if err != nil {
			return nil, err
		}
		server, err := part.ready(c)
		if err != nil {
			return nil, err
		}
		if err := unlock(c); err != nil {
			return nil, err
		}
		container := part.Text("name") + "-" + part.service.UUID()
		state, err := c.Remote.Run(c.Ctx, server.Server, []string{"timeout -k 5s 20s docker inspect --format '{{json .}}' " + remote.Quote(container)},
			remote.Opts{IgnoreErrors: true, Timeout: 30 * time.Second})
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(state.Text, "{") || !json.Valid([]byte(state.Text)) {
			return nil, apiwrite.FailMessage(400, p.label+" container is not running.")
		}
		return containerLogs(c, server, part.service.Record, container, false)
	}
}

// unlock ends the transaction before slow commands and extends the time of the reply.
func unlock(c *apiwrite.Call) error {
	c.SlowReply(2 * time.Minute)
	return c.Commit()
}
