package apiwritelife

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/apiwriteservices"
	"app/internal/compose"
	"app/internal/databaseops"
	"app/internal/deployqueue"
	"app/internal/previews"
)

const maxTargets = 100 // DeployController::MAX_DEPLOY_TARGETS

var literalTag = regexp.MustCompile(`\A[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}\z`)

// target is one resource of POST /deploy, and outcome is the answer for it.
type (
	options struct {
		force       bool
		pullRequest int64
		tag         any // docker_tag: nil or string
		gitType     any
		cancel      deployqueue.Cancel
	}
	outcome struct {
		message              string
		deployment, activity any
		full                 bool
	}
)

// Deploy starts the resources with the given UUIDs or tags. Each resource is
// committed before the next one, so an error keeps what was started before it.
func Deploy(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	refuse := func(message string) (*apiwrite.Response, error) { return nil, apiwrite.FailMessage(400, message) }
	uuids, tags := in.Get("uuid"), in.Get("tag")
	number := in.Get("pull_request_id")
	if !in.Has("pull_request_id") {
		number = in.Get("pr")
	}
	o := options{force: in.Boolean("force", false), pullRequest: max(apiwrite.Int(number), 0), cancel: deployqueue.CancelNone}
	if in.Has("cancel_previous") {
		o.cancel = deployqueue.Cancel(apiwrite.Lower(apiwrite.Trim(in.Text("cancel_previous"))))
	}
	if text := apiwrite.Trim(in.Text("docker_tag")); apiwrite.Bool(text) {
		o.tag = text
	}
	byUUID, byTag := apiwrite.Bool(uuids), apiwrite.Bool(tags)
	switch {
	case !slices.Contains([]deployqueue.Cancel{deployqueue.CancelNone, deployqueue.CancelQueued, deployqueue.CancelBuilding}, o.cancel):
		return refuse("cancel_previous must be one of: none, queued, building.")
	case o.pullRequest > math.MaxInt32:
		return refuse("pull_request_id must be between 1 and 2147483647.")
	case byUUID && byTag:
		return refuse("You can only use uuid or tag, not both.")
	case byTag && o.pullRequest != 0:
		return refuse("You can only use tag or pr, not both.")
	case o.tag != nil && !literalTag.MatchString(o.tag.(string)):
		return refuse("docker_tag must be a valid Docker tag: letters, digits, underscores, periods, and dashes, at most 128 characters.")
	case o.tag != nil && o.pullRequest == 0:
		return refuse("docker_tag requires pull_request_id.")
	case byTag:
		names, err := split(tags)
		if err != nil {
			return nil, err
		}
		if len(names) == 0 {
			return refuse("No TAGs provided.")
		}
		if len(names) > maxTargets {
			return refuse(fmt.Sprintf("Too many tags. Deploy at most %d tags in one request.", maxTargets))
		}
		return deployTags(c, names, o)
	case byUUID:
		names, err := split(uuids)
		if err != nil {
			return nil, err
		}
		if len(names) == 0 {
			return refuse("No UUIDs provided.")
		}
		if len(names) > maxTargets {
			return refuse(fmt.Sprintf("Too many UUIDs. Deploy at most %d resources in one request.", maxTargets))
		}
		return deployUUIDs(c, names, o)
	}
	return refuse("You must provide uuid or tag.")
}

// split is array_unique(array_filter(explode(',', $value))).
func split(value any) ([]string, error) {
	switch value.(type) {
	case string, bool, int, int64, float64:
	default:
		return nil, errors.New("uuid and tag must be text")
	}
	var names []string
	for name := range strings.SplitSeq(apiwrite.String(value), ",") {
		if apiwrite.Bool(name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names, nil
}

func deployUUIDs(c *apiwrite.Call, uuids []string, o options) (*apiwrite.Response, error) {
	deployments := []any{}
	for _, uuid := range uuids {
		target, err := findTarget(c, uuid)
		if err != nil {
			return nil, err
		}
		if target == nil {
			continue
		}
		result, err := deployTarget(c, target, o)
		if err != nil {
			return nil, err
		}
		if result.full {
			return queueFull(result.message), nil
		}
		shown := apiwrite.M("message", result.message, "resource_uuid", uuid)
		if result.deployment != nil {
			shown.Set("deployment_uuid", result.deployment)
		}
		if result.activity != nil {
			shown.Set("activity_id", result.activity)
		}
		deployments = append(deployments, shown)
	}
	if len(deployments) == 0 {
		return nil, apiwrite.FailMessage(404, "No resources found.")
	}
	return apiwrite.JSON(200, apiwrite.M("deployments", deployments))
}

// findTarget is getResourceByUuid(). It gives nil for a resource of another
// team and for one outside the grants of the token.
func findTarget(c *apiwrite.Call, uuid string) (*apiwrite.Resource, error) {
	for _, kind := range []string{"application", "service", "database"} {
		found, err := c.Find(kind, uuid)
		if !apiwrite.IsNotFound(err) {
			return found, err
		}
	}
	part, err := c.Load("service_database", "uuid=$1", uuid)
	if err != nil || part == nil {
		return nil, err
	}
	services, err := c.List("service", "id", "id=$1", part.Raw("service_id"))
	if err != nil || len(services) == 0 {
		return nil, err
	}
	service, err := c.Find("service", services[0].UUID())
	if apiwrite.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &apiwrite.Resource{Record: part, Project: service.Project, Environment: service.Environment}, nil
}

func deployTags(c *apiwrite.Call, names []string, o options) (*apiwrite.Response, error) {
	messages, details := []any{}, []any{}
	for _, name := range names {
		tags, err := c.List("tag", "id", "name=$1 AND team_id=$2", name, c.P.TeamID)
		if err != nil {
			return nil, err
		}
		if len(tags) == 0 {
			continue
		}
		found := false
		for _, kind := range []string{"application", "service"} {
			resources, err := c.List(kind, "id", "id IN (SELECT taggable_id FROM taggables WHERE tag_id=$1 AND taggable_type=$2)", tags[0].ID(), c.New(kind).Model.Class)
			if err != nil {
				return nil, err
			}
			for _, resource := range resources {
				target, err := c.Find(kind, resource.UUID())
				if apiwrite.IsNotFound(err) {
					continue
				}
				if err != nil {
					return nil, err
				}
				found = true
				result, err := deployTarget(c, target, o)
				if err != nil {
					return nil, err
				}
				if result.full {
					return queueFull(result.message), nil
				}
				if result.deployment != nil {
					details = append(details, apiwrite.M("resource_uuid", target.UUID(), "deployment_uuid", result.deployment))
				}
				if result.activity != nil {
					details = append(details, apiwrite.M("resource_uuid", target.UUID(), "activity_id", result.activity))
				}
				messages = append(messages, result.message)
			}
		}
		if !found {
			messages = append(messages, "No resources found for tag "+name+".")
		}
	}
	if len(messages) == 0 {
		return nil, apiwrite.FailMessage(404, "No resources found with this tag.")
	}
	body := apiwrite.M("message", messages)
	if len(details) > 0 {
		body.Set("details", details)
	}
	return apiwrite.JSON(200, body)
}

func deployTarget(c *apiwrite.Call, target *apiwrite.Resource, o options) (result outcome, err error) {
	allowed := c.P.Allows("deploy", target.Project, target.Environment, target.UUID())
	kind := target.Model.Type
	if o.pullRequest != 0 {
		if kind != "application" {
			return result, errors.New("only an application has previews")
		}
		if target.Text("build_pack") == "dockerimage" && !allowed {
			return outcome{message: "Unauthorized to deploy this application."}, nil
		}
		preview, refused, err := previewFor(c, target, o)
		if err != nil || refused != "" {
			return outcome{message: refused}, err
		}
		o.gitType = preview.Get("git_type")
		if target.Text("build_pack") == "dockerimage" {
			o.tag = preview.Get("docker_registry_image_tag")
		}
	}
	switch kind {
	case "application":
		if !allowed {
			return outcome{message: "Unauthorized to deploy this application."}, nil
		}
		result, err = deployApplication(c, target, o)
	case "service":
		if !allowed {
			return outcome{message: "Unauthorized to deploy this service."}, nil
		}
		result, err = startService(c, target)
	default:
		// A database of a service starts with its service.
		if kind == "service_database" || !allowed {
			return outcome{message: "Unauthorized to start this database."}, nil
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
func previewFor(c *apiwrite.Call, app *apiwrite.Resource, o options) (preview *apiwrite.Record, refused string, err error) {
	preview, err = previews.Find(c.Unit, app.Record, o.pullRequest)
	if err != nil {
		return nil, "", err
	}
	if app.Text("build_pack") == "dockerimage" && o.tag != nil && (preview == nil || preview.Get("docker_registry_image_tag") != o.tag) {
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
			if err := preview.Set("docker_registry_image_tag", o.tag); err != nil {
				return nil, "", err
			}
			return preview, "", c.Save(preview)
		}
		preview, err = c.Create("application_preview", apiwrite.M("application_id", app.ID(), "pull_request_id", o.pullRequest, "pull_request_html_url", "", "docker_registry_image_tag", o.tag))
		if err != nil {
			return nil, "", err
		}
		return preview, "", previews.GenerateDomain(c.Unit, app.Record, preview, compose.PreviewDomains{})
	}
	if preview == nil {
		return nil, fmt.Sprintf("Pull request %d not found for this resource.", o.pullRequest), nil
	}
	return preview, "", nil
}

func deployApplication(c *apiwrite.Call, app *apiwrite.Resource, o options) (outcome, error) {
	if o.tag != nil && app.Text("build_pack") != "dockerimage" {
		return outcome{message: "docker_tag can only be used with Docker Image applications."}, nil
	}
	result, uuid, err := queue(c, deployqueue.Request{
		Application: app.Record, PullRequest: o.pullRequest, Force: o.force, GitType: o.gitType, ImageTag: o.tag, CancelPrevious: o.cancel,
	})
	if apiwrite.IsDenied(err) {
		// The other resources of the request can still start.
		return outcome{message: deployqueue.BuildServerMessage}, nil
	}
	if err != nil {
		return outcome{}, err
	}
	switch result.Status {
	case deployqueue.StatusFull:
		return outcome{message: result.Message, full: true}, nil
	case deployqueue.StatusSkipped:
		return outcome{message: result.Message, deployment: nullable(result.UUID)}, nil
	}
	return outcome{message: "Application " + app.Text("name") + " deployment queued.", deployment: uuid},
		c.Audit("api.deployment.triggered", apiwrite.M("resource_type", "application", "application_uuid", app.UUID(), "application_name", app.Get("name"),
			"deployment_uuid", uuid, "force_rebuild", o.force, "pull_request_id", o.pullRequest))
}

func startService(c *apiwrite.Call, service *apiwrite.Resource) (outcome, error) {
	starting, err := databaseops.LatestRunning(c.Unit, service.UUID())
	if err != nil {
		return outcome{}, err
	}
	if starting {
		return outcome{message: "There is a deployment in progress."}, nil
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
	return outcome{message: "Service " + service.Text("name") + " started. It could take a while, be patient.", activity: activity},
		c.Audit("api.service.deployed", apiwrite.M("team_id", c.P.TeamID, "service_uuid", service.UUID(), "service_name", service.Get("name"), "activity_id", activity))
}

func startDatabase(c *apiwrite.Call, database *apiwrite.Resource) (outcome, error) {
	reason, err := databaseops.PrerequisiteError(c.Unit, database.Record)
	if err != nil || reason != "" {
		return outcome{message: reason}, err
	}
	token, err := databaseops.Reserve(c.Unit, database.UUID())
	if err != nil {
		return outcome{}, err
	}
	if token == "" {
		return outcome{message: databaseops.InProgress}, nil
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
	return outcome{message: "Database " + database.Text("name") + " started."},
		c.Audit("api.database.started", apiwrite.M("team_id", c.P.TeamID, "database_uuid", database.UUID(), "database_name", database.Get("name"), "database_type", database.Model.Class))
}
