package system

import (
	"app/internal/apiwrite"
	"app/models"
)

// DisableAPI is OtherController::disable_api().
func DisableAPI(c *apiwrite.Call) (*apiwrite.Response, error) {
	return instanceSwitch{
		field: "is_api_enabled", value: false, event: "api.instance.disabled", deniedEvent: "api.instance.disable_denied",
		done: "API disabled.", denied: "You are not allowed to disable the API.",
	}.handle(c)
}

// EnableMCP is OtherController::enable_mcp().
func EnableMCP(c *apiwrite.Call) (*apiwrite.Response, error) {
	return instanceSwitch{
		field: "is_mcp_server_enabled", value: true, event: "api.mcp.enabled", deniedEvent: "api.mcp.enable_denied",
		done: "MCP server enabled.", denied: "You are not allowed to enable the MCP server.",
	}.handle(c)
}

// DisableMCP is OtherController::disable_mcp().
func DisableMCP(c *apiwrite.Call) (*apiwrite.Response, error) {
	return instanceSwitch{
		field: "is_mcp_server_enabled", value: false, event: "api.mcp.disabled", deniedEvent: "api.mcp.disable_denied",
		done: "MCP server disabled.", denied: "You are not allowed to disable the MCP server.",
	}.handle(c)
}

// instanceSwitch changes one instance setting.
type instanceSwitch struct {
	field        string
	value        bool
	event        string // The audit event after a change.
	deniedEvent  string
	done, denied string
}

func (s instanceSwitch) handle(c *apiwrite.Call) (*apiwrite.Response, error) {
	// getTeamIdFromToken() is text, and PHP writes it so to the audit metadata.
	team := func() *apiwrite.Map { return apiwrite.M("team_id", apiwrite.String(c.P.TeamID)) }
	if c.P.TeamID != 0 || !c.P.Admin {
		if err := c.Audit(s.deniedEvent, team(), "warning"); err != nil {
			return nil, err
		}
		return apiwrite.Message(403, s.denied)
	}
	settings, err := models.Load[models.InstanceSettings](c.Ctx, "id=0")
	if err != nil {
		return nil, err
	}
	if err := models.Update(c.Ctx, settings, apiwrite.M(s.field, s.value)); err != nil {
		return nil, err
	}
	if err := c.Audit(s.event, team()); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, s.done)
}
