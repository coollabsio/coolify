package apiwriteservices

import (
	"errors"
	"strings"

	"app/internal/apiservices"
	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/handoff"
	"app/internal/jobs/deploysvc"
	"app/internal/live"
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
	activity, err := run(c, service.Record, true, false)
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
	activity, err := run(c, service.Record, pull, true)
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
	status, err = apiservices.Status(c.Ctx, c.DB, c.P, service.UUID(), starting)
	return status, starting, err
}

// run is StartService::run() in the request.
func run(c *apiwrite.Call, service *apiwrite.Record, pull, stopFirst bool) (int64, error) {
	queue, ok := c.Queue.(*handoff.Queue)
	if !ok {
		return 0, errors.New("no queue")
	}
	// The start uses its own transactions, so it must not wait for the rows of this one.
	if err := c.Commit(); err != nil {
		return 0, err
	}
	activity, err := deploysvc.Start(c.Ctx, &live.Deps{
		DB: c.Effects.Writer, Redis: c.Effects.Redis, CachePrefix: c.Effects.Prefix, Queue: queue, Remote: c.Remote,
		HTTP: c.HTTP, Write: c.Acting(), Key: c.Crypt, Now: c.Now, Instance: live.Instance{Cloud: c.Cloud},
	}, service.ID(), pull, stopFirst)
	if errors.Is(err, live.ErrRunInPHP) {
		return 0, apiwrite.FailMessage(501, "Go cannot start this service yet.")
	}
	return activity, err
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
