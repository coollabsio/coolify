package deployments

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"

	"app/handlers/api/clusterapplications"
	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/deployresource"
	"app/internal/phpvalue"
	"app/models"
)

const maxTargets = 100 // DeployController::MAX_DEPLOY_TARGETS

var literalTag = regexp.MustCompile(`\A[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}\z`)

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
	o := deployresource.Options{Force: in.Boolean("force", false), PullRequest: max(apiwrite.Int(number), 0), Cancel: deployqueue.CancelNone}
	if in.Has("cancel_previous") {
		o.Cancel = deployqueue.Cancel(phpvalue.ASCIILower(phpvalue.StrTrim(in.Text("cancel_previous"))))
	}
	if text := phpvalue.StrTrim(in.Text("docker_tag")); apiwrite.Bool(text) {
		o.Tag = &text
	}
	byUUID, byTag := apiwrite.Bool(uuids), apiwrite.Bool(tags)
	switch {
	case !slices.Contains([]deployqueue.Cancel{deployqueue.CancelNone, deployqueue.CancelQueued, deployqueue.CancelBuilding}, o.Cancel):
		return refuse("cancel_previous must be one of: none, queued, building.")
	case o.PullRequest > math.MaxInt32:
		return refuse("pull_request_id must be between 1 and 2147483647.")
	case byUUID && byTag:
		return refuse("You can only use uuid or tag, not both.")
	case byTag && o.PullRequest != 0:
		return refuse("You can only use tag or pr, not both.")
	case o.Tag != nil && !literalTag.MatchString(*o.Tag):
		return refuse("docker_tag must be a valid Docker tag: letters, digits, underscores, periods, and dashes, at most 128 characters.")
	case o.Tag != nil && o.PullRequest == 0:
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

func deployUUIDs(c *apiwrite.Call, uuids []string, o deployresource.Options) (*apiwrite.Response, error) {
	deployments := []any{}
	for _, uuid := range uuids {
		target, err := findTarget(c, uuid)
		if err != nil {
			return nil, err
		}
		if target == nil {
			message, deployment, found, err := clusterapplications.DeployByUUID(c, uuid, o.PullRequest, o.Tag != nil)
			if err != nil {
				return nil, err
			}
			if found {
				shown := apiwrite.M("message", message, "resource_uuid", uuid)
				if deployment != nil {
					shown.Set("deployment_uuid", deployment)
				}
				deployments = append(deployments, shown)
			}
			continue
		}
		result, err := deployresource.Deploy(c, target, o)
		if err != nil {
			return nil, err
		}
		if result.Full {
			return deployresource.QueueFull(result.Message), nil
		}
		shown := apiwrite.M("message", result.Message, "resource_uuid", uuid)
		if result.Deployment != nil {
			shown.Set("deployment_uuid", result.Deployment)
		}
		if result.Activity != nil {
			shown.Set("activity_id", result.Activity)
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
	part, err := models.LoadOwned[models.ServiceDatabase](c.Ctx, c.P.TeamID, "uuid=$2", uuid)
	if err != nil || part == nil {
		return nil, err
	}
	services, err := models.List[models.Service](c.Ctx, "id", "id=$1", part.ServiceID)
	if err != nil || len(services) == 0 {
		return nil, err
	}
	service, err := c.Find("service", services[0].UUID)
	if apiwrite.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	record, err := models.Record(c.Ctx, part)
	if err != nil {
		return nil, err
	}
	return &apiwrite.Resource{Record: record, Project: service.Project, Environment: service.Environment}, nil
}

func deployTags(c *apiwrite.Call, names []string, o deployresource.Options) (*apiwrite.Response, error) {
	messages, details := []any{}, []any{}
	for _, name := range names {
		tags, err := models.ListOwned[models.Tag](c.Ctx, c.P.TeamID, "id", "name=$2", name)
		if err != nil {
			return nil, err
		}
		if len(tags) == 0 {
			continue
		}
		found := false
		for _, kind := range []string{"application", "service"} {
			resources, err := c.List(kind, "id", "id IN (SELECT taggable_id FROM taggables WHERE tag_id=$1 AND taggable_type=$2)", tags[0].ID, c.New(kind).Model.Class)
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
				result, err := deployresource.Deploy(c, target, o)
				if err != nil {
					return nil, err
				}
				if result.Full {
					return deployresource.QueueFull(result.Message), nil
				}
				if result.Deployment != nil {
					details = append(details, apiwrite.M("resource_uuid", target.UUID(), "deployment_uuid", result.Deployment))
				}
				if result.Activity != nil {
					details = append(details, apiwrite.M("resource_uuid", target.UUID(), "activity_id", result.Activity))
				}
				messages = append(messages, result.Message)
			}
		}
		clusterMessages, clusterDetails, err := clusterapplications.DeployTag(c, tags[0].ID)
		if err != nil {
			return nil, err
		}
		messages, details = append(messages, clusterMessages...), append(details, clusterDetails...)
		if !found && len(clusterMessages) == 0 {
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
