package apiwritedatabases

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/handoff"
)

const restartDatabase = `App\Actions\Database\RestartDatabase`

// find is queryDatabaseByUuidWithinTeam($request->uuid): a "uuid" field in the
// request replaces the one in the route. The access check comes after it.
func find(c *apiwrite.Call, in apiwrite.Input) (*apiwrite.Resource, error) {
	uuid := c.Param("uuid")
	if in.Has("uuid") {
		uuid = in.Text("uuid")
	}
	return c.Find("database", uuid)
}

func findFor(c *apiwrite.Call, ability string) (*apiwrite.Resource, apiwrite.Input, error) {
	in, err := c.All()
	if err != nil {
		return nil, in, err
	}
	database, err := find(c, in)
	if err != nil {
		return nil, in, err
	}
	return database, in, c.Authorize(ability, database)
}

func audit(c *apiwrite.Call, event string, database *apiwrite.Resource, more ...any) error {
	context := apiwrite.M("team_id", c.P.TeamID, "database_uuid", database.UUID(), "database_name", database.Get("name"), "database_type", databaseType(database.Record))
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
	if strings.Contains(status(database), "running") {
		return nil, apiwrite.FailMessage(400, "Database is already running.")
	}
	return queueStart(c, database, startDatabase, "api.database.started", "Database starting request queued.")
}

func Restart(c *apiwrite.Call) (*apiwrite.Response, error) {
	database, _, err := findFor(c, "deploy")
	if err != nil {
		return nil, err
	}
	return queueStart(c, database, restartDatabase, "api.database.restarted", "Database restarting request queued.")
}

func queueStart(c *apiwrite.Call, database *apiwrite.Resource, class, event, message string) (*apiwrite.Response, error) {
	token, refused, err := reserve(c, database)
	if err != nil || refused != nil {
		return refused, err
	}
	databaseops.DispatchReserved(c.Unit, class, database.Record, token)
	if err := audit(c, event, database); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, message)
}

// reserve checks that a start can work and reserves the database for it. A
// refusal is a reply that keeps the stale activities marked as failed.
func reserve(c *apiwrite.Call, database *apiwrite.Resource) (token string, refused *apiwrite.Response, err error) {
	reason, err := databaseops.PrerequisiteError(c.Unit, database.Record)
	if err != nil {
		return "", nil, err
	}
	if reason != "" {
		refused, err = apiwrite.Message(422, reason)
		return "", refused, err
	}
	token, err = databaseops.Reserve(c.Unit, database.UUID())
	if err == nil && token == "" {
		refused, err = apiwrite.Message(409, databaseops.InProgress)
	}
	return token, refused, err
}

func Stop(c *apiwrite.Call) (*apiwrite.Response, error) {
	database, in, err := findFor(c, "deploy")
	if err != nil {
		return nil, err
	}
	if s := status(database); strings.Contains(s, "stopped") || strings.Contains(s, "exited") {
		return nil, apiwrite.FailMessage(400, "Database is already stopped.")
	}
	cleanup := in.Boolean("docker_cleanup", true)
	c.Dispatch(handoff.Job{Class: `App\Actions\Database\StopDatabase`, Args: handoff.Args{"database": model(database.Record), "dockerCleanup": cleanup}})
	if err := audit(c, "api.database.stopped", database, "docker_cleanup", cleanup); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Database stopping request queued.")
}

func status(database *apiwrite.Resource) string { return apiwrite.String(database.Raw("status")) }

func Delete(c *apiwrite.Call) (*apiwrite.Response, error) {
	database, in, err := findFor(c, "delete")
	if err != nil {
		return nil, err
	}
	if database.Model.Type == "standalone_sqlite" {
		names, connected, err := connectedApplications(c, database)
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
