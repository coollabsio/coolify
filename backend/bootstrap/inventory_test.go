package bootstrap

import (
	"encoding/csv"
	"os"
	"strings"
	"testing"

	"app/internal/access"
	"app/internal/api"

	"go.laravel.com/crypt"
)

// Registration does not imply behavior parity. The PHP comparisons exercise
// the registered handlers. This guard tracks missing and unexpected routes.
func TestRouteInventory(t *testing.T) {
	f, err := os.Open("../../docs/laravel-go-api.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("APP_KEY", crypt.GenerateKey(crypt.AES256CBC))
	a := api.App{Extended: true, ProjectWrites: true, Writes: true, Effects: &access.Effects{}}
	rt, err := Router(&a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Handler(); err != nil {
		t.Fatal(err)
	}
	registered := map[string]bool{}
	for _, r := range rt.Routes() {
		for _, m := range r.Methods {
			if m == "HEAD" {
				continue
			}
			key := m + " " + r.URI
			if registered[key] {
				t.Errorf("duplicate %s", key)
			}
			registered[key] = true
		}
	}
	counts := map[string]int{}
	missing := 0
	for _, row := range rows[1:] {
		key := row[0] + " " + row[1]
		paths := []string{key}
		if strings.Contains(key, "{resource_type}") {
			paths = nil
			for _, kind := range []string{"applications", "databases", "services"} {
				paths = append(paths, strings.Replace(key, "{resource_type}", kind, 1))
			}
		}
		complete := true
		for _, p := range paths {
			if !registered[p] {
				complete = false
			}
			delete(registered, p)
		}
		if !complete {
			t.Logf("PHP only: %s", key)
			missing++
			continue
		}
		counts[row[0]]++
	}
	for key := range registered {
		t.Errorf("not in inventory: %s", key)
	}
	if missing > 0 {
		t.Error("a PHP operation has no Go route")
	}
	t.Logf("Registered %d of %d PHP operations %v, %d remaining", len(rows)-1-missing, len(rows)-1, counts, missing)
}

func TestExtendedRoutesRequireOptIn(t *testing.T) {
	t.Setenv("APP_KEY", crypt.GenerateKey(crypt.AES256CBC))
	for _, a := range []*api.App{
		{ProjectWrites: true, Writes: true, Effects: &access.Effects{}},
		{Extended: true, Effects: &access.Effects{}},
		{Extended: true, ProjectWrites: true, Writes: true},
	} {
		rt, err := Router(a)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rt.Routes() {
			for _, m := range r.Methods {
				if m == "HEAD" {
					continue
				}
				if m == "GET" {
					if !a.Extended && r.URI == "/api/v1/deploy" {
						t.Error("legacy controls enabled by default")
					}
					continue
				}
				if !a.Extended && m == "PATCH" && r.URI == "/api/v1/projects/{uuid}" {
					continue
				}
				t.Errorf("unexpected write route %s %s", m, r.URI)
			}
		}
	}
}
