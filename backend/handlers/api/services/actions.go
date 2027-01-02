package services

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/lifecycle"
	"app/models"
)

// Start pulls the images and starts all containers of a service.
func Start(c *apiwrite.Call) (*apiwrite.Response, error) {
	service, _, err := findFor(c, "deploy")
	if err != nil {
		return nil, err
	}
	model, err := models.Of[models.Service](service.Record)
	if err != nil {
		return nil, err
	}
	activity, err := lifecycle.StartService(c, model)
	if err != nil {
		return nil, refused(err)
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
	pull := in.Boolean("latest", false)
	model, err := models.Of[models.Service](service.Record)
	if err != nil {
		return nil, err
	}
	activity, err := lifecycle.RestartService(c, model, pull)
	if err != nil {
		return nil, refused(err)
	}
	if err := audit(c, "restarted", service.Record, "pull_latest", pull, "activity_id", activity); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("message", "Service restarting request queued.", "activity_id", activity))
}

// refused answers a refused start or stop with 400.
func refused(err error) error {
	if refusal, ok := errors.AsType[*lifecycle.Refusal](err); ok {
		return apiwrite.FailMessage(400, refusal.Message)
	}
	return lifecycle.ServerFailure(err)
}

// Stop queues the stop of all containers of a service.
func Stop(c *apiwrite.Call) (*apiwrite.Response, error) {
	service, in, err := findFor(c, "stop")
	if err != nil {
		return nil, err
	}
	cleanup := in.Boolean("docker_cleanup", true)
	model, err := models.Of[models.Service](service.Record)
	if err != nil {
		return nil, err
	}
	if err := lifecycle.StopService(c.Unit, model, lifecycle.StopOptions{DockerCleanup: cleanup}); err != nil {
		return nil, refused(err)
	}
	if err := audit(c, "stopped", service.Record, "docker_cleanup", cleanup); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Service stopping request queued.")
}
