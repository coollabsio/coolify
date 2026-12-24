package apiwriteservers

import (
	"net/http"
	"os"
	"strings"

	"app/internal/apiwrite"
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
