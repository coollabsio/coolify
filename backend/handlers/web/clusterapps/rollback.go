package clusterapps

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodebuild"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

// Rollback rolls a cluster application back to the image of an earlier deployment.
func Rollback(c *webauth.Context) (*webauth.Response, error) {
	var loaded *page
	var acting *apiwrite.Service
	var deployment *models.NodeOperation
	err := c.Write(func(u *apiwrite.Unit) error {
		p, err := open(c, u, c.Params["workload_uuid"])
		if err != nil {
			return err
		}
		if !p.owns(c.Params) {
			return webauth.Missing("NodeWorkload")
		}
		if err := p.need(clusternode.Deploy); err != nil {
			return err
		}
		in := p.Form()
		if errs := in.Validate(nil, apiwrite.F("deployment_uuid", "required", "string", "max:255")); errs.Any() {
			return webauth.Errors(errs)
		}
		if deployment, err = models.First[models.NodeOperation](u.Ctx, "",
			"node_workload_id=$1 AND command_type='workload.deploy.v1' AND uuid=$2 AND node_workload_revision_id IS NOT NULL",
			p.workload.ID, in.Text("deployment_uuid")); err != nil {
			return err
		}
		if deployment == nil {
			return webauth.Missing("NodeOperation")
		}
		loaded, acting = p, (&apiwrite.Call{Unit: u}).Acting()
		return nil
	})
	if err != nil {
		return nil, err
	}
	deployed, err := nodebuild.Rollback(c, acting, loaded.workload.ID, *deployment.NodeWorkloadRevisionID, &deployment.ID, loaded.access, &c.User.ID)
	if err != nil {
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			return toastError(c, refusal.Message)
		}
		return nil, err
	}
	if deployed.Build != nil {
		return c.JSON(200, inertia.P("redirect", loaded.link(buildRoute, "build_uuid", deployed.Build.UUID)))
	}
	if deployed.Queued {
		return c.JSON(200, inertia.P("toast", inertia.P("type", "info", "title", "Info",
			"description", "Rollback queued. It starts after the running operation.")))
	}
	return c.JSON(200, inertia.P("redirect", loaded.link(deploymentRoute, "deployment_uuid", deployed.Operation.UUID)))
}

func toastError(c *webauth.Context, text string) (*webauth.Response, error) {
	return c.JSON(200, inertia.P("toast", inertia.P("type", "error", "title", "Error", "description", phpvalue.EscapeHTML(text))))
}
