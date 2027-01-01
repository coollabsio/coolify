package secretmanager

import (
	"slices"
	"testing"
)

func TestReferences(t *testing.T) {
	if got := Malformed("{{vault.A}} {{ vault.URLS.A }} {{vault.a.b.c}} {{ vault.URLS.A }} {{vault}}"); !slices.Equal(got, []string{"{{ vault.URLS.A }}", "{{vault.a.b.c}}"}) {
		t.Errorf("malformed: %q", got)
	}
	secrets := map[string]string{"A": "$1 {{vault.B}}", "urls.B": "two"}
	if got, want := substitute("x{{ vault.A }}-{{vault.default.A}}-{{vault.urls.B}}-{{vault.C}}", secrets), "x$1 {{vault.B}}-$1 {{vault.B}}-two-{{vault.C}}"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	for _, name := range []any{"", "A", "-a", "a.b", nil, 5} {
		if ValidSource(name) {
			t.Errorf("%v is not a source name", name)
		}
	}
}

func TestComposeReadsTheSecretUnchanged(t *testing.T) {
	for secret, want := range map[string]string{`a#$b`: `'a#$b'`, `it's $5 "x"`: `"it's $$5 \"x\""`, `end\`: `"end\\"`, "": "''"} {
		if got := Dotenv(secret); got != want {
			t.Errorf("%q: got %s, want %s", secret, got, want)
		}
	}
	if got := ComposeFile("a$$b$"); got != "a$$$$b$$" {
		t.Error(got)
	}
}

func TestEncodePathKeepsEscapes(t *testing.T) {
	for path, want := range map[string]string{"kv/data/a b/ü": "kv/data/a%20b/%C3%BC", "a%20b": "a%20b", "50%": "50%25", "5%x %2": "5%25x%20%252", "a%zz": "a%25zz"} {
		if got := encodePath(path); got != want {
			t.Errorf("%q: got %q, want %q", path, got, want)
		}
	}
}
