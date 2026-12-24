package loadcompose

import "testing"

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
