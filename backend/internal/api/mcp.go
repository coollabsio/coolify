package api

import (
	"bytes"
	"io"
	"net/http"

	"app/internal/access"
	"app/internal/apipage"
	"app/internal/mcp"
	"app/internal/memorybudget"
	"app/internal/notify"
	"app/internal/phpvalue"
)

// enableMCP makes the MCP server. Its tools call the kernel, which bootstrap sets.
func (a *App) enableMCP() {
	a.MCP = &mcp.Server{DB: a.DB, Write: a.Write, Version: a.Version, Root: a.Root}
}

func noMCP(w http.ResponseWriter, r *http.Request) {
	if mcp.CheckOrigin(w, r, notify.AppURL()) {
		w.Header().Set("Allow", "POST")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, private")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func mcpBusy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "30")
	apipage.Write(w, http.StatusServiceUnavailable, map[string]any{"message": "Too many large requests. Try again later."})
}

const maxMCPBody = 16 << 20

func (a *App) serveMCP(w http.ResponseWriter, r *http.Request) {
	a.countFailures(challenge{w}, r, func(response *statusWriter, now int64) {
		if !mcp.CheckOrigin(response, r, notify.AppURL()) {
			return
		}
		var memory memorybudget.Reservation
		defer memory.Release()
		size := r.ContentLength
		if size < 0 || size > maxMCPBody {
			size = maxMCPBody
		}
		if !memory.Add(2 * size) {
			mcpBusy(response)
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(response, r.Body, maxMCPBody))
		if err == nil && !memory.AddValues(phpvalue.JSONSize(raw)) {
			mcpBusy(response)
			return
		}
		r = r.WithContext(memorybudget.Covered(r.Context()))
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
			apipage.Write(response, http.StatusServiceUnavailable, map[string]any{"message": "Service unavailable."})
			return
		}
		if !enabled {
			apipage.Write(response, http.StatusNotFound, map[string]any{"message": ""})
			return
		}
		if code, message := access.CheckAddress(r, a.DB, a.Cloud); code != 0 {
			apipage.Write(response, code, map[string]any{"success": false, "message": message})
			return
		}
		p, ok := access.Authenticate(response, r, a.DB, a.Cloud, func(p access.Principal) bool { return a.allowUser(response, r, p, now) }, a.Effects)
		if !ok {
			return
		}
		if a.DB.QueryRowContext(r.Context(), "SELECT is_mcp_server_enabled FROM teams WHERE id=$1", p.TeamID).Scan(&enabled) != nil || !enabled {
			apipage.Write(response, http.StatusForbidden, map[string]any{"message": "MCP server is disabled for this team."})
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
