package loadcompose

import (
	"context"
	"errors"
	"strings"
	"testing"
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

func TestTagsDoNotHideFilesOutsideTheRepository(t *testing.T) {
	for _, source := range []string{
		"services:\n  a:\n    extends: {file: ../x.yml}\n", "services:\n  a:\n    extends: !override {file: ../x.yml}\n", "services: !override\n  a: !override\n    extends: {file: !override ../x.yml}\n",
		"include: [../x.yml]\n", "include: !override [../x.yml]\n",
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
