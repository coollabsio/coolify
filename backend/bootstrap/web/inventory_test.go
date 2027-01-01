package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"app/internal/webauth"
	"app/internal/webshell"

	"github.com/redis/go-redis/v9"
	"go.laravel.com/crypt"
)

// manifest is a frontend build with the two entries of the root view. inertia.Version needs more than 240 bytes.
var manifest = `{"resources/css/app.css": {"file": "assets/app.css"}, "resources/js/inertia/app.ts": {"file": "assets/app.js"}}` + strings.Repeat(" ", 240)

func testApp(t *testing.T) *webauth.App {
	t.Helper()
	t.Setenv("APP_KEY", crypt.GenerateKey(crypt.AES256CBC))
	t.Setenv("COOLIFY_VERSION", "4.0.0")
	config, err := webauth.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	public := t.TempDir()
	if err := os.MkdirAll(filepath.Join(public, "build"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(public, "build", "manifest.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	app, err := New(config, nil, redis.NewClient(&redis.Options{}), webshell.Files{Public: public})
	if err != nil {
		t.Fatal(err)
	}
	return app
}

// staysPHP lists the routes that Go does not serve on purpose, by the start of their name, with the reason.
var staysPHP = []struct{ prefix, reason string }{
	{"horizon.", "the pages of the Horizon package"},
	{"default.livewire.", "the classic interface"},
	{"livewire.", "the classic interface"},
	{"sanctum.", "the CSRF cookie of the Sanctum package, which no page asks for"},
}

// pendingNodeRoutes lists the routes of Nodes and clusters that wait for their port. The list can only get shorter.
const pendingNodeRoutes = "testdata/pending-node-routes.txt"

func TestWebRouteInventory(t *testing.T) {
	app := testApp(t)
	content, err := os.ReadFile(pendingNodeRoutes)
	if err != nil {
		t.Fatal(err)
	}
	pending := map[string]bool{}
	for _, name := range strings.Fields(strings.ReplaceAll(string(content), " ", "\x00")) {
		pending[strings.ReplaceAll(name, "\x00", " ")] = true
	}
	waiting, kept, used := len(pending), 0, map[string]bool{}
routes:
	for _, name := range app.Missing() {
		for _, route := range staysPHP {
			if strings.HasPrefix(name, route.prefix) {
				used[route.prefix] = true
				kept++
				continue routes
			}
		}
		if !pending[name] {
			t.Errorf("no Go handler for the route %s", name)
		}
		delete(pending, name)
	}
	for name := range pending {
		t.Errorf("remove %s from %s, because Go serves it now", name, pendingNodeRoutes)
	}
	for _, route := range staysPHP {
		if !used[route.prefix] {
			t.Errorf("no route needs the exception %s", route.prefix)
		}
	}
	pages := 0
	for _, route := range app.Table.Routes {
		if !route.PHP {
			pages++
		}
	}
	t.Logf("Go serves %d of %d web routes, %d stay in PHP on purpose, %d wait for the port of the Nodes", pages-waiting-kept, pages, kept, waiting)
}
