package servertransfer

import (
	"strings"
	"testing"

	"app/internal/apiwrite"
)

func TestDatabaseDockerRunOptionsOnImport(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options any
		valid   bool
	}{
		{"unset", nil, true},
		{"empty", "", true},
		{"valid options", "--shm-size=256m --ulimit nofile=1024:2048", true},
		{"command substitution", "--hostname=$(hostname)", false},
		{"line break", "--shm-size=256m\n--init", false},
		{"too long", strings.Repeat("a", 2001), false},
		{"list", []any{"--init"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := apiwrite.M("type", "StandalonePostgresql", "attributes", apiwrite.M("custom_docker_run_options", tc.options))
			env := apiwrite.M("databases", []any{db})
			project := apiwrite.M("environments", []any{env})
			var v validator
			v.content(apiwrite.M("projects", []any{project}))
			if tc.valid {
				if len(v.errors) != 0 {
					t.Fatalf("unexpected import errors: %v", v.errors)
				}
				return
			}
			const field = "projects.0.environments.0.databases.0.attributes.custom_docker_run_options"
			if !strings.Contains(strings.Join(v.errors, "\n"), field) {
				t.Fatalf("expected import error for %s, got %v", field, v.errors)
			}
		})
	}
}
