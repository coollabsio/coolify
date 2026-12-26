package bootstrap

import (
	"strings"
	"testing"

	"app/internal/access"
	"app/internal/api"
	"app/internal/mcp"

	"go.laravel.com/crypt"
)

// A tool action without its Go route would reply 404, although PHP serves it.
func TestMCPToolsHaveTheirAPIRoutes(t *testing.T) {
	t.Setenv("APP_KEY", crypt.GenerateKey(crypt.AES256CBC))
	for _, on := range []bool{false, true} {
		a := api.App{Extended: true, ProjectWrites: true, Writes: true, MCPServer: on, Effects: &access.Effects{}}
		router, err := Router(&a)
		if err != nil {
			t.Fatal(err)
		}
		registered := map[string]bool{}
		for _, r := range router.Routes() {
			for _, method := range r.Methods {
				registered[method+" /"+placeholders(strings.TrimLeft(r.URI, "/"))] = true
			}
		}
		if registered["POST /mcp"] != on {
			t.Errorf("the MCP route exists: %v, want %v", !on, on)
		}
		for _, route := range mcp.Routes() {
			if !registered[placeholders(route)] {
				t.Errorf("an MCP tool needs %s", route)
			}
		}
	}
}

// placeholders makes the names of path parameters equal.
func placeholders(route string) string {
	parts := strings.Split(route, "/")
	for i, part := range parts {
		if strings.HasPrefix(part, "{") {
			parts[i] = "{}"
		}
	}
	return strings.Join(parts, "/")
}
