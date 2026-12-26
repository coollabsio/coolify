package bootstrap

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"app/internal/api"
)

// LaravelGoApiParityTest supplies a private schema and synthetic credentials.
func TestPilotCLI(t *testing.T) {
	fixture := os.Getenv("LARAVEL_GO_CLI_FIXTURE")
	if fixture == "" {
		t.Skip("set COOLIFY_TEST_CLI when running scripts/test-laravel-go")
	}
	var f struct{ Token, Project, Team string }
	cli := os.Getenv("COOLIFY_TEST_CLI")
	if !filepath.IsAbs(cli) || json.Unmarshal([]byte(fixture), &f) != nil || f.Token == "" {
		t.Fatal("expected an absolute CLI path and the parity fixture")
	}
	db, err := openDB(os.Getenv("DATABASE_URL"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var schema, database string
	if err := db.QueryRow("SELECT current_schema(), current_database()").Scan(&schema, &database); err != nil ||
		database != "coolify_testing" || !strings.HasPrefix(schema, "laravel_go_") || schema != os.Getenv("LARAVEL_GO_TEST_SCHEMA") {
		t.Fatal("expected the private parity schema")
	}
	a := &api.App{DB: db, ProjectWrites: true, Rate: 200, Failed: 30}
	if err := EnableEffects(a, os.Getenv("COOLIFY_ROOT")); err != nil {
		t.Fatal(err)
	}
	defer a.Effects.Redis.Close()
	defer a.Effects.Writer.Close()
	h, err := Handler(a)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()

	// Keep the synthetic token out of command arguments and the user's CLI config.
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "coolify")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	config, err := json.Marshal(map[string]any{"instances": []map[string]any{
		{"name": "pilot", "default": true, "fqdn": server.URL, "token": f.Token},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), config, 0600); err != nil {
		t.Fatal(err)
	}

	run := func(out any, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, cli, append(args, "--format", "json")...)
		cmd.Dir = home
		// Block the CLI's automatic HTTPS update check. The API uses loopback HTTP.
		cmd.Env = []string{"HOME=" + home, "HTTPS_PROXY=http://127.0.0.1:0"}
		data, err := cmd.Output()
		if err != nil {
			t.Fatalf("CLI %s: %v", args, err)
		}
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("CLI %s: invalid JSON: %v", args, err)
		}
	}
	type item struct{ UUID, Name string }
	for _, args := range [][]string{{"project", "update", f.Project, "--name", "CLI store"}, {"project", "get", f.Project}} {
		var got item
		run(&got, args...)
		if got.UUID != f.Project || got.Name != "CLI store" {
			t.Fatalf("CLI %s: expected updated project", args)
		}
	}
	var team item
	run(&team, "teams", "current")
	if team.Name != f.Team {
		t.Fatal("CLI returned a different team")
	}
	for _, check := range []struct {
		args []string
		name string
	}{
		{[]string{"teams", "list"}, f.Team},
		{[]string{"tag", "list"}, "alpha"},
		{[]string{"project", "environments", "list", f.Project}, "staging"},
	} {
		var got []item
		run(&got, check.args...)
		if !slices.ContainsFunc(got, func(i item) bool { return i.Name == check.name }) {
			t.Fatalf("CLI %s: fixture missing", check.args)
		}
	}
}
