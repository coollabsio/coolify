package routes

import (
	"app/handlers/api/system"
	"app/internal/api"
	"net/http"
	"os"
)

func systemRoutes(r *api.Router) {
	r.Health("GET /api/health", func(c *api.Context) { system.Health(c.W, c.R, c.DB, c.Enabled, c.Migrations) })
	r.Health("GET /api/v1/health", func(c *api.Context) { system.Health(c.W, c.R, c.DB, c.Enabled, c.Migrations) })
	r.Core("/version", func(c *api.Context) { system.Version(c.W, c.Version) })

	// Former control URLs remain readable solely to direct callers to POST.
	// Like PHP, apply the operation's ability check before returning 405.
	postRequired := func(c *api.Context) {
		w := c.W
		w.Header().Set("Allow", "POST")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-cache, private")
		w.WriteHeader(http.StatusMethodNotAllowed)
		w.Write([]byte(`{"message":"This endpoint has changed to a POST request."}`))
	}
	for _, path := range []string{"disable", "deploy", "servers/{uuid}/validate"} {
		r.Get("/"+path, postRequired)
	}
	for _, resource := range []string{"applications/{uuid}", "databases/{uuid}", "services/{uuid}", "services/{uuid}/applications/{app_uuid}"} {
		for _, action := range []string{"start", "restart", "stop"} {
			r.Get("/"+resource+"/"+action, postRequired)
		}
	}

	r.Write("POST /disable", system.InstanceSwitch{
		Field: "is_api_enabled", Value: false, Event: "api.instance.disabled", DeniedEvent: "api.instance.disable_denied",
		Done: "API disabled.", Denied: "You are not allowed to disable the API.",
	}.Handle)
	r.Write("POST /mcp/enable", system.InstanceSwitch{
		Field: "is_mcp_server_enabled", Value: true, Event: "api.mcp.enabled", DeniedEvent: "api.mcp.enable_denied",
		Done: "MCP server enabled.", Denied: "You are not allowed to enable the MCP server.",
	}.Handle)
	r.Write("POST /mcp/disable", system.InstanceSwitch{
		Field: "is_mcp_server_enabled", Value: false, Event: "api.mcp.disabled", DeniedEvent: "api.mcp.disable_denied",
		Done: "MCP server disabled.", Denied: "You are not allowed to disable the MCP server.",
	}.Handle)
	r.Feedback("POST /api/feedback", system.Feedback(os.Getenv("FEEDBACK_DISCORD_WEBHOOK")))
}
