package access

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

// Bridge marks a request that the MCP server sends to an API route in this
// process. The /mcp request already passed the limits, and the MCP switches
// apply instead of the API switch. A client cannot set a context value.
type Bridge struct {
	Sensitive bool // The Principal.Sensitive of the API route.
}

type bridgeKey struct{}

// WithBridge returns the context of such a request.
func WithBridge(ctx context.Context) (context.Context, *Bridge) {
	bridge := &Bridge{}
	return context.WithValue(ctx, bridgeKey{}, bridge), bridge
}

// BridgeOf is nil for a request of a client.
func BridgeOf(ctx context.Context) *Bridge {
	bridge, _ := ctx.Value(bridgeKey{}).(*Bridge)
	return bridge
}

// AuditEvent names an API audit event: the MCP server records api.x as mcp.x.
func AuditEvent(ctx context.Context, event string) string {
	if name, api := strings.CutPrefix(event, "api."); api && BridgeOf(ctx) != nil {
		return "mcp." + name
	}
	return event
}

// ServerGrants are the servers of a token with server grants.
func (p Principal) ServerGrants() []string { return p.servers }

// CheckAddress is the ApiIpAllowed middleware, for a route that runs it before
// the sign-in. The code is 0 for an allowed client.
func CheckAddress(r *http.Request, db *sql.DB, cloud bool) (int, string) {
	if cloud {
		return 0, ""
	}
	return instanceDenial(r, db, false)
}

const mcpPath = "/mcp"

// denyMCP tells an MCP client that its token exceeds the access of its owner.
// MCP clients often read an error only from a 200 reply.
func denyMCP(w http.ResponseWriter, r *http.Request) {
	var request struct{ ID any }
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20))
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	_ = decoder.Decode(&request)
	if text, ok := request.ID.(string); ok {
		if request.ID = strings.TrimSpace(text); request.ID == "" {
			request.ID = nil
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "error": map[string]any{"code": -32003, "message": exceedsMessage}})
}
