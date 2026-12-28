package loadcompose

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"app/internal/apiwrite"
	"app/internal/gitclone"
	"app/internal/remote"
	"app/internal/runtimestore"
)

func TestRepositoryPathStaysInTheRepository(t *testing.T) {
	for path, want := range map[string]string{"db.yaml": "stack/db.yaml", "../db.yaml": "db.yaml", "./a//b/../c.yaml": "stack/a/c.yaml"} {
		if got, err := repositoryPath(path, "stack", "include path"); got != want || err != nil {
			t.Errorf("%s: got %q, %v", path, got, err)
		}
	}
	for _, path := range []any{"../../db.yaml", "/etc/passwd", "https://example.com/db.yaml", "${FILE}", 5, ""} {
		if got, err := repositoryPath(path, "stack", "include path"); err == nil {
			t.Errorf("%v: got %q without an error", path, got)
		}
	}
}

func TestIncludesAreFoundLikeTheFileIsLoaded(t *testing.T) {
	for source, want := range map[string]bool{
		"services: {}\n": false, "include: [a.yml]\n": true, "include: !reset [a.yml]\n": true, "\uFEFFinclude: [a.yml]\n": true,
		"include: [a.yml]\nx-web:\n  &web\n  image: nginx\nservices:\n  web:\n    <<: *web\n    ports: !override ['80:80']\n": true,
		"include: [a.yml]\nx-web: &web {image: nginx}\nservices:\n  web: [" + strings.Repeat("*web,", 150) + "]\n":            true,
	} {
		if got := HasIncludes(source); got != want {
			t.Errorf("%.60q: got %t", source, got)
		}
	}
}

func TestTheCloneChecksTheSavedHostKeys(t *testing.T) {
	client, err := runtimestore.Open("sqlite:" + filepath.Join(t.TempDir(), "runtime.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	record := func(repository string) *apiwrite.Record {
		app := (&apiwrite.Unit{Service: &apiwrite.Service{}}).New("application")
		if err := app.Set("git_repository", repository); err != nil {
			t.Fatal(err)
		}
		if err := app.Set("git_branch", "main"); err != nil {
			t.Fatal(err)
		}
		return app
	}
	for _, test := range []struct{ repository, port string }{
		{"git@git.example.com:org/repo.git", ""},
		{"ssh://git@git.example.com:2222/org/repo.git", ""},
		{"git@git.example.com:2222/org/repo.git", "2222"},
	} {
		t.Run(test.repository, func(t *testing.T) {
			d := &Deps{Credentials: &gitclone.Credentials{}, Cache: remote.RedisCache{Values: client, Locks: client}}
			r, err := newRepository(t.Context(), d, record(test.repository), "test")
			if err != nil {
				t.Fatal(err)
			}
			command := r.clone("/checkout", true, true, true)
			match := regexp.MustCompile(`GIT_SSH_COMMAND="ssh -F /root/\.ssh/coolify_git_test\.config([^"]*)" git clone`).FindStringSubmatch(command)
			if match == nil {
				t.Fatalf("the clone has no SSH command: %s", command)
			}
			port := ""
			if found := regexp.MustCompile(`-p (\d+)`).FindStringSubmatch(match[1]); found != nil {
				port = found[1]
			}
			if port != test.port {
				t.Errorf("the clone port is %q, want %q: %s", port, test.port, match[1])
			}
			if !strings.Contains(match[1], gitclone.OwnKey) {
				t.Errorf("the clone has no root key option: %s", match[1])
			}
		})
	}
}

func TestTagsDoNotHideFilesOutsideTheRepository(t *testing.T) {
	for _, source := range []string{
		"services:\n  a:\n    extends: {file: ../x.yml}\n", "services:\n  a:\n    extends: !override {file: ../x.yml}\n", "services: !override\n  a: !override\n    extends: {file: !override ../x.yml}\n",
		"include: [../x.yml]\n", "\uFEFFinclude: [../x.yml]\n", "x-a:\n  &a\n  extends: {file: ../x.yml}\nservices:\n  a:\n    <<: *a\n", "include: !override [../x.yml]\n",
	} {
		run := func(_ context.Context, _ bool, commands ...string) (string, error) {
			if strings.Contains(commands[0], "version") {
				return "9.9.9", nil
			}
			return source, nil
		}
		_, err := Flatten(t.Context(), run, "/checkout", "/flat", "compose.yml", "")
		if refused := (*Refused)(nil); !errors.As(err, &refused) {
			t.Errorf("%q: %v", source, err)
		}
	}
}
