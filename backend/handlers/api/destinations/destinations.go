package destinations

import (
	"cmp"
	"errors"

	"app/internal/apiwrite"
	"app/internal/destinations"
	"app/internal/serverstate"
	"app/internal/sqltext"
	"app/models"
)

const (
	standaloneDocker = "standalone_docker"
	swarmDocker      = "swarm_docker"
	networkTaken     = "A destination with this network already exists on the server."
)

// missing is the 404 of firstOrFail().
func missing(class string) error {
	return apiwrite.FailMessage(404, `No query results for model [App\Models\`+class+`].`)
}

func destinationType(destination *apiwrite.Record) string {
	if destination.Model.Type == swarmDocker {
		return "swarm"
	}
	return "standalone"
}

func Create(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	server, err := models.LoadOwned[models.Server](c.Ctx, c.P.TeamID, "uuid=$2", c.Param("server_uuid"))
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, missing("Server")
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("name", "nullable|string|max:255"),
		apiwrite.F("network", destinations.NetworkRules...),
		apiwrite.F("type", "nullable|in:standalone,swarm"),
	).Extra(in, "name", "network", "type")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	network := in.Text("network")
	state, err := serverstate.Load(c.Ctx, c.Tx, server.ID)
	if err != nil {
		return nil, err
	}
	expected, kind := "standalone", standaloneDocker
	if state.IsSwarm() {
		expected, kind = "swarm", swarmDocker
	}
	if in.Has("type") && in.Get("type") != expected {
		return nil, apiwrite.FailMessage(422, "Destination type must be "+expected+" for this server.")
	}
	name := in.Text("name")
	if !apiwrite.Bool(name) {
		name = server.Name + "-" + network
	}
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	taken, err := c.Exists(sqltext.Name(apiwrite.ModelOf(kind).Table)+" WHERE server_id=$1 AND network=$2", server.ID, network)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, apiwrite.FailMessage(409, networkTaken)
	}
	if problem, err := destinations.NetworkError(c.Unit, state, network); err != nil {
		return nil, err
	} else if problem != nil {
		if problem.Field {
			return nil, apiwrite.InvalidField("network", problem.Message)
		}
		return nil, apiwrite.FailMessage(problem.Status, problem.Message)
	}
	var destination *apiwrite.Record
	err = c.Savepoint(func() (err error) {
		destination, err = c.Create(kind, apiwrite.M("name", name, "network", network, "server_id", server.ID))
		return err
	})
	if apiwrite.IsUniqueViolation(err) {
		return nil, apiwrite.FailMessage(409, networkTaken)
	}
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.destination.created", apiwrite.M("team_id", c.P.TeamID, "destination_uuid", destination.UUID(), "destination_name", destination.Get("name"),
		"destination_type", expected, "server_uuid", server.UUID)); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, transform(destination, server.UUID))
}

func Update(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("name", "required|string|max:255")).Extra(in, "name"); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	destination, server, err := destinationOfTeam(c)
	if err != nil {
		return nil, err
	}
	if err := destination.Fill(apiwrite.M("name", in.Get("name"))); err != nil {
		return nil, err
	}
	if err := c.Save(destination); err != nil {
		return nil, err
	}
	context := destinationContext(c, destination, server)
	context.Set("changed_fields", []string{"name"})
	if err := c.Audit("api.destination.updated", context); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, transform(destination, server.UUID))
}

func Delete(c *apiwrite.Call) (*apiwrite.Response, error) {
	destination, server, err := destinationOfTeam(c)
	if err != nil {
		return nil, err
	}
	if err := destinations.Delete(c.Unit, destination); errors.Is(err, destinations.ErrAttached) {
		return nil, apiwrite.FailMessage(409, "Destination has attached resources, detach first.")
	} else if err != nil {
		return nil, err
	}
	if err := c.Audit("api.destination.deleted", destinationContext(c, destination, server)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Deleted.")
}

// destinationOfTeam finds the destination of the path and applies its policy:
// update and delete need an admin of the team that owns the server.
func destinationOfTeam(c *apiwrite.Call) (destination *apiwrite.Record, server *models.Server, err error) {
	for _, kind := range []string{standaloneDocker, swarmDocker} {
		destination, err = c.Load(kind, "uuid=$2 AND server_id IN (SELECT id FROM servers WHERE team_id=$1 AND deleted_at IS NULL)", c.P.TeamID, c.Param("uuid"))
		if err != nil {
			return nil, nil, err
		}
		if destination != nil {
			break
		}
	}
	if destination == nil {
		return nil, nil, missing("SwarmDocker")
	}
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, nil, err
	}
	servers, err := models.List[models.Server](c.Ctx, "id", "id=$1", destination.Raw("server_id"))
	if err != nil || len(servers) == 0 {
		return nil, nil, cmp.Or(err, missing("Server"))
	}
	return destination, servers[0], nil
}

func destinationContext(c *apiwrite.Call, destination *apiwrite.Record, server *models.Server) *apiwrite.Map {
	return apiwrite.M("team_id", c.P.TeamID, "destination_uuid", destination.UUID(), "destination_name", destination.Get("name"),
		"destination_type", destinationType(destination), "server_uuid", server.UUID)
}

func transform(destination *apiwrite.Record, server string) *apiwrite.Map {
	return apiwrite.M("uuid", destination.UUID(), "name", destination.Get("name"), "network", destination.Raw("network"),
		"type", destinationType(destination), "server_uuid", server, "created_at", destination.Get("created_at"), "updated_at", destination.Get("updated_at"))
}
