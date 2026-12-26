// Package deployresource deploys one application, or starts one service or database, for the pages and the API.
package deployresource

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"app/internal/apiwrite"
	"app/internal/apiwriteservices"
	"app/internal/compose"
	"app/internal/databaseops"
	"app/internal/deployqueue"
	"app/internal/previews"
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

func NullableUUID(text string) any {
	if text == "" {
		return nil
	}
	return text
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
		Tag         any // docker_tag: nil or string
		gitType     any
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
			return result, errors.New("only an application has previews")
		}
		if target.Text("build_pack") == "dockerimage" && !allowed {
			return outcome{Message: "Unauthorized to deploy this application."}, nil
		}
		preview, refused, err := previewFor(c, target, o)
		if err != nil || refused != "" {
			return outcome{Message: refused}, err
		}
		o.gitType = preview.Get("git_type")
		if target.Text("build_pack") == "dockerimage" {
			o.Tag = preview.Get("docker_registry_image_tag")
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
func previewFor(c *apiwrite.Call, app *apiwrite.Resource, o Options) (preview *apiwrite.Record, refused string, err error) {
	preview, err = previews.Find(c.Unit, app.Record, o.PullRequest)
	if err != nil {
		return nil, "", err
	}
	if app.Text("build_pack") == "dockerimage" && o.Tag != nil && (preview == nil || preview.Get("docker_registry_image_tag") != o.Tag) {
		allowed := c.P.HasAbility("write")
		if allowed {
			if err := c.Authorize("update", app); apiwrite.IsDenied(err) {
				allowed = false
			} else if err != nil {
				return nil, "", err
			}
		}
		if !allowed {
			return nil, "Missing required permissions: write. Opening a preview or changing its docker tag needs the write permission.", nil
		}
		if preview != nil {
			if err := preview.Set("docker_registry_image_tag", o.Tag); err != nil {
				return nil, "", err
			}
			return preview, "", c.Save(preview)
		}
		preview, err = c.Create("application_preview", apiwrite.M("application_id", app.ID(), "pull_request_id", o.PullRequest, "pull_request_html_url", "", "docker_registry_image_tag", o.Tag))
		if err != nil {
			return nil, "", err
		}
		return preview, "", previews.GenerateDomain(c.Unit, app.Record, preview, compose.PreviewDomains{})
	}
	if preview == nil {
		return nil, fmt.Sprintf("Pull request %d not found for this resource.", o.PullRequest), nil
	}
	return preview, "", nil
}

func deployApplication(c *apiwrite.Call, app *apiwrite.Resource, o Options) (outcome, error) {
	if o.Tag != nil && app.Text("build_pack") != "dockerimage" {
		return outcome{Message: "docker_tag can only be used with Docker Image applications."}, nil
	}
	result, uuid, err := Queue(c, deployqueue.Request{
		Application: app.Record, PullRequest: o.PullRequest, Force: o.Force, GitType: o.gitType, ImageTag: o.Tag, CancelPrevious: o.Cancel,
	})
	if apiwrite.IsDenied(err) {
		// The other resources of the request can still start.
		return outcome{Message: deployqueue.BuildServerMessage}, nil
	}
	if err != nil {
		return outcome{}, err
	}
	switch result.Status {
	case deployqueue.StatusFull:
		return outcome{Message: result.Message, Full: true}, nil
	case deployqueue.StatusSkipped:
		return outcome{Message: result.Message, Deployment: NullableUUID(result.UUID)}, nil
	}
	return outcome{Message: "Application " + app.Text("name") + " deployment queued.", Deployment: uuid},
		c.Audit("api.deployment.triggered", apiwrite.M("resource_type", "application", "application_uuid", app.UUID(), "application_name", app.Get("name"),
			"deployment_uuid", uuid, "force_rebuild", o.Force, "pull_request_id", o.PullRequest))
}

func startService(c *apiwrite.Call, service *apiwrite.Resource) (outcome, error) {
	starting, err := databaseops.LatestRunning(c.Unit, service.UUID())
	if err != nil {
		return outcome{}, err
	}
	if starting {
		return outcome{Message: "There is a deployment in progress."}, nil
	}
	// A start writes files over SSH, and it must finish when the client disconnects.
	c.SlowReply(time.Hour)
	if err := c.Detach(); err != nil {
		return outcome{}, err
	}
	activity, err := apiwriteservices.StartNow(c, service.Record)
	if err != nil {
		return outcome{}, err
	}
	return outcome{Message: "Service " + service.Text("name") + " started. It could take a while, be patient.", Activity: activity},
		c.Audit("api.service.deployed", apiwrite.M("team_id", c.P.TeamID, "service_uuid", service.UUID(), "service_name", service.Get("name"), "activity_id", activity))
}

func startDatabase(c *apiwrite.Call, database *apiwrite.Resource) (outcome, error) {
	reason, err := databaseops.PrerequisiteError(c.Unit, database.Record)
	if err != nil || reason != "" {
		return outcome{Message: reason}, err
	}
	token, err := databaseops.Reserve(c.Unit, database.UUID())
	if err != nil {
		return outcome{}, err
	}
	if token == "" {
		return outcome{Message: databaseops.InProgress}, nil
	}
	databaseops.DispatchReserved(c.Unit, `App\Actions\Database\StartDatabase`, database.Record, token)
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
