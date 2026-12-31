package clusterapplications

import (
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodebuild"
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
