// Package apiwritelife ports the actions that start, stop, deploy and inspect
// applications: parts of ApplicationsController, DeployController and
// ApplicationPreviewsController.
package apiwritelife

import (
	"net/http"

	"app/internal/apiwrite"
	"app/internal/deployqueue"
	"app/internal/handoff"
)

func application(c *apiwrite.Call, ability string) (*apiwrite.Resource, error) {
	app, err := c.Find("application", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	return app, c.Authorize(ability, app)
}

// queue admits a deployment through the API with a new UUID.
func queue(c *apiwrite.Call, r deployqueue.Request) (deployqueue.Result, string, error) {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return deployqueue.Result{}, "", err
	}
	r.UUID, r.API = uuid, true
	result, err := deployqueue.Queue(c.Unit, r)
	return result, uuid, err
}

func Start(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	force, instant := in.Boolean("force", false), in.Boolean("instant_deploy", false)
	app, err := application(c, "deploy")
	if err != nil {
		return nil, err
	}
	result, uuid, err := queue(c, deployqueue.Request{Application: app.Record, Force: force, SkipLimits: instant})
	if err != nil {
		return nil, err
	}
	if answer := refused(result); answer != nil {
		return answer, nil
	}
	if err := c.Audit("api.application.deployed", auditContext(c, app, "deployment_uuid", uuid, "force_rebuild", force, "instant_deploy", instant)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("message", "Deployment request queued.", "deployment_uuid", uuid))
}

func Restart(c *apiwrite.Call) (*apiwrite.Response, error) {
	app, err := application(c, "deploy")
	if err != nil {
		return nil, err
	}
	result, uuid, err := queue(c, deployqueue.Request{Application: app.Record, RestartOnly: true})
	if err != nil {
		return nil, err
	}
	if answer := refused(result); answer != nil {
		return answer, nil
	}
	if err := c.Audit("api.application.restarted", auditContext(c, app, "deployment_uuid", uuid)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("message", "Restart request queued.", "deployment_uuid", uuid))
}

func refused(result deployqueue.Result) *apiwrite.Response {
	switch result.Status {
	case deployqueue.StatusFull:
		return &apiwrite.Response{Status: http.StatusTooManyRequests, Body: apiwrite.M("message", result.Message)}
	case deployqueue.StatusSkipped:
		return &apiwrite.Response{Status: http.StatusOK, Body: apiwrite.M("message", result.Message, "deployment_uuid", nullable(result.UUID))}
	}
	return nil
}

func Stop(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	app, err := application(c, "deploy")
	if err != nil {
		return nil, err
	}
	cleanup := in.Boolean("docker_cleanup", true)
	c.Dispatch(handoff.Job{Class: `App\Actions\Application\StopApplication`, Args: handoff.Args{
		"application": handoff.Model("Application", app.ID()), "previewDeployments": false, "dockerCleanup": cleanup,
	}})
	if err := c.Audit("api.application.stopped", auditContext(c, app, "docker_cleanup", cleanup)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Application stopping request queued.")
}

func auditContext(c *apiwrite.Call, app *apiwrite.Resource, more ...any) *apiwrite.Map {
	return apiwrite.M(append([]any{"team_id", c.P.TeamID, "application_uuid", app.UUID(), "application_name", app.Get("name")}, more...)...)
}

func nullable(text string) any {
	if text == "" {
		return nil
	}
	return text
}
