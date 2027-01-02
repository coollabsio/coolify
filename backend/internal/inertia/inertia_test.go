package inertia

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestVersionEqualsPHPHash(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("requires PHP")
	}
	raw, err := exec.Command(php, "-r", `mt_srand(3); foreach ([241, 255, 256, 257, 1023, 1024, 1025, 1088, 1089, 2048, 2049, 4096, 70001] as $n) {
 $s = ''; for ($i = 0; $i < $n; $i++) { $s .= chr(mt_rand(0, 255)); } echo base64_encode($s).' '.hash('xxh128', $s)."\n"; }`).Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 13 {
		t.Fatal(len(lines))
	}
	for _, line := range lines {
		encoded, want, _ := strings.Cut(line, " ")
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := Version(data); err != nil || got != want {
			t.Errorf("%d bytes: %s, want %s (%v)", len(data), got, want, err)
		}
	}
	if _, err := Version([]byte("{}")); err == nil {
		t.Error("a short manifest must give an error, not a wrong version")
	}
}

// Expected values come from the PropsResolver rules of inertia-laravel 3.
func TestPartialReloads(t *testing.T) {
	for name, test := range map[string]struct{ component, only, except, want string }{
		"first load":        {"", "", "", `{"component":"Page","props":{"errors":{},"user":{"id":1,"name":"a"},"list":[1]},"url":"/p","version":"v","sharedProps":["errors","user"],"deferredProps":{"default":["slow"],"other":["slower"]}}`},
		"another component": {"Other", "slow", "", `{"component":"Page","props":{"errors":{},"user":{"id":1,"name":"a"},"list":[1]},"url":"/p","version":"v","sharedProps":["errors","user"],"deferredProps":{"default":["slow"],"other":["slower"]}}`},
		"deferred":          {"Page", "slow,slower", "", `{"component":"Page","props":{"errors":{},"slow":2,"slower":3},"url":"/p","version":"v","sharedProps":["errors","user"]}`},
		"nested":            {"Page", "user.name,extra", "", `{"component":"Page","props":{"errors":{},"user":{"name":"a"},"extra":4},"url":"/p","version":"v","sharedProps":["errors","user"]}`},
		"except":            {"Page", "", "user.id,slow,slower,extra", `{"component":"Page","props":{"errors":{},"user":{"name":"a"},"list":[1]},"url":"/p","version":"v","sharedProps":["errors","user"]}`},
	} {
		t.Run(name, func(t *testing.T) {
			page := Page{Component: "Page", URL: "/p", Version: "v",
				Shared: P("errors", Always(Props{}), "user", P("id", 1, "name", "old")),
				Props: P("user", P("id", 1, "name", "a"), "list", []int{1}, "slow", Defer(func() (any, error) { return 2, nil }),
					"slower", Defer(func() (any, error) { return 3, nil }, "other"), "extra", Optional(func() (any, error) { return 4, nil }))}
			r := httptest.NewRequest("GET", "/p", nil)
			r.Header.Set("X-Inertia-Partial-Component", test.component)
			r.Header.Set("X-Inertia-Partial-Data", test.only)
			r.Header.Set("X-Inertia-Partial-Except", test.except)
			got, err := page.Resolve(r)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(got)
			if string(raw) != test.want {
				t.Fatalf("got  %s\nwant %s", raw, test.want)
			}
		})
	}
}

func TestSkippedPropsDoNotRun(t *testing.T) {
	failing := Lazy(func() (any, error) { return nil, errors.New("ran") })
	page := Page{Component: "Page", Props: P("a", failing, "b", 1)}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Inertia-Partial-Component", "Page")
	r.Header.Set("X-Inertia-Partial-Data", "b")
	if _, err := page.Resolve(r); err != nil {
		t.Fatal("a prop that was not asked for ran")
	}
	r.Header.Set("X-Inertia-Partial-Data", "a")
	if _, err := page.Resolve(r); err == nil {
		t.Fatal("the error of a prop was lost")
	}
}
