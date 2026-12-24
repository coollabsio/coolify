package apiwriteservers

import (
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/servers"
	"app/internal/servertransfer"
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
	reply, err := servertransfer.MarkTransferred(c.Unit, server.Record, &c.P, in.Get("export_id"), target)
	if err != nil {
		return nil, failure(err)
	}
	if err := c.Audit("api.server.transfer_complete", apiwrite.M("team_id", c.P.TeamID, "server_uuid", server.UUID(), "export_id", in.Get("export_id"))); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, reply)
}

// CheckImport tells another instance whether this one can import its server.
func CheckImport(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	in, err := c.Query()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("server_uuid", "required|string"),
		apiwrite.F("ip", "required", "string", apiwrite.RuleFunc(apiwrite.ValidServerIP)),
		apiwrite.F("port", "nullable|integer|between:1,65535"),
		apiwrite.F("schema_version", "nullable|integer"),
		apiwrite.F("system_github_apps", "nullable|array|max:100"),
		apiwrite.F("system_github_apps.*", "string|max:64"),
		apiwrite.F("system_gitlab_apps", "nullable|array|max:100"),
		apiwrite.F("system_gitlab_apps.*", "string|max:64"),
	); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	missing := apiwrite.M()
	for _, kind := range []string{"github", "gitlab"} {
		uuids, err := servertransfer.MissingSystemSources(c.Unit, kind+"_apps", servertransfer.Values(in.Get("system_"+kind+"_apps")))
		if err != nil {
			return nil, err
		}
		missing.Set(kind, uuids)
	}
	version, port := int64(servertransfer.SchemaVersion), int64(22)
	if in.Get("schema_version") != nil {
		version = apiwrite.Int(in.Get("schema_version"))
	}
	if in.Get("port") != nil {
		port = apiwrite.Int(in.Get("port"))
	}
	ip := strings.TrimSpace(in.Text("ip"))
	if reply, err := servers.ThrottleValidation(c.Unit, c.P.TeamID, ip); reply != nil || err != nil {
		return reply, err
	}
	checks, failed, err := servertransfer.CheckImport(c, in.Text("server_uuid"), ip, port, version)
	if err != nil {
		return nil, err
	}
	status, message := 200, "This instance can import the server."
	if len(failed) > 0 {
		status, message = 422, strings.Join(failed, " ")
	}
	return apiwrite.JSON(status, apiwrite.M("message", message, "checks", checks, "missing_system_sources", missing))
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
	if reply, err := servertransfer.Start(c, server.Record, in.Text("target_url"), in.Text("target_token")); reply != nil || err != nil {
		return reply, failure(err)
	}
	fresh, err := c.Load("server", "id=$1", server.ID())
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
