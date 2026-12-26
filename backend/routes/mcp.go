package routes

import "app/internal/api"

// MCP adds the MCP server of Coolify, in place of routes/ai.php. MCP works while the REST API is disabled.
func MCP(r *api.Router) {
	r.ServeMCP("POST /mcp")
	// The server has no session to end and no stream to open.
	r.RefuseMCP("GET /mcp")
	r.RefuseMCP("DELETE /mcp")
}
