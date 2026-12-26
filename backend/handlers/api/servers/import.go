package servers

import (
	"net/http"
	"os"
	"strings"

	"app/internal/apiwrite"
	"app/internal/servers"
	"app/internal/servertransfer"
)

// maxBundle is post_max_size of the PHP image.
const maxBundle = 256 << 20

// Import is ServerTransferController::import(): it adds a server of another instance with all its resources.
func Import(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	if err := c.AllowLargeBody(maxBundle); err != nil {
		return nil, apiwrite.FailMessage(http.StatusRequestEntityTooLarge, "The transfer bundle is too large.")
	}
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("bundle", "required|array"), apiwrite.F("dry_run", "boolean|nullable"),
		apiwrite.F("preserve_uuids", "boolean|nullable"), apiwrite.F("adopt_mode", "boolean|nullable"))
	if errs.Extra(in, "bundle", "dry_run", "preserve_uuids", "adopt_mode"); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	bundle, _ := in.Get("bundle").(*apiwrite.Map)
	if bundle == nil {
		bundle = apiwrite.M()
	}
	result, reply, err := servertransfer.Import(c.Unit, bundle, servertransfer.Options{Team: c.P.TeamID, DryRun: in.Boolean("dry_run", false),
		Preserve: in.Boolean("preserve_uuids", true), Adopt: in.Boolean("adopt_mode", true), SafeURL: c.SafeWebhookURL, Version: version()})
	if reply != nil {
		return reply, nil
	}
	if err != nil {
		if c.Ctx.Err() != nil {
			return nil, err
		}
		return nil, servertransfer.Failure(err)
	}
	if err := c.Audit("api.server.import", apiwrite.M("team_id", c.P.TeamID, "server_uuid", result.Get("server_uuid"), "export_id", result.Get("export_id"),
		"dry_run", result.Get("dry_run"))); err != nil {
		return nil, err
	}
	status := http.StatusCreated
	if result.Get("dry_run") == true {
		status = http.StatusOK
	}
	return apiwrite.JSON(status, result)
}

func version() string { return strings.TrimSpace(os.Getenv("COOLIFY_VERSION")) }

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
