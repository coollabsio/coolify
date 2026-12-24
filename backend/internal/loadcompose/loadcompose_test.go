package loadcompose

import (
	"database/sql"
	"slices"
	"testing"
)

func TestAddress(t *testing.T) {
	gitlab := &source{htmlURL: "https://gitlab.example.com", user: "git", port: sql.NullInt64{Int64: 2222, Valid: true}}
	for _, test := range []struct {
		text           string
		deployKey      bool
		src            *source
		location, port string
	}{
		{"https://git.example.com/acme/shop.git", false, nil, "https://git.example.com/acme/shop.git", "22"},
		{"https://git.example.com:8443/acme/shop.git", false, nil, "https://git.example.com:8443/acme/shop.git", "8443"},
		{"git@git.example.com:acme/shop.git", true, nil, "git@git.example.com:acme/shop.git", "22"},
		{"git@git.example.com:2222/acme/shop.git", true, nil, "git@git.example.com:acme/shop.git", "2222"},
		{"ssh://git@git.example.com:2222/acme/shop.git", true, nil, "ssh://git@git.example.com:2222/acme/shop.git", "2222"},
		{"acme/shop", true, gitlab, "ssh://git@gitlab.example.com:2222/acme/shop", "2222"},
	} {
		if location, port := address(test.text, test.deployKey, test.src); location != test.location || port != test.port {
			t.Errorf("%s: got %s and port %s", test.text, location, port)
		}
	}
}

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

func TestSavedHostKeysCannotReplaceTheKeyOfAPublishedHost(t *testing.T) {
	got := savedHostKeys("git.example.com  ssh-ed25519 AAAAC3Nz\r\ngithub.com ssh-ed25519 AAAAOther\nnot a key\ngit.example.com ssh-ed25519 AAAAC3Nz\n")
	if want := []string{"git.example.com ssh-ed25519 AAAAC3Nz"}; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}
