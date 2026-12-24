package webserverops

import (
	"errors"
	"io"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/destinations"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/webauth"
)

const duplicateDestination = "Duplicate entry found. Please use a different name."

func destinationKind(swarm bool) (kind, label string) {
	if swarm {
		return "swarm_docker", "swarm"
	}
	return "standalone_docker", "standalone"
}

// createDestination is CreateDockerDestination. The caller authorized the change of the server. It returns the UUID.
func createDestination(c *webauth.Context, serverID int64) (uuid string, err error) {
	in := c.Form()
	errs := in.Validate(nil, apiwrite.F("name", "required", "string"), apiwrite.F("network", destinations.NetworkRules...))
	if errs.Any() {
		return "", invalidForm{errs}
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		server, err := u.Load("server", "id=$1 AND deleted_at IS NULL", serverID)
		if err != nil {
			return err
		}
		if server == nil {
			return refusal("Server not found.")
		}
		settings, err := u.ServerSettings(serverID)
		if err != nil {
			return err
		}
		kind, label := destinationKind(apiwrite.Bool(settings.Raw("is_swarm_manager")) || apiwrite.Bool(settings.Raw("is_swarm_worker")))
		taken, err := u.Exists(apiwrite.ModelOf(kind).Table+" WHERE server_id=$1 AND network=$2", serverID, in.Text("network"))
		if err != nil {
			return err
		}
		if taken {
			return refusal("Network already added to this server.")
		}
		docker, err := u.Create(kind, apiwrite.M("name", in.Get("name"), "network", in.Text("network"), "server_id", serverID))
		if apiwrite.IsUniqueViolation(err) {
			return refusal(duplicateDestination)
		}
		if err != nil {
			return err
		}
		uuid = docker.UUID()
		return u.Audit("ui.destination.created", apiwrite.M("team_id", server.Raw("team_id"), "destination_uuid", uuid, "destination_name", docker.Get("name"),
			"destination_type", label, "server_uuid", server.UUID()))
	})
	return uuid, err
}

// destinationStore is DestinationController::store().
func destinationStore(c *webauth.Context) (*webauth.Response, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	if !access.Allows("write", "", "", "") {
		return nil, webauth.Forbidden
	}
	failed := func(err error) (*webauth.Response, error) {
		text, ok := messageOf(err)
		if !ok {
			return nil, err
		}
		flashToast(c, "error", escape(text))
		c.RenderAs(c.Path("destination.index"))
		var form invalidForm
		if errors.As(err, &form) {
			return destinationList(c, firstMessages(form.Errors))
		}
		return destinationList(c, nil)
	}
	servers, err := usableServers(c)
	if err != nil {
		return nil, err
	}
	id, valid := validInt(c.Input["serverId"])
	for _, s := range servers {
		if !valid || s.id != id {
			continue
		}
		if !adminOf(c, c.Team.ID) {
			return failed(webauth.Forbidden)
		}
		uuid, err := createDestination(c, s.id)
		if err != nil {
			return failed(err)
		}
		return c.Redirect(c.Path("destination.show", "destination_uuid", uuid)), nil
	}
	return failed(refusal("Server not found."))
}

// destinationRecord loads the destination of the path for a change. It must belong to the session team.
func destinationRecord(u *apiwrite.Unit, d *destination) (*apiwrite.Record, error) {
	kind, _ := destinationKind(d.swarm)
	record, err := u.Load(kind, "id=$1", d.id)
	if err == nil && record == nil {
		err = webauth.NotFound
	}
	return record, err
}

// destinationContext is UpdateDestination::webservers.AuditContext().
func destinationContext(c *webauth.Context, d *destination, record *apiwrite.Record) *apiwrite.Map {
	_, label := destinationKind(d.swarm)
	return apiwrite.M("team_id", c.Team.ID, "destination_uuid", d.uuid, "destination_name", record.Get("name"), "destination_type", label, "server_uuid", d.serverUUID)
}

// destinationUpdate is DestinationShowController::update().
func destinationUpdate(c *webauth.Context) (*webauth.Response, error) {
	d, err := findDestination(c)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, webauth.NotFound
	}
	if !adminOf(c, c.Team.ID) {
		return errorToast(c, webauth.Forbidden, nil)
	}
	name, err := rawText(c, "name")
	if err != nil {
		return nil, err
	}
	in := apiwrite.Input{Map: apiwrite.M("name", name)}
	if errs := in.Validate(nil, apiwrite.F("name", "string", "required")); errs.Any() {
		return errorToast(c, invalidForm{errs}, nil)
	}
	var saved any
	err = c.Write(func(u *apiwrite.Unit) error {
		record, err := destinationRecord(u, d)
		if err != nil {
			return err
		}
		if err := record.Set("name", name); err != nil {
			return err
		}
		changed := record.ChangedFields()
		if err := u.Save(record); err != nil {
			return err
		}
		if saved = record.Get("name"); len(changed) == 0 {
			return nil
		}
		context := destinationContext(c, d, record)
		context.Set("changed_fields", changed)
		return u.Audit("ui.destination.updated", context)
	})
	if err != nil {
		return errorToast(c, err, nil)
	}
	return success(c, "Destination saved.", inertia.P("name", saved))
}

// rawText is a scalar of the JSON body as it was sent, without the trim of the middleware.
func rawText(c *webauth.Context, name string) (string, error) {
	raw, err := io.ReadAll(c.R.Body)
	if err != nil {
		return "", err
	}
	value, err := apiwrite.Decode(raw)
	if err != nil {
		return "", nil
	}
	body, _ := value.(*phpvalue.Map)
	switch value := body.Get(name).(type) {
	case nil, *phpvalue.Map, []any:
		return "", nil
	default:
		return apiwrite.String(value), nil
	}
}

// destinationDestroy is DestinationShowController::destroy().
func destinationDestroy(c *webauth.Context) (*webauth.Response, error) {
	d, err := findDestination(c)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, webauth.NotFound
	}
	if !adminOf(c, c.Team.ID) {
		return dialogError(c, webauth.Forbidden)
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		record, err := destinationRecord(u, d)
		if err != nil {
			return err
		}
		if !d.swarm {
			attached, err := destinations.Attached(u, record)
			if err != nil {
				return err
			}
			if attached {
				return refusal("You must delete all resources before deleting this destination.")
			}
			server, err := remote.LoadServer(u.Ctx, u.Tx, d.serverID)
			if err != nil {
				return err
			}
			// No row stays locked during the SSH commands.
			if err := u.Commit(); err != nil {
				return err
			}
			if err := destinations.RemoveNetwork(u.Ctx, u.Remote, server, d.network); err != nil {
				return err
			}
		}
		if err := u.Delete(record); err != nil {
			return err
		}
		return u.Audit("ui.destination.deleted", destinationContext(c, d, record))
	})
	if err != nil {
		return dialogError(c, err)
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("destination.index")))
}
