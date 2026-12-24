package apiwriteservers

import (
	"cmp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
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

func CreateDestination(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	server, err := c.Load("server", "team_id=$1 AND uuid=$2", c.P.TeamID, c.Param("server_uuid"))
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, missing("Server")
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("name", "nullable|string|max:255"),
		apiwrite.F("network", "required", "string", "max:255", "regex:/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/"),
		apiwrite.F("type", "nullable|in:standalone,swarm"),
	).Extra(in, "name", "network", "type")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	network := in.Text("network")
	// The names of the networks that Docker makes itself.
	if slices.Contains([]string{"bridge", "host", "none"}, strings.ToLower(network)) {
		return nil, apiwrite.InvalidField("network", "The network name is reserved by Docker. Use a different name.")
	}
	state, err := serverstate.Load(c.Ctx, c.Tx, server.ID())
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
		name = server.Text("name") + "-" + network
	}
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	taken, err := c.Exists(apiwrite.ModelOf(kind).Table+" WHERE server_id=$1 AND network=$2", server.ID(), network)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, apiwrite.FailMessage(409, networkTaken)
	}
	if kind == standaloneDocker {
		// A new standalone destination connects the proxy to the network, so it must not be an existing network.
		if err := networkFree(c, state, network); err != nil {
			return nil, err
		}
	}
	var destination *apiwrite.Record
	err = c.Savepoint(func() (err error) {
		destination, err = c.Create(kind, apiwrite.M("name", name, "network", network, "server_id", server.ID()))
		return err
	})
	if apiwrite.IsUniqueViolation(err) {
		return nil, apiwrite.FailMessage(409, networkTaken)
	}
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.destination.created", apiwrite.M("team_id", c.P.TeamID, "destination_uuid", destination.UUID(), "destination_name", destination.Get("name"),
		"destination_type", expected, "server_uuid", server.UUID())); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, transform(destination, server.UUID()))
}

func networkFree(c *apiwrite.Call, server *serverstate.Server, network string) error {
	if !(&serverstate.Env{}).Functional(server) {
		return apiwrite.FailMessage(400, "Server is not functional.")
	}
	if err := c.Commit(); err != nil {
		return err
	}
	output, err := c.Remote.Run(c.Ctx, server.Server, []string{"docker network ls --format '{{.Name}}'"}, remote.Opts{})
	if err != nil {
		return apiwrite.FailMessage(422, "Could not read the Docker networks on the server. Check that the server is reachable and try again.")
	}
	for name := range strings.SplitSeq(output.Text, "\n") {
		if strings.Trim(name, " \t\n\r\x00\v") == network {
			return apiwrite.InvalidField("network", "A Docker network with this name already exists on the server. Use a new network name.")
		}
	}
	return nil
}

func UpdateDestination(c *apiwrite.Call) (*apiwrite.Response, error) {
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
	if err := save(c, destination, apiwrite.M("name", in.Get("name"))); err != nil {
		return nil, err
	}
	context := destinationContext(c, destination, server)
	context.Set("changed_fields", []string{"name"})
	if err := c.Audit("api.destination.updated", context); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, transform(destination, server.UUID()))
}

func DeleteDestination(c *apiwrite.Call) (*apiwrite.Response, error) {
	destination, server, err := destinationOfTeam(c)
	if err != nil {
		return nil, err
	}
	attached, err := attached(c, destination)
	if err != nil {
		return nil, err
	}
	if attached {
		return nil, apiwrite.FailMessage(409, "Destination has attached resources, detach first.")
	}
	if destination.Model.Type == standaloneDocker {
		target, err := remote.LoadServer(c.Ctx, c.Tx, server.ID())
		if err != nil {
			return nil, err
		}
		if err := c.Commit(); err != nil {
			return nil, err
		}
		network := remote.Quote(apiwrite.String(destination.Raw("network")))
		_, _ = c.Remote.Run(c.Ctx, target, []string{"docker network disconnect " + network + " coolify-proxy"}, remote.Opts{IgnoreErrors: true})
		if _, err := c.Remote.Run(c.Ctx, target, []string{stopping.IgnoringError("docker network rm "+network, "network .* not found")}, remote.Opts{}); err != nil {
			return nil, err
		}
	}
	if err := c.Delete(destination); err != nil {
		return nil, err
	}
	if err := c.Audit("api.destination.deleted", destinationContext(c, destination, server)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Deleted.")
}

// destinationOfTeam finds the destination of the path and applies its policy:
// update and delete need an admin of the team that owns the server.
func destinationOfTeam(c *apiwrite.Call) (destination, server *apiwrite.Record, err error) {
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
	servers, err := c.List("server", "id", "id=$1", destination.Raw("server_id"))
	if err != nil || len(servers) == 0 {
		return nil, nil, cmp.Or(err, missing("Server"))
	}
	return destination, servers[0], nil
}

// attached is $destination->attachedTo().
func attached(c *apiwrite.Call, destination *apiwrite.Record) (bool, error) {
	parts := []string{}
	for _, kind := range append([]string{"application", "service"}, apiwrite.Databases...) {
		parts = append(parts, "SELECT 1 FROM "+apiwrite.ModelOf(kind).Table+" WHERE destination_type=$1 AND destination_id=$2 AND deleted_at IS NULL")
	}
	return c.Exists("("+strings.Join(parts, " UNION ALL ")+") r", destination.Model.Class, destination.ID())
}

func destinationContext(c *apiwrite.Call, destination, server *apiwrite.Record) *apiwrite.Map {
	return apiwrite.M("team_id", c.P.TeamID, "destination_uuid", destination.UUID(), "destination_name", destination.Get("name"),
		"destination_type", destinationType(destination), "server_uuid", server.UUID())
}

func transform(destination *apiwrite.Record, server string) *apiwrite.Map {
	return apiwrite.M("uuid", destination.UUID(), "name", destination.Get("name"), "network", destination.Raw("network"),
		"type", destinationType(destination), "server_uuid", server, "created_at", destination.Get("created_at"), "updated_at", destination.Get("updated_at"))
}
