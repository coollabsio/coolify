package clusterapplications

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodebuild"
	"app/internal/workload"
	"app/models"
)

// Deploy starts a deployment of the current configuration.
func Deploy(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, err := find(c, clusternode.Deploy, isApplication)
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
	allowed, err := clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.Deploy, w.ID)
	switch {
	case err != nil:
		return "", nil, false, err
	case !allowed:
		return "Unauthorized to deploy this application.", nil, true, nil
	case dockerTag:
		return "Cluster applications do not support docker_tag.", nil, true, nil
	case pullRequest != 0:
		return "Cluster applications do not support pull requests in this version of Coolify yet.", nil, true, nil
	}
	c.SlowReply(slowTime)
	if err := c.Commit(); err != nil {
		return "", nil, true, err
	}
	deployed, err := nodebuild.Deploy(c.Ctx, c.Acting(), clusternode.Link(), w, c.P, &c.P.UserID)
	if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
		return refusal.Message, nil, true, nil
	}
	if err != nil {
		return "", nil, true, err
	}
	message = "Application " + w.Name + " deployment queued."
	switch {
	case deployed.Again:
		return "A build of this application is already running.", deployed.Build.UUID, true, nil
	case deployed.Build != nil:
		deployment = deployed.Build.UUID
	case deployed.Queued:
		return "Application " + w.Name + " deployment queued. It starts after the running operation.", nil, true, nil
	case !deployed.Created:
		return "This application already has an active operation.", nil, true, nil
	default:
		deployment = deployed.Operation.UUID
	}
	return message, deployment, true, c.Audit("api.deployment.triggered", apiwrite.M("resource_type", "cluster-application",
		"workload_uuid", w.UUID, "workload_name", w.Name, "deployment_uuid", deployment))
}
