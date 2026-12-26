package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"app/internal/access"
	"app/internal/mcp"
	"app/internal/notify"
	"go.laravel.com/routing"
)

// RegisterMCP adds the MCP server of Coolify, in place of routes/ai.php. MCP works while the REST API is disabled.
func (a *App) RegisterMCP(routes *routing.Router) {
	a.MCP = &mcp.Server{DB: a.DB, Write: a.Write, Version: a.Version, Root: a.Root}
	routes.Handle("POST /mcp", http.HandlerFunc(a.serveMCP))
	// The server has no session to end and no stream to open.
	none := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mcp.CheckOrigin(w, r, notify.AppURL()) {
			w.Header().Set("Allow", "POST")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache, private")
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	routes.Handle("GET /mcp", none)
	routes.Handle("DELETE /mcp", none)
}

const maxMCPBody = 16 << 20

func (a *App) serveMCP(w http.ResponseWriter, r *http.Request) {
	a.countFailures(challenge{w}, r, func(response *statusWriter, now int64) {
		if !mcp.CheckOrigin(response, r, notify.AppURL()) {
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(response, r.Body, maxMCPBody))
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var body any
		if err == nil {
			body, err = mcp.Parse(raw)
		}
		if err == nil && !mcp.CheckHeaders(response, r, body) {
			return
		}
		var enabled bool
		if a.DB.QueryRowContext(r.Context(), "SELECT is_mcp_server_enabled FROM instance_settings WHERE id=0").Scan(&enabled) != nil {
			refuse(response, http.StatusServiceUnavailable, map[string]any{"message": "Service unavailable."})
			return
		}
		if !enabled {
			refuse(response, http.StatusNotFound, map[string]any{"message": ""})
			return
		}
		if code, message := access.CheckAddress(r, a.DB, a.Cloud); code != 0 {
			refuse(response, code, map[string]any{"success": false, "message": message})
			return
		}
		p, ok := access.Authenticate(response, r, a.DB, a.Cloud, func(p access.Principal) bool { return a.allowUser(response, r, p, now) }, a.Effects)
		if !ok {
			return
		}
		if a.DB.QueryRowContext(r.Context(), "SELECT is_mcp_server_enabled FROM teams WHERE id=$1", p.TeamID).Scan(&enabled) != nil || !enabled {
			refuse(response, http.StatusForbidden, map[string]any{"message": "MCP server is disabled for this team."})
			return
		}
		a.MCP.Serve(response, r, p, body, err)
	})
}

// challenge tells an MCP client how to sign in.
type challenge struct{ http.ResponseWriter }

func (w challenge) WriteHeader(code int) {
	if code == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="mcp", error="invalid_token"`)
	}
	w.ResponseWriter.WriteHeader(code)
}

func refuse(w http.ResponseWriter, code int, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(body)
}
