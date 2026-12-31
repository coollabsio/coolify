package clusterapplications

import (
	"errors"
	"fmt"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodebuild"
	"app/internal/nodepreview"
	"app/internal/nodestack"
	"app/internal/workload"
	"app/models"
)

// Deploy starts a deployment of the current configuration.
func Deploy(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Deploy)
	if err != nil {
		return nil, err
	}
	c.SlowReply(slowTime)
	if err := c.Commit(); err != nil {
		return nil, err
	}
	deployment, err := nodebuild.Deploy(c.Ctx, c.Acting(), clusternode.Link(), found, c.P, &c.P.UserID)
	if err != nil {
		return nil, answer(err)
	}
	if build := deployment.Build; build != nil {
		message := "Build of " + found.Name + " queued. Coolify deploys it when the build ends."
		if deployment.Again {
			message = "A build of " + found.Name + " runs already. Coolify deploys it when the build ends."
		}
		return apiwrite.JSON(200, apiwrite.M("message", message, "deployment_uuid", nil, "build_uuid", build.UUID))
	}
	if deployment.Queued {
		// The operation is the running one. The deployment of this request gets its own when that one ends.
		return apiwrite.JSON(200, apiwrite.M("message", "Deployment of "+found.Name+" queued. It starts after the running operation.", "deployment_uuid", nil, "build_uuid", nil))
	}
	return apiwrite.JSON(200, apiwrite.M("message", "Deployment of "+found.Name+" queued.", "deployment_uuid", deployment.Operation.UUID, "build_uuid", nil))
}

// DeployByUUID is the part of /api/v1/deploy for an application on a cluster, for example from its deploy webhook. found is false when
// the token cannot see such an application. message tells the result, also when the deployment did not start.
func DeployByUUID(c *apiwrite.Call, uuid string, pullRequest int64, dockerTag bool) (message string, deployment any, found bool, err error) {
	enabled, err := clusternode.Enabled(c.Ctx)
	if err != nil || !enabled {
		return "", nil, false, err
	}
	w, err := models.FirstOwned[models.NodeWorkload](c.Ctx, c.P.TeamID, "", "uuid=$2 AND "+isApplication, uuid)
	if err != nil || w == nil {
		return "", nil, false, err
	}
	visible, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Read, w.ID)
	if err != nil || !visible {
		return "", nil, false, err
	}
	message, deployment, err = deployWorkload(c, w, pullRequest, dockerTag)
	return message, deployment, true, err
}

func deployWorkload(c *apiwrite.Call, w *models.NodeWorkload, pullRequest int64, dockerTag bool) (message string, deployment any, err error) {
	allowed, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Deploy, w.ID)
	switch {
	case err != nil:
		return "", nil, err
	case !allowed:
		return "Unauthorized to deploy this application.", nil, nil
	case dockerTag:
		return "Cluster applications do not support docker_tag.", nil, nil
	case pullRequest != 0:
		return deployPreview(c, w, pullRequest)
	}
	c.SlowReply(slowTime)
	if err := c.Commit(); err != nil {
		return "", nil, err
	}
	deployed, err := nodebuild.Deploy(c.Ctx, c.Acting(), clusternode.Link(), w, c.P, &c.P.UserID)
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return refusal.Message, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	message = "Application " + w.Name + " deployment queued."
	switch {
	case deployed.Again:
		return "A build of this application is already running.", deployed.Build.UUID, nil
	case deployed.Build != nil:
		deployment = deployed.Build.UUID
	case deployed.Queued:
		return "Application " + w.Name + " deployment queued. It starts after the running operation.", nil, nil
	case !deployed.Created:
		return "This application already has an active operation.", nil, nil
	default:
		deployment = deployed.Operation.UUID
	}
	return message, deployment, c.Audit("api.deployment.triggered", apiwrite.M("resource_type", "cluster-application",
		"workload_uuid", w.UUID, "workload_name", w.Name, "deployment_uuid", deployment))
}

func deployPreview(c *apiwrite.Call, w *models.NodeWorkload, pullRequest int64) (message string, deployment any, err error) {
	ref, err := nodepreview.ManualRef(w, pullRequest)
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return refusal.Message, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	c.SlowReply(slowTime)
	if err := c.Commit(); err != nil {
		return "", nil, err
	}
	deployed, err := nodepreview.Deploy(c.Ctx, c.Acting(), w, nodepreview.DeployOptions{PullRequestID: pullRequest, Ref: ref, Actor: c.P, Requester: &c.P.UserID})
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok && refusal.Denied {
		return "Unauthorized to create a preview of this application.", nil, nil
	}
	if reason := nodepreview.Reason(err); err != nil && reason != "" {
		return reason, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	message = fmt.Sprintf("Preview of pull request #%d of %s queued.", pullRequest, w.Name)
	if !deployed.BuildCreated {
		message = fmt.Sprintf("A build of pull request #%d is already running.", pullRequest)
	}
	return message, deployed.Build.UUID, c.Audit("api.deployment.triggered", apiwrite.M("resource_type", "cluster-application",
		"workload_uuid", w.UUID, "workload_name", w.Name, "pull_request_id", pullRequest, "deployment_uuid", deployed.Build.UUID))
}

// DeployTag deploys the applications, databases and stacks of a tag that the token can see. A tagged service deploys its stack.
func DeployTag(c *apiwrite.Call, tag int64) (messages, details []any, err error) {
	list, stacks, err := nodestack.TaggedTargets(c.Ctx, c.P.TeamID, tag)
	if err != nil {
		return nil, nil, err
	}
	for _, w := range list {
		visible, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Read, w.ID)
		if err != nil {
			return nil, nil, err
		}
		if !visible {
			continue
		}
		message, deployment, err := deployWorkload(c, w, 0, false)
		if err != nil {
			return nil, nil, err
		}
		messages = append(messages, message)
		if deployment != nil {
			details = append(details, apiwrite.M("resource_uuid", w.UUID, "deployment_uuid", deployment))
		}
	}
	for _, stack := range stacks {
		visible, err := clusternode.AllowsStack(c.Ctx, c.P, clusternode.Read, stack.ID)
		if err != nil {
			return nil, nil, err
		}
		if !visible {
			continue
		}
		message, err := deployTaggedStack(c, stack)
		if err != nil {
			return nil, nil, err
		}
		messages = append(messages, message)
	}
	return messages, details, nil
}

func deployTaggedStack(c *apiwrite.Call, stack *models.NodeStack) (string, error) {
	allowed, err := clusternode.AllowsStack(c.Ctx, c.P, clusternode.Deploy, stack.ID)
	if err != nil {
		return "", err
	}
	if !allowed {
		return "Unauthorized to deploy the stack " + stack.Name + ".", nil
	}
	_, err = nodestack.Deploy(c.Unit, stack.ID, &c.P.UserID)
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return stack.Name + ": " + refusal.Message, nil
	}
	if err != nil {
		return "", err
	}
	return "Deployment of " + stack.Name + " queued.", c.Commit()
}
