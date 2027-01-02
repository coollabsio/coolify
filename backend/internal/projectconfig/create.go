package projectconfig

import (
	"app/internal/apiwrite"
	"app/internal/sqltext"
	"app/models"

	"go.laravel.com/str"
)

// GitAttributes is ConfigLinks::gitAttributes(): the source, repository and server of a git link. Each record belongs to the team.
func GitAttributes(c *apiwrite.Call, data apiwrite.Input) (*apiwrite.Map, error) {
	errs := data.Validate(nil,
		apiwrite.F("repository", "required", "string", "max:500", apiwrite.GitRepositoryURL(true)),
		apiwrite.F("file_path", FilePathRules...))
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if apiwrite.Blank(data.Get("server_uuid")) {
		return nil, apiwrite.InvalidField("server_uuid", "A git link needs a server to read the repository.")
	}
	path := data.Get("file_path")
	if path == nil {
		path = "coolify.json"
	}
	attributes := apiwrite.M("repository", data.Get("repository"), "branch", data.Get("branch"), "file_path", path, "webhook_secret", str.Random(40))
	placement, err := Placement(c, data)
	if err != nil {
		return nil, err
	}
	for _, key := range placement.Keys() {
		attributes.Set(key, placement.Get(key))
	}
	kind, uuid := data.Text("source_type"), data.Text("source_uuid")
	switch kind {
	case "public":
		return attributes, nil
	case "deploy_key":
		key, err := models.LoadOwned[models.PrivateKey](c.Ctx, c.P.TeamID, "uuid=$2", uuid)
		if err != nil {
			return nil, err
		}
		if key == nil {
			return nil, apiwrite.InvalidField("source_uuid", "No private key with this UUID is in this team.")
		}
		attributes.Set("private_key_id", key.ID)
		return attributes, nil
	}
	where := sqltext.SQL("uuid=$1 AND (team_id=$2 OR is_system_wide)")
	if kind == "gitlab_app" {
		where += " AND NOT is_public AND access_token IS NOT NULL"
	}
	sources, err := c.List(kind, "id", where, uuid, c.P.TeamID)
	if err != nil {
		return nil, err
	}
	if len(sources) == 0 {
		return nil, apiwrite.InvalidField("source_uuid", "No git source with this UUID is available to this team.")
	}
	attributes.Set("source_type", sources[0].Model.Class)
	attributes.Set("source_id", sources[0].ID())
	return attributes, nil
}

// FilePathRules are the rules of the path of the file in its repository.
var FilePathRules = []any{"nullable", "string", "max:255", `regex:#^[A-Za-z0-9._/-]+\z#`, `not_regex:#(^|/)\.\.(/|\z)#`}

// Placement is ConfigLinks::placementAttributes(): the server that reads the file, and its destination.
func Placement(c *apiwrite.Call, data apiwrite.Input) (*apiwrite.Map, error) {
	if apiwrite.Blank(data.Get("server_uuid")) {
		return apiwrite.M(), nil
	}
	refused := apiwrite.InvalidField("server_uuid", "Use a server of this team that you can place resources on.")
	server, err := models.LoadOwnedRecord[models.Server](c.Unit, c.P.TeamID, "uuid=$2", data.Text("server_uuid"))
	if err != nil {
		return nil, err
	}
	if server == nil || apiwrite.TransferredAway(server) {
		return nil, refused
	}
	if err := c.Authorize("placeResource", &apiwrite.Resource{Record: server}); apiwrite.IsDenied(err) {
		return nil, refused
	} else if err != nil {
		return nil, err
	}
	attributes := apiwrite.M("read_server_id", server.ID())
	if apiwrite.Blank(data.Get("destination_uuid")) {
		return attributes, nil
	}
	for _, kind := range []string{"standalone_docker", "swarm_docker"} {
		found, err := c.List(kind, "id", "server_id=$1 AND uuid=$2", server.ID(), data.Text("destination_uuid"))
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			attributes.Set("destination_type", found[0].Model.Class)
			attributes.Set("destination_id", found[0].ID())
			return attributes, nil
		}
	}
	return nil, apiwrite.InvalidField("destination_uuid", "Use a destination of the selected server.")
}
