package applications

import (
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/containerlogs"
	"app/internal/stopping"
	"app/models"
)

func Logs(c *apiwrite.Call) (*apiwrite.Response, error) { return logs(c, false) }

func PreviewLogs(c *apiwrite.Call) (*apiwrite.Response, error) { return logs(c, true) }

func logs(c *apiwrite.Call, ofPreview bool) (*apiwrite.Response, error) {
	app, err := findApplication(c, "view")
	if err != nil {
		return nil, err
	}
	pullRequest := int64(0)
	if ofPreview {
		preview, err := preview(c, app)
		if err != nil {
			return nil, err
		}
		pullRequest = preview.PullRequestID
	}
	model, err := models.Of[models.Application](app.Record)
	if err != nil {
		return nil, err
	}
	server, err := application.ServerOf(c.Unit, model)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, stopping.ErrNoServer
	}
	c.SlowReply(2 * time.Minute)
	if err := c.Commit(); err != nil {
		return nil, err
	}
	containers, err := application.ContainersOf(c.Unit, server, model, pullRequest)
	if err != nil {
		return nil, err
	}
	if len(containers) == 0 {
		return nil, apiwrite.FailMessage(400, "Application is not running.")
	}
	var i int
	if name := containerlogs.Query(c, "service_name"); name != "" {
		if i = slices.IndexFunc(containers, func(container stopping.Container) bool { return composeService(container.Labels) == name }); i < 0 {
			return nil, apiwrite.FailMessage(404, "No container found for service_name '"+name+"'.")
		}
	} else {
		i = max(0, slices.IndexFunc(containers, func(container stopping.Container) bool { return container.State == "running" }))
	}
	options, err := containerlogs.Parse(c)
	if err != nil {
		return nil, err
	}
	text, err := containerlogs.Read(c.Ctx, c.Service, server.Server, containers[i].ID, options, app.Record, ofPreview)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("logs", text))
}

// composeService is the last label com.docker.compose.service, as in
// format_docker_labels_to_json().
func composeService(labels string) string {
	name := ""
	for label := range strings.SplitSeq(labels, ",") {
		if value, ok := strings.CutPrefix(label, "com.docker.compose.service="); ok {
			name = value
		}
	}
	return name
}
