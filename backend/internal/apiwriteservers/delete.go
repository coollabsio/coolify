package apiwriteservers

import (
	"net/url"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/servers"
)

// queryBool is filter_var($request->query($name, $fallback), FILTER_VALIDATE_BOOLEAN,
// FILTER_NULL_ON_FAILURE). ok is false for the null.
func queryBool(query url.Values, name string, fallback bool) (value, ok bool) {
	for key := range query {
		if strings.HasPrefix(key, name+"[") {
			return false, false
		}
	}
	values := query[name]
	if len(values) == 0 {
		return fallback, true
	}
	switch strings.ToLower(strings.TrimSpace(values[len(values)-1])) {
	case "1", "true", "on", "yes":
		return true, true
	case "0", "false", "off", "no", "":
		return false, true
	}
	return false, false
}

// Delete deletes a server. The records go at once, and the action DeleteServer
// deletes the resources and the cloud server.
func Delete(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if in.Has("uuid") && !apiwrite.Bool(in.Get("uuid")) {
		return nil, apiwrite.FailMessage(422, "Uuid is required.")
	}
	server, err := named(c, in)
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("delete", server); err != nil {
		return nil, err
	}
	query := c.R.URL.Query()
	force, _ := queryBool(query, "force", false)
	options := map[string]bool{"remove_resources_from_server": true}
	for _, name := range []string{"delete_from_provider", "remove_ssh_key", "remove_resources_from_server"} {
		value, ok := queryBool(query, name, options[name])
		if !ok {
			return nil, apiwrite.FailMessage(422, name+" must be a boolean.")
		}
		options[name] = value
	}
	fromProvider, removeKey, removeResources := options["delete_from_provider"], options["remove_ssh_key"], options["remove_resources_from_server"]
	about := apiwrite.M("team_id", c.P.TeamID, "server_uuid", server.UUID(), "server_name", server.Get("name"), "ip", apiwrite.ServerIP(server.Record))

	// Another Coolify instance manages a transferred server, so only the records of this instance go.
	if apiwrite.TransferredAway(server.Record) {
		if fromProvider || removeKey {
			return nil, apiwrite.FailMessage(422, "This server is managed by another Coolify instance. Delete its cloud server or SSH key from that instance.")
		}
		if err := servers.DeleteArchive(c.Unit, server.Record, &c.P); err != nil {
			return nil, err
		}
		about.Set("archive", true)
		if err := c.Audit("api.server.deleted", about); err != nil {
			return nil, err
		}
		return apiwrite.Message(200, "Server deleted.")
	}

	resources, err := servers.Resources(c.Unit, server.ID(), &c.P)
	if err != nil {
		return nil, err
	}
	primary := 0
	for _, resource := range resources {
		if !resource.Additional {
			primary++
		}
	}
	if primary > 0 && !force {
		return nil, apiwrite.FailMessage(400, "Server has resources. Use ?force=true to delete all resources and the server, or delete resources manually first.")
	}
	if server.ID() == 0 {
		return nil, apiwrite.FailMessage(400, "Local server cannot be deleted.")
	}
	if fromProvider {
		if err := providerTokens(c, server.Record); err != nil {
			return nil, err
		}
	}
	if force || fromProvider {
		if err := needsDeploy(c, "Deleting the resources or the cloud server needs a token with the deploy permission."); err != nil {
			return nil, err
		}
	}
	// The key is removed before the record of the server, while the connection still works.
	if removeKey && !fromProvider {
		if len(resources) > 0 {
			return nil, apiwrite.FailMessage(422, "Delete the resources of the server first, then delete the server with remove_ssh_key.")
		}
		if failure, err := removeAuthorizedKey(c, server.Record); failure != nil || err != nil {
			return failure, err
		}
	}
	// Applications that use the server only as an additional destination keep running on their other servers.
	if err := servers.DetachAdditionalApplications(c.Unit, server.Record, &c.P, removeResources); err != nil {
		return nil, err
	}
	if err := c.Delete(server.Record); err != nil {
		return nil, err
	}
	c.Dispatch(handoff.Job{Class: `App\Actions\Server\DeleteServer`, Args: handoff.Args{
		"serverId": server.ID(), "deleteFromHetzner": fromProvider, "hetznerServerId": server.Get("hetzner_server_id"),
		"cloudProviderTokenId": server.Get("cloud_provider_token_id"), "teamId": server.Get("team_id"),
		"deleteFromVultr": fromProvider, "vultrInstanceId": server.Get("vultr_instance_id"),
		"deleteFromDigitalOcean": fromProvider, "digitalOceanDropletId": server.Get("digitalocean_droplet_id"),
		"deleteFromHostinger": false, "hostingerVirtualMachineId": nil, "removeResourcesFromServer": removeResources,
	}})
	about.Set("force", force)
	about.Set("delete_from_provider", fromProvider)
	about.Set("remove_ssh_key", removeKey)
	if err := c.Audit("api.server.deleted", about); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Server deleted.")
}

// providerTokens checks that the team can delete the cloud servers of the server.
func providerTokens(c *apiwrite.Call, server *apiwrite.Record) error {
	linked := false
	for _, provider := range [][2]string{{"hetzner", "hetzner_server_id"}, {"vultr", "vultr_instance_id"}, {"digitalocean", "digitalocean_droplet_id"}} {
		if !apiwrite.Bool(server.Get(provider[1])) {
			continue
		}
		linked = true
		found, err := c.Exists("cloud_provider_tokens WHERE team_id=$1 AND provider=$2", server.Raw("team_id"), provider[0])
		if err != nil {
			return err
		}
		if !found {
			return apiwrite.FailMessage(422, "No "+provider[0]+" token found for this team. Add one before deleting the server from the cloud provider.")
		}
	}
	if !linked {
		return apiwrite.FailMessage(422, "Server is not linked to a cloud provider.")
	}
	return nil
}

func removeAuthorizedKey(c *apiwrite.Call, server *apiwrite.Record) (*apiwrite.Response, error) {
	settings, err := c.ServerSettings(server.ID())
	if err != nil {
		return nil, err
	}
	if settings == nil || !apiwrite.Bool(settings.Get("is_reachable")) {
		return nil, apiwrite.FailMessage(422, "The server is not reachable, so the SSH key cannot be removed from it. Delete the server without remove_ssh_key.")
	}
	key, err := c.Load("private_key", "id=$1", server.Raw("private_key_id"))
	if err != nil {
		return nil, err
	}
	about := apiwrite.M("team_id", c.P.TeamID, "server_uuid", server.UUID(), "server_name", server.Get("name"), "private_key_uuid", nil)
	if key != nil {
		about.Set("private_key_uuid", key.UUID())
	}
	if err := c.Commit(); err != nil {
		return nil, err
	}
	removed, failure := servers.RemoveAuthorizedKey(c.Unit, server, settings, key)
	level, result := "info", "kept_for_other_server"
	switch {
	case failure != nil && c.Ctx.Err() != nil:
		return nil, failure
	case failure != nil:
		level, result = "warning", "failed"
	case removed:
		result = "removed"
	}
	about.Set("result", result)
	if err := c.Audit("api.server.ssh_key_removed", about, level); err != nil || failure == nil {
		return nil, err
	}
	return apiwrite.Message(422, "The SSH key was not removed from the server, so the server was not deleted: "+remote.Redact(failure.Error(), nil, nil))
}
