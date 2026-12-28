package databases

import (
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/databases"
	"app/internal/handoff"
	"app/internal/lifecycle"
)

func findFor(c *apiwrite.Call, ability string) (*apiwrite.Resource, apiwrite.Input, error) {
	in, err := c.All()
	if err != nil {
		return nil, in, err
	}
	database, err := c.FindRouted("database")
	if err != nil {
		return nil, in, err
	}
	return database, in, c.Authorize(ability, database)
}

func audit(c *apiwrite.Call, event string, database *apiwrite.Resource, more ...any) error {
	context := apiwrite.M("team_id", c.P.TeamID, "database_uuid", database.UUID(), "database_name", database.Get("name"), "database_type", databases.TypeOf(database.Record))
	for i := 0; i < len(more); i += 2 {
		context.Set(more[i].(string), more[i+1])
	}
	return c.Audit(event, context)
}

func Start(c *apiwrite.Call) (*apiwrite.Response, error) {
	database, _, err := findFor(c, "deploy")
	if err != nil {
		return nil, err
	}
	return queueStart(c, database, lifecycle.StartDatabase, "api.database.started", "Database starting request queued.")
}

func Restart(c *apiwrite.Call) (*apiwrite.Response, error) {
	database, _, err := findFor(c, "deploy")
	if err != nil {
		return nil, err
	}
	return queueStart(c, database, lifecycle.RestartDatabase, "api.database.restarted", "Database restarting request queued.")
}

func queueStart(c *apiwrite.Call, database *apiwrite.Resource, queue func(*apiwrite.Unit, *apiwrite.Record) error, event, message string) (*apiwrite.Response, error) {
	if err := queue(c.Unit, database.Record); err != nil {
		return refused(err)
	}
	if err := audit(c, event, database); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, message)
}

// refused answers a refused start or stop. The reply keeps the old activities that the check marked as failed.
func refused(err error) (*apiwrite.Response, error) {
	refusal, ok := errors.AsType[*lifecycle.Refusal](err)
	if !ok {
		return nil, err
	}
	status := map[lifecycle.Reason]int{lifecycle.Already: 400, lifecycle.Busy: 409, lifecycle.Blocked: 422}[refusal.Reason]
	return apiwrite.Message(status, refusal.Message)
}

func Stop(c *apiwrite.Call) (*apiwrite.Response, error) {
	database, in, err := findFor(c, "deploy")
	if err != nil {
		return nil, err
	}
	cleanup := in.Boolean("docker_cleanup", true)
	if err := lifecycle.StopDatabase(c.Unit, database.Record, lifecycle.StopOptions{DockerCleanup: cleanup}); err != nil {
		return refused(err)
	}
	if err := audit(c, "api.database.stopped", database, "docker_cleanup", cleanup); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Database stopping request queued.")
}

func Delete(c *apiwrite.Call) (*apiwrite.Response, error) {
	database, in, err := findFor(c, "delete")
	if err != nil {
		return nil, err
	}
	if database.Model.Type == "standalone_sqlite" {
		names, connected, err := databases.ConnectedApplications(c, database, c.Sees)
		if err != nil {
			return nil, err
		}
		if connected {
			return nil, apiwrite.FailMessage(422, "This database volume is mounted by "+strings.Join(names, ", ")+". Remove those mounts before deleting the database.")
		}
	}
	if err := c.Delete(database.Record); err != nil {
		return nil, err
	}
	c.Dispatch(handoff.Job{Class: `App\Jobs\DeleteResourceJob`, Args: handoff.Args{
		"resource":                model(database.Record),
		"deleteVolumes":           in.Boolean("delete_volumes", true),
		"deleteConnectedNetworks": in.Boolean("delete_connected_networks", true),
		"deleteConfigurations":    in.Boolean("delete_configurations", true),
		"dockerCleanup":           in.Boolean("docker_cleanup", true),
		"deleteBackups":           in.Boolean("delete_backups", false),
	}})
	if err := audit(c, "api.database.deleted", database); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Database deletion request queued.")
}
