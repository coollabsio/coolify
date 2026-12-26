package routes

import (
	"app/handlers/api/system"
	"app/internal/api"
	"os"
)

func systemRoutes(r *api.Router) {
	r.Health("GET /api/health", system.Health)
	r.Health("GET /api/v1/health", system.Health)
	r.Core("/version", system.Version)

	// Former control URLs.
	r.Get("/disable", system.PostRequired)
	r.Get("/deploy", system.PostRequired)
	r.Get("/servers/{uuid}/validate", system.PostRequired)
	r.Get("/applications/{uuid}/start", system.PostRequired)
	r.Get("/applications/{uuid}/restart", system.PostRequired)
	r.Get("/applications/{uuid}/stop", system.PostRequired)
	r.Get("/databases/{uuid}/start", system.PostRequired)
	r.Get("/databases/{uuid}/restart", system.PostRequired)
	r.Get("/databases/{uuid}/stop", system.PostRequired)
	r.Get("/services/{uuid}/start", system.PostRequired)
	r.Get("/services/{uuid}/restart", system.PostRequired)
	r.Get("/services/{uuid}/stop", system.PostRequired)
	r.Get("/services/{uuid}/applications/{app_uuid}/start", system.PostRequired)
	r.Get("/services/{uuid}/applications/{app_uuid}/restart", system.PostRequired)
	r.Get("/services/{uuid}/applications/{app_uuid}/stop", system.PostRequired)

	r.Write("POST /disable", system.DisableAPI)
	r.Write("POST /mcp/enable", system.EnableMCP)
	r.Write("POST /mcp/disable", system.DisableMCP)
	r.Feedback("POST /api/feedback", system.Feedback(os.Getenv("FEEDBACK_DISCORD_WEBHOOK")))
}
