package servers

import (
	"encoding/json"
	"errors"

	"app/internal/api"
	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/servertransfer"
	"app/models"
)

// failure answers with the text of a Problem. Other errors stay errors, so the
// user never sees them.
func failure(err error) error {
	var problem servertransfer.Problem
	if errors.As(err, &problem) {
		return apiwrite.FailMessage(422, string(problem))
	}
	return err
}

// CompleteTransfer marks a server as managed by another instance.
func CompleteTransfer(c *apiwrite.Call) (*apiwrite.Response, error) {
	server, err := c.Find("server", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("update", server); err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("export_id", "string|nullable"), apiwrite.F("target_instance_url", "string|nullable")); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	// The UI prefills this URL for a transfer back, which sends a team token to it.
	var target any
	if in.Filled("target_instance_url") {
		address, err := servertransfer.ValidateInstanceURL(c, in.Text("target_instance_url"))
		var problem servertransfer.Problem
		if errors.As(err, &problem) {
			return nil, apiwrite.InvalidField("target_instance_url", string(problem))
		}
		if err != nil {
			return nil, err
		}
		target = address
	}
	model, err := models.Of[models.Server](server.Record)
	if err != nil {
		return nil, err
	}
	reply, err := servertransfer.MarkTransferred(c.Unit, model, &c.P, in.Get("export_id"), target)
	if err != nil {
		return nil, failure(err)
	}
	if err := c.Audit("api.server.transfer_complete", apiwrite.M("team_id", c.P.TeamID, "server_uuid", server.UUID(), "export_id", in.Get("export_id"))); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, reply)
}

// Migrate starts the transfer of a server to another instance. It sends every
// secret of the server, so only an owner of the team may start it.
func Migrate(c *apiwrite.Call) (*apiwrite.Response, error) {
	if !c.P.Sensitive {
		return nil, apiwrite.FailMessage(403, "Migrating a server requires a token with read:sensitive (or root) ability and the owner team role.")
	}
	server, err := c.Find("server", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	owner, err := c.Exists("team_user WHERE team_id=$1 AND user_id=$2 AND role='owner'", server.Raw("team_id"), c.P.UserID)
	if err != nil {
		return nil, err
	}
	if !owner {
		return nil, apiwrite.Denied("")
	}
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("target_url", "required|string|url"), apiwrite.F("target_token", "required|string"))
	if errs.Extra(in, "target_url", "target_token"); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	model, err := models.Of[models.Server](server.Record)
	if err != nil {
		return nil, err
	}
	if reply, err := servertransfer.Start(c, model, in.Text("target_url"), in.Text("target_token")); reply != nil || err != nil {
		return reply, failure(err)
	}
	fresh, err := models.Load[models.Server](c.Ctx, "id=$1", server.ID())
	if err != nil {
		return nil, err
	}
	migration, _ := servertransfer.Metadata(fresh).Get("migration").(*apiwrite.Map)
	target, _ := migration.Get("target_url").(string)
	if err := c.Audit("api.server.migrate", apiwrite.M("team_id", c.P.TeamID, "server_uuid", server.UUID(), "target_url", servertransfer.AuditURL(target))); err != nil {
		return nil, err
	}
	return apiwrite.JSON(202, apiwrite.M("server_uuid", server.UUID(), "migration", migration,
		"message", "Transfer started. Follow it with GET /api/v1/servers/"+server.UUID()+"/transfer."))
}

// Transfer returns the saved state of a server transfer. The log and the error
// can name hosts and credential problems, so members see only the state.
func Transfer(c *api.Context) {
	w := c.W
	reply := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-cache, private")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
	server, err := models.First[models.Server](c.ModelContext(), "", "team_id=$1 AND uuid=$2", c.P.TeamID, c.R.PathValue("uuid"))
	if err == nil && server == nil {
		reply(404, map[string]string{"message": "Server not found."})
		return
	}
	var decoded any
	if err == nil && server.ServerMetadata != nil {
		decoded, err = phpvalue.Decode([]byte(*server.ServerMetadata))
	}
	if err != nil {
		reply(500, map[string]string{"message": "Server Error"})
		return
	}
	metadata, _ := decoded.(*phpvalue.Map)
	transfer := phpvalue.New()
	saved := metadata.Child("transfer")
	for _, key := range []string{"status", "export_id", "imported_at", "claimed_at", "transferred_at", "target_instance_url"} {
		if saved.Has(key) {
			transfer.Set(key, saved.Get(key))
		}
	}
	if migration := metadata.Child("migration"); migration != nil && !c.P.Admin {
		migration.Delete("log", "error")
	}
	reply(200, map[string]any{"server_uuid": server.UUID, "transfer": transfer, "migration": metadata.Get("migration")})
}
