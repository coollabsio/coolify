package config

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// environments.json has the results of testdata/laravel.php, which asks Laravel. With COOLIFY_TEST_PHP=1 the test runs PHP
// too, and with COOLIFY_TEST_PHP=update it writes the file.
type example struct {
	Name       string
	Container  map[string]string `json:",omitempty"`
	File       string            `json:",omitempty"`
	Production string            `json:",omitempty"` // .env.production
	Want       map[string]string `json:",omitempty"`
	Fails      bool              `json:",omitempty"`
	Differs    string            `json:",omitempty"` // Why Go does not follow PHP.
}

const table = "testdata/environments.json"

func TestEnvironmentsMatchPHP(t *testing.T) {
	raw, err := os.ReadFile(table)
	if err != nil {
		t.Fatal(err)
	}
	var examples []example
	if err := json.Unmarshal(raw, &examples); err != nil {
		t.Fatal(err)
	}
	php := os.Getenv("COOLIFY_TEST_PHP")
	for i := range examples {
		x := &examples[i]
		t.Run(x.Name, func(t *testing.T) {
			root := t.TempDir()
			write(t, root, ".env", x.File)
			if x.Production != "" {
				write(t, root, ".env.production", x.Production)
			}
			write(t, root, "release.json", `{"stable":{"coolify":"4.9.1"}}`)
			if php != "" && x.Differs == "" {
				want, ok := fromPHP(t, root, x)
				if php == "update" {
					x.Want, x.Fails = want, !ok
				} else if x.Fails == ok || !maps.Equal(want, x.Want) {
					t.Errorf("PHP gives fails=%v %v\nthe table has fails=%v %v", !ok, want, x.Fails, x.Want)
				}
			}
			var container []string
			for name, value := range x.Container {
				container = append(container, name+"="+value)
			}
			got, err := Environment(root, container)
			if (err != nil) != x.Fails {
				t.Fatalf("error %v, want an error: %v", err, x.Fails)
			}
			if err != nil {
				for _, text := range []string{x.File, x.Container["DATABASE_URL"], x.Container["DB_PASSWORD"]} {
					for secret := range strings.FieldsSeq(text) {
						if strings.Contains(secret, "s3cret") && strings.Contains(err.Error(), "s3cret") {
							t.Errorf("the error shows a value: %v", err)
						}
					}
				}
				return
			}
			if got["COOLIFY_ROOT"] != root {
				t.Errorf("COOLIFY_ROOT is %q", got["COOLIFY_ROOT"])
			}
			delete(got, "COOLIFY_ROOT")
			names := slices.Sorted(maps.Keys(got))
			for _, name := range slices.Sorted(maps.Keys(x.Want)) {
				if !slices.Contains(names, name) {
					t.Errorf("%s is missing", name)
				}
			}
			for _, name := range names {
				if want, found := x.Want[name]; !found || got[name] != want {
					t.Errorf("%s = %q, want %q (in the table: %v)", name, got[name], want, found)
				}
			}
		})
	}
	if php == "update" {
		var out bytes.Buffer
		encoder := json.NewEncoder(&out)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(examples); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(table, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func write(t *testing.T, root, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// fromPHP returns the environment that laravel.php gives to a Go program.
func fromPHP(t *testing.T, root string, x *example) (map[string]string, bool) {
	t.Helper()
	repository, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"app", "artisan", "bootstrap", "composer.json", "config", "database", "lang", "resources", "public", "routes", "templates", "upstream.json", "vendor"} {
		if err := os.Symlink(filepath.Join(repository, name), filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"framework/cache/data", "framework/views", "framework/sessions", "logs", "app"} {
		if err := os.MkdirAll(filepath.Join(root, "storage", name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	added := map[string]string{"PATH": os.Getenv("PATH"), "APP_BASE_PATH": root, "COOLIFY_ROOT": root,
		"APP_CONFIG_CACHE": root + "/none.php", "APP_ROUTES_CACHE": root + "/none.php", "APP_EVENTS_CACHE": root + "/none.php",
		"APP_SERVICES_CACHE": root + "/services.php", "APP_PACKAGES_CACHE": root + "/packages.php"}
	command := exec.Command("php", "-d", "variables_order=EGPCS", filepath.Join(repository, "backend/internal/config/testdata/laravel.php"), "/usr/bin/env", "-0")
	for _, variables := range []map[string]string{added, x.Container} {
		for name, value := range variables {
			command.Env = append(command.Env, name+"="+value)
		}
	}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		t.Logf("PHP: %v %s", err, stderr.String())
		return nil, false
	}
	result := map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		name, value, _ := strings.Cut(line, "=")
		if _, extra := added[name]; !extra {
			result[name] = value
		}
	}
	// PHP reads release.json of the repository, because config is a link here.
	if version, err := stableVersion(repository); err == nil && result["COOLIFY_VERSION"] == version {
		result["COOLIFY_VERSION"] = "4.9.1"
	}
	// Set by the shell that nobody started, and by PHP.
	for _, name := range []string{"SHELL_VERBOSITY", "LINES", "COLUMNS"} {
		delete(result, name)
	}
	return result, true
}
