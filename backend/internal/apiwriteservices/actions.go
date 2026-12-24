package apiwriteservices

import (
	"strings"

	"app/internal/apiservices"
	"app/internal/apiwrite"
	"app/internal/handoff"
)

// Stop queues the stop of all containers of a service.
func Stop(c *apiwrite.Call) (*apiwrite.Response, error) {
	service, in, err := findFor(c, "stop")
	if err != nil {
		return nil, err
	}
	status, _, err := apiservices.Status(c.Ctx, c.DB, c.P, service.UUID())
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
