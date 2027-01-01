package servers

import (
	"database/sql"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clustermovedata"
	"app/internal/dns"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/servers"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

// deletion has what a delete of the server takes with it.
type deletion struct {
	resources []*apiwrite.Record // primaryResources()
	empty     bool               // definedResources() is empty.
	detached  [][2]string        // additionalApplications(): the name, and the name of the main server.
}

func (s *Server) deletion(c *webauth.Context) (d deletion, err error) {
	err = c.Write(func(u *apiwrite.Unit) error {
		server, err := models.Load[models.Server](u.Ctx, "id=$1", s.ID)
		if err != nil || server == nil {
			return err
		}
		if d.empty, err = servers.IsEmpty(u, s.ID, nil); err != nil {
			return err
		}
		d.resources, err = servers.Primary(u, s.ID, nil)
		return err
	})
	if err != nil {
		return d, err
	}
	err = webshell.Rows(c, `SELECT a.name,COALESCE(m.name,'') FROM applications a
 LEFT JOIN standalone_dockers d ON a.destination_type='App\Models\StandaloneDocker' AND d.id=a.destination_id
 LEFT JOIN swarm_dockers w ON a.destination_type='App\Models\SwarmDocker' AND w.id=a.destination_id
 LEFT JOIN servers m ON m.id=COALESCE(d.server_id,w.server_id) AND m.deleted_at IS NULL
 WHERE a.deleted_at IS NULL AND a.id IN (SELECT application_id FROM additional_destinations WHERE server_id=$1) AND COALESCE(d.server_id,w.server_id) IS DISTINCT FROM $1 ORDER BY a.id`,
		func(rows *sql.Rows) error {
			var name, server string
			err := rows.Scan(&name, &server)
			d.detached = append(d.detached, [2]string{name, server})
			return err
		}, s.ID)
	return d, err
}

type checkbox struct{ id, label, warning string }

// checkboxes is BuildServerDeleteCheckboxes.
func (s *Server) checkboxes(d deletion) []checkbox {
	out := []checkbox{}
	if s.IsTransferredAway() {
		return out
	}
	if len(d.resources) > 0 {
		out = append(out,
			checkbox{"force_delete_resources", fmt.Sprintf("Delete all resources (%d total): %s", len(d.resources), strings.Join(names(d.resources), ", ")), "Server cannot be deleted while it has resources."},
			checkbox{"remove_resources_from_server", "Also remove the containers, volumes, and files of these resources from the server",
				"The resources are deleted only from Coolify. Their containers, volumes, and files stay on the server and keep running."})
	}
	if d.empty && !s.Skip() && s.Server.Settings.Reachable {
		out = append(out, checkbox{"remove_ssh_key", "Remove the public key of this server's SSH key from ~/.ssh/authorized_keys on the server",
			"The public key stays on the server, so this SSH key can still log in."})
	}
	for _, machine := range []struct {
		column string
		checkbox
	}{
		{"hetzner_server_id", checkbox{"delete_from_hetzner", "Also delete server from Hetzner Cloud", "The actual server on Hetzner Cloud will NOT be deleted."}},
		{"vultr_instance_id", checkbox{"delete_from_vultr", "Also delete server from Vultr", "The actual server on Vultr will NOT be deleted."}},
		{"digitalocean_droplet_id", checkbox{"delete_from_digitalocean", "Also delete droplet from DigitalOcean", "The actual droplet on DigitalOcean will NOT be deleted."}},
		{"hostinger_virtual_machine_id", checkbox{"delete_from_hostinger", "Also delete VPS from Hostinger (at the end of the paid period)", "The VPS on Hostinger will NOT be deleted, and Hostinger will keep billing for it."}},
	} {
		if apiwrite.Bool(s.Row.Get(machine.column)) {
			out = append(out, machine.checkbox)
		}
	}
	return out
}

func names(records []*apiwrite.Record) []string {
	out := []string{}
	for _, record := range records {
		out = append(out, record.Text("name"))
	}
	return out
}

// Danger is ServerDangerController::show().
func Danger(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err != nil {
		return nil, err
	}
	d, err := s.deletion(c)
	if err != nil {
		return nil, err
	}
	archive := s.IsTransferredAway()
	resources := []string{}
	actions := []string{"This server and the records of its resources will be permanently deleted from this Coolify instance. Nothing on the server changes."}
	if !archive {
		resources = names(d.resources)
		actions = []string{"This server will be permanently deleted from Coolify."}
		forwarded, err := clustermovedata.ForwardedHosts(c, nil, s.ID)
		if err != nil {
			return nil, err
		}
		if len(forwarded) > 0 {
			actions = append(actions, "The proxy of this server forwards domains of resources that moved to a cluster: "+strings.Join(forwarded, ", ")+
				". Clients with an old DNS answer get an error.")
		}
	}
	detached := []inertia.Props{}
	for _, application := range d.detached {
		detached = append(detached, inertia.P("name", application[0], "serverName", application[1]))
		actions = append(actions, "Application "+application[0]+" will be removed from this server and will keep running on "+application[1]+".")
	}
	boxes := []inertia.Props{}
	for _, box := range s.checkboxes(d) {
		boxes = append(boxes, inertia.P("id", box.id, "label", box.label, "defaultWarning", box.warning, "checked", box.id == "remove_resources_from_server"))
	}
	return Render(c, s, "server.delete", "Server/Danger", inertia.P("title", title(s, "Delete Server"),
		"server", inertia.P("name", s.Name, "isCoolifyHost", s.ID == 0, "isTransferredAway", archive, "isReachable", s.Server.Settings.Reachable,
			"isHostinger", apiwrite.Bool(s.Row.Get("hostinger_virtual_machine_id"))),
		"resourcesToDelete", resources, "detachedApplications", detached,
		"deleteConfirmation", inertia.P("checkboxes", boxes, "actions", actions),
		"urls", inertia.P("delete", c.Path("server.delete.destroy", "server_uuid", s.UUID))))
}

// DangerDestroy is ServerDangerController::destroy().
func DangerDestroy(c *webauth.Context) (*webauth.Response, error) {
	s, err := Find(c, c.Params["server_uuid"])
	if err == nil {
		err = s.Authorize(c)
	}
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("selectedActions", "sometimes", "array"), apiwrite.F("selectedActions.*", "string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if err := c.EnsurePassword(apiwrite.String(scalar(in, "password"))); err != nil {
		return nil, err
	}
	d, err := s.deletion(c)
	if err != nil {
		return nil, err
	}
	options := map[string]bool{"remove_resources_from_server": true}
	if selected, _ := in.Get("selectedActions").([]any); len(selected) > 0 {
		for _, id := range []string{"delete_from_hetzner", "delete_from_vultr", "delete_from_digitalocean", "delete_from_hostinger", "force_delete_resources", "remove_resources_from_server", "remove_ssh_key"} {
			options[id] = slices.Contains(selected, any(id))
		}
	} else {
		for _, box := range s.checkboxes(d) {
			options[box.id] = false
		}
	}
	if err := s.remove(c, d, options); err != nil {
		text, ok := webaction.Escaped(err)
		if !ok {
			return nil, err
		}
		return c.JSON(http.StatusOK, inertia.P("toast", webshell.HtmlToast("error", text)))
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("server.index")))
}

// remove is RemoveServer.
func (s *Server) remove(c *webauth.Context, d deletion, options map[string]bool) error {
	archive := s.IsTransferredAway()
	if s.ID == 0 {
		return webaction.RefusedHTML("The Coolify host server cannot be deleted.")
	}
	// Another instance manages a transferred server, so only the records of this instance go.
	if archive {
		options = map[string]bool{"force_delete_resources": true}
	}
	if len(d.resources) > 0 && !options["force_delete_resources"] {
		return webaction.RefusedHTML(`Server has defined resources. Please delete them first or select "Delete all resources".`)
	}
	machine := options["delete_from_hetzner"] || options["delete_from_vultr"] || options["delete_from_digitalocean"] || options["delete_from_hostinger"]
	if options["remove_ssh_key"] && !machine {
		if err := s.removeKey(c, d); err != nil {
			return err
		}
	}
	return s.Change(c, func(u *apiwrite.Unit, server *models.Server, _ *models.ServerSetting) error {
		if archive {
			hosts, err := servers.DNSHosts(u, server, d.resources)
			if err != nil {
				return err
			}
			if err := dns.New(u).ForgetResources(hosts); err != nil {
				return err
			}
		}
		if err := servers.DetachAdditionalApplications(u, s.ID, nil, options["remove_resources_from_server"]); err != nil {
			return err
		}
		if err := models.Delete(u.Ctx, server); err != nil {
			return err
		}
		u.Dispatch(handoff.Job{Class: `App\Actions\Server\DeleteServer`, Args: handoff.Args{
			"serverId": s.ID, "deleteFromHetzner": options["delete_from_hetzner"], "hetznerServerId": server.HetznerServerID,
			"cloudProviderTokenId": server.CloudProviderTokenID, "teamId": server.TeamID,
			"deleteFromVultr": options["delete_from_vultr"], "vultrInstanceId": server.VultrInstanceID,
			"deleteFromDigitalOcean": options["delete_from_digitalocean"], "digitalOceanDropletId": server.DigitalOceanDropletID,
			"deleteFromHostinger": options["delete_from_hostinger"], "hostingerVirtualMachineId": server.HostingerVirtualMachineID,
			"removeResourcesFromServer": options["remove_resources_from_server"],
		}})
		return nil
	})
}

// removeKey is RemoveServer::removeSshKey(). The key goes before the record, while the connection still works.
func (s *Server) removeKey(c *webauth.Context, d deletion) error {
	if !d.empty {
		return webaction.RefusedHTML("Delete the resources of the server first, then delete the server and remove the SSH key.")
	}
	if !s.Server.Settings.Reachable {
		return webaction.RefusedHTML("The server is not reachable, so the SSH key cannot be removed from it. Clear the option to delete the server without removing the key.")
	}
	return s.Change(c, func(u *apiwrite.Unit, server *models.Server, settings *models.ServerSetting) error {
		key, err := models.Load[models.PrivateKey](u.Ctx, "id=$1", server.PrivateKeyID)
		if err != nil {
			return err
		}
		var uuid any
		if key != nil {
			uuid = key.UUID
		}
		if err := u.Commit(); err != nil {
			return err
		}
		removed, failure := servers.RemoveAuthorizedKey(u, server, settings, key)
		if u.Ctx.Err() != nil {
			return u.Ctx.Err()
		}
		audit := func(result string, level ...string) error {
			return u.Audit("ui.server.ssh_key_removed", AuditContext(server, "private_key_uuid", uuid, "result", result), level...)
		}
		if failure != nil {
			if err := audit("failed", "warning"); err != nil {
				return err
			}
			return webauth.Keep(webaction.RefusedHTML("The SSH key was not removed from the server, so the server was not deleted. Clear the option to delete the server without removing the key.<br><br>Error: " +
				phpvalue.EscapeHTML(failure.Error())))
		}
		if removed {
			return audit("removed")
		}
		return audit("kept_for_other_server")
	})
}
