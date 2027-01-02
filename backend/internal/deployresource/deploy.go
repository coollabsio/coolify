// Package deployresource deploys one application, or starts one service or database, for the pages and the API.
package deployresource

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/deployqueue"
	"app/internal/lifecycle"
	"app/internal/phpvalue"
	"app/internal/previews"
	"app/internal/services"
	"app/models"
)

// Queue admits a deployment through the API with a new UUID.
func Queue(c *apiwrite.Call, r deployqueue.Request) (deployqueue.Result, string, error) {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return deployqueue.Result{}, "", err
	}
	r.UUID, r.API = uuid, true
	result, err := deployqueue.Queue(c.Unit, r)
	return result, uuid, err
}

// QueueFull is the 429 of the preview and deploy routes.
func QueueFull(message string) *apiwrite.Response {
	return &apiwrite.Response{Status: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"60"}}, Body: apiwrite.M("message", message)}
}

// target is one resource of POST /deploy, and outcome is the answer for it.
type (
	Options struct {
		Force       bool
		PullRequest int64
		Tag         *string // docker_tag
		gitType     *string
		Cancel      deployqueue.Cancel
	}
	outcome struct {
		Message              string
		Deployment, Activity any
		Full                 bool
	}
)

func Deploy(c *apiwrite.Call, target *apiwrite.Resource, o Options) (result outcome, err error) {
	allowed := c.P.Allows("deploy", target.Project, target.Environment, target.UUID())
	kind := target.Model.Type
	if o.PullRequest != 0 {
		if kind != "application" {
			return outcome{Message: fmt.Sprintf("Pull request %d not found for this resource.", o.PullRequest)}, nil
		}
		if target.Text("build_pack") == "dockerimage" && !allowed {
			return outcome{Message: "Unauthorized to deploy this application."}, nil
		}
		preview, refused, err := previewFor(c, target, o)
		if err != nil || refused != "" {
			return outcome{Message: refused}, err
		}
		o.gitType = preview.GitType
		if target.Text("build_pack") == "dockerimage" {
			o.Tag = preview.DockerRegistryImageTag
		}
	}
	switch kind {
	case "application":
		if !allowed {
			return outcome{Message: "Unauthorized to deploy this application."}, nil
		}
		result, err = deployApplication(c, target, o)
	case "service":
		if !allowed {
			return outcome{Message: "Unauthorized to deploy this service."}, nil
		}
		result, err = startService(c, target)
	default:
		// A database of a service starts with its service.
		if kind == "service_database" || !allowed {
			return outcome{Message: "Unauthorized to start this database."}, nil
		}
		result, err = startDatabase(c, target)
	}
	if err != nil {
		return result, err
	}
	return result, c.Commit()
}

// previewFor finds the preview of the pull request. A docker_tag opens or
// changes the preview of a Docker Image application, which needs write access.
func previewFor(c *apiwrite.Call, resource *apiwrite.Resource, o Options) (preview *models.ApplicationPreview, refused string, err error) {
	app, err := models.Of[models.Application](resource.Record)
	if err != nil {
		return nil, "", err
	}
	preview, err = previews.Find(c.Unit, app, o.PullRequest)
	if err != nil {
		return nil, "", err
	}
	if app.BuildPack == "dockerimage" && o.Tag != nil && (preview == nil || preview.DockerRegistryImageTag == nil || *preview.DockerRegistryImageTag != *o.Tag) {
		allowed := c.P.HasAbility("write")
		if allowed {
			if err := c.Authorize("update", resource); apiwrite.IsDenied(err) {
				allowed = false
			} else if err != nil {
				return nil, "", err
			}
		}
		if !allowed {
			return nil, "Missing required permissions: write. Opening a preview or changing its docker tag needs the write permission.", nil
		}
		if preview != nil {
			return preview, "", models.Update(c.Ctx, preview, apiwrite.M("docker_registry_image_tag", *o.Tag))
		}
		preview, err = models.Create[models.ApplicationPreview](c.Ctx, apiwrite.M("application_id", app.ID, "pull_request_id", o.PullRequest, "pull_request_html_url", "", "docker_registry_image_tag", *o.Tag))
		if err != nil {
			return nil, "", err
		}
		return preview, "", previews.GenerateDomain(c.Unit, app, preview, compose.PreviewDomains{})
	}
	if preview == nil {
		return nil, fmt.Sprintf("Pull request %d not found for this resource.", o.PullRequest), nil
	}
	return preview, "", nil
}

func deployApplication(c *apiwrite.Call, resource *apiwrite.Resource, o Options) (outcome, error) {
	app, err := models.Of[models.Application](resource.Record)
	if err != nil {
		return outcome{}, err
	}
	if o.Tag != nil && app.BuildPack != "dockerimage" {
		return outcome{Message: "docker_tag can only be used with Docker Image applications."}, nil
	}
	result, uuid, err := Queue(c, deployqueue.Request{
		Application: app, PullRequest: o.PullRequest, Force: o.Force, GitType: o.gitType, ImageTag: o.Tag, CancelPrevious: o.Cancel,
	})
	if apiwrite.IsDenied(err) {
		// The other resources of the request can still start.
		return outcome{Message: deployqueue.BuildServerMessage}, nil
	}
	if missing, ok := errors.AsType[*deployqueue.MissingImage](err); ok {
		return outcome{Message: missing.Message}, nil
	}
	if err != nil {
		return outcome{}, err
	}
	switch result.Status {
	case deployqueue.StatusFull:
		return outcome{Message: result.Message, Full: true}, nil
	case deployqueue.StatusSkipped:
		return outcome{Message: result.Message, Deployment: phpvalue.OrNil(result.UUID)}, nil
	}
	return outcome{Message: "Application " + app.Name + " deployment queued.", Deployment: uuid},
		c.Audit("api.deployment.triggered", apiwrite.M("resource_type", "application", "application_uuid", app.UUID, "application_name", app.Name,
			"deployment_uuid", uuid, "force_rebuild", o.Force, "pull_request_id", o.PullRequest))
}

func startService(c *apiwrite.Call, resource *apiwrite.Resource) (outcome, error) {
	service, err := models.Of[models.Service](resource.Record)
	if err != nil {
		return outcome{}, err
	}
	// A start writes files over SSH.
	c.SlowReply(time.Hour)
	activity, err := lifecycle.DeployService(c, service, services.Options{Pull: true})
	if refusal, ok := errors.AsType[*lifecycle.Refusal](err); ok {
		return outcome{Message: refusal.Message}, nil
	}
	if err != nil {
		return outcome{}, lifecycle.ServerFailure(err)
	}
	return outcome{Message: "Service " + service.Name + " started. It could take a while, be patient.", Activity: activity},
		c.Audit("api.service.deployed", apiwrite.M("team_id", c.P.TeamID, "service_uuid", service.UUID, "service_name", service.Name, "activity_id", activity))
}

func startDatabase(c *apiwrite.Call, database *apiwrite.Resource) (outcome, error) {
	if err := lifecycle.DeployDatabase(c.Unit, database.Record); err != nil {
		if refusal, ok := errors.AsType[*lifecycle.Refusal](err); ok {
			return outcome{Message: refusal.Message}, nil
		}
		return outcome{}, err
	}
	if database.Get("started_at") == nil {
		if err := database.Set("started_at", c.Now()); err != nil {
			return outcome{}, err
		}
	}
	if err := c.Save(database.Record); err != nil {
		return outcome{}, err
	}
	return outcome{Message: "Database " + database.Text("name") + " started."},
		c.Audit("api.database.started", apiwrite.M("team_id", c.P.TeamID, "database_uuid", database.UUID(), "database_name", database.Get("name"), "database_type", database.Model.Class))
}
