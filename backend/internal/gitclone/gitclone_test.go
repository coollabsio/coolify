package gitclone

import (
	"database/sql"
	"slices"
	"testing"
)

func TestAddress(t *testing.T) {
	gitlab := &Source{HTMLURL: "https://gitlab.example.com", User: "git", Port: sql.NullInt64{Int64: 2222, Valid: true}}
	for _, test := range []struct {
		text           string
		deployKey      bool
		src            *Source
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

func TestSavedHostKeysCannotReplaceTheKeyOfAPublishedHost(t *testing.T) {
	got := SavedHostKeys("git.example.com  ssh-ed25519 AAAAC3Nz\r\ngithub.com ssh-ed25519 AAAAOther\nnot a key\ngit.example.com ssh-ed25519 AAAAC3Nz\n")
	if want := []string{"git.example.com ssh-ed25519 AAAAC3Nz"}; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}
