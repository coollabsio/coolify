package services

import (
	"strings"

	"app/internal/apiview"
	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/handoff"
	"app/internal/services"
)

// Start pulls the images and starts all containers of a service.
func Start(c *apiwrite.Call) (*apiwrite.Response, error) {
	service, _, err := findFor(c, "deploy")
	if err != nil {
		return nil, err
	}
	status, starting, err := statusOf(c, service.Record)
	if err != nil {
		return nil, err
	}
	if strings.Contains(status, "running") {
		return nil, apiwrite.FailMessage(400, "Service is already running.")
	}
	if starting {
		return nil, inProgress
	}
	activity, err := services.RunStart(c, service.Record, true, false)
	if err != nil {
		return nil, err
	}
	if err := audit(c, "deployed", service.Record, "activity_id", activity); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("message", "Service starting request queued.", "activity_id", activity))
}

// Restart stops all containers of a service and starts them again.
func Restart(c *apiwrite.Call) (*apiwrite.Response, error) {
	service, in, err := findFor(c, "deploy")
	if err != nil {
		return nil, err
	}
	if starting, err := databaseops.LatestRunning(c.Unit, service.UUID()); err != nil {
		return nil, err
	} else if starting {
		return nil, inProgress
	}
	pull := in.Boolean("latest", false)
	activity, err := services.RunStart(c, service.Record, pull, true)
	if err != nil {
		return nil, err
	}
	if err := audit(c, "restarted", service.Record, "pull_latest", pull, "activity_id", activity); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("message", "Service restarting request queued.", "activity_id", activity))
}

var inProgress = apiwrite.FailMessage(400, "There is a deployment in progress.")

func statusOf(c *apiwrite.Call, service *apiwrite.Record) (status string, starting bool, err error) {
	if starting, err = databaseops.LatestRunning(c.Unit, service.UUID()); err != nil {
		return "", false, err
	}
	status, err = apiview.ServiceStatus(c.Ctx, c.DB, c.P, service.UUID(), starting)
	return status, starting, err
}

// Stop queues the stop of all containers of a service.
func Stop(c *apiwrite.Call) (*apiwrite.Response, error) {
	service, in, err := findFor(c, "stop")
	if err != nil {
		return nil, err
	}
	status, _, err := statusOf(c, service.Record)
	if err != nil {
		return nil, err
	}
	if strings.Contains(status, "stopped") || strings.Contains(status, "exited") {
		return nil, apiwrite.FailMessage(400, "Service is already stopped.")
	}
	cleanup := in.Boolean("docker_cleanup", true)
	c.Dispatch(handoff.Job{Class: `App\Actions\Service\StopService`, Args: handoff.Args{
		"service": model(service.Record), "deleteConnectedNetworks": false, "dockerCleanup": cleanup}})
	if err := audit(c, "stopped", service.Record, "docker_cleanup", cleanup); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Service stopping request queued.")
}
