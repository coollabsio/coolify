package webshell

import (
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"app/internal/inertia"
	"app/internal/phpvalue"
)

// PHP is the reference of these functions. Without PHP the test has nothing to compare with.
func php(t *testing.T, code string, input []string) []string {
	t.Helper()
	path, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not installed")
	}
	command := exec.Command(path, "-r", `foreach (explode("\x01", stream_get_contents(STDIN)) as $line) { [$a, $b] = explode("\x02", $line); echo `+code+`, "\x01"; }`)
	command.Stdin = strings.NewReader(strings.Join(input, "\x01"))
	out, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x01"), "\x01")
}

func pairs(alphabet []string, count int) []string {
	random := rand.New(rand.NewPCG(1, 2))
	word := func() string {
		out := ""
		for range random.IntN(9) {
			out += alphabet[random.IntN(len(alphabet))]
		}
		return out
	}
	list := make([]string, count)
	for i := range list {
		list[i] = word() + "\x02" + word()
	}
	return list
}

func sign(n int) string {
	switch {
	case n < 0:
		return "-1"
	case n > 0:
		return "1"
	}
	return "0"
}

func TestNaturalOrderEqualsPHP(t *testing.T) {
	list := pairs([]string{"0", "0", "1", "2", "10", "a", "A", "b", " ", ".", "-", "é", "_"}, 20000)
	for i, want := range php(t, `strnatcasecmp($a, $b) <=> 0`, list) {
		a, b, _ := strings.Cut(list[i], "\x02")
		if got := sign(phpvalue.CompareNatural(a, b)); got != want {
			t.Fatalf("%q and %q: got %s, want %s", a, b, got, want)
		}
	}
}

func TestVersionOrderEqualsPHP(t *testing.T) {
	list := pairs([]string{"1", "2", "10", ".", ".", "-", "beta", "alpha", "rc", "RC", "dev", "nightly", "p", "+", "0"}, 20000)
	for i := range list {
		// Every version of Coolify starts with a number.
		list[i] = "4" + strings.Replace(list[i], "\x02", "\x024", 1)
	}
	for i, want := range php(t, `version_compare($a, $b)`, list) {
		a, b, _ := strings.Cut(list[i], "\x02")
		if got := sign(phpvalue.CompareVersions(a, b)); got != want {
			t.Fatalf("%q and %q: got %s, want %s", a, b, got, want)
		}
	}
}

func TestPagePropsCannotLeaveTheScript(t *testing.T) {
	const value = "</script><!--\\\"'&/ "
	text, err := script(inertia.P("name", value))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(text, "<>&'") || strings.Contains(text, " ") {
		t.Fatalf("got %s", text)
	}
	if got := php(t, `json_decode($a)->name`, []string{text + "\x02"})[0]; got != value {
		t.Fatalf("PHP reads %q", got)
	}
}

func TestLayoutMarkersInPropsStayText(t *testing.T) {
	if phpvalue.EscapeHTML(`"><script>'&`) != "&quot;&gt;&lt;script&gt;&#039;&amp;" {
		t.Error("the title is not escaped")
	}
	if theme("#fff,red;}</script>,000,111") != "" || theme("#FFF 000000,abc123, 111") != "#ffffff,#000000,#abc123,#111111" {
		t.Error("the theme accepts more than colors")
	}
}

func TestDevelopmentAssetsComeFromVite(t *testing.T) {
	hot := filepath.Join(t.TempDir(), "hot")
	manifest := []byte(`{"resources/css/app.css":{"file":"app.css"},"resources/js/inertia/app.ts":{"file":"app.js"}}`)
	for _, test := range []struct {
		name, server, path string
		manifest           []byte
		app                string
	}{
		{"Vite runs", "https://vite.test:5173\n", hot, nil, `src="https://vite.test:5173/resources/js/inertia/app.ts"`},
		{"Vite runs next to a build", "https://vite.test:5173", hot, manifest, `src="https://vite.test:5173/resources/js/inertia/app.ts"`},
		{"Vite stopped", "", hot, manifest, `src="{{root}}/build/app.js"`},
		{"Vite stopped without a build", "", hot, nil, ""},
		{"an installation ignores the file", "https://vite.test:5173", "", manifest, `src="{{root}}/build/app.js"`},
	} {
		os.Remove(hot)
		if test.server != "" {
			if err := os.WriteFile(hot, []byte(test.server), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		d, err := NewDocument(test.manifest, test.path)
		if err != nil {
			t.Fatal(test.name, err)
		}
		if _, app, err := d.tags(); !strings.Contains(app, test.app) || (err != nil) != (test.app == "") {
			t.Errorf("%s: got %q, %v", test.name, app, err)
		}
	}
}
