package access

import (
	"encoding/csv"
	"net/http"
	"os"
	"strings"
	"testing"
)

// A route without its own case gets the default ability of its method, which can be weaker than the one of PHP.
// tests/Feature/LaravelGoRouteAbilitiesTest.php compares the file with routes/api.php.
func TestRouteAbilitiesAreThoseOfPHP(t *testing.T) {
	f, err := os.Open("../../../docs/laravel-go-api.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, row := range rows[1:] {
		method, uri, want := row[0], row[1], row[7]
		if want == "" {
			continue // The route has no token, or accepts each token.
		}
		for _, kind := range []string{"applications", "databases", "services"} {
			path := strings.Replace(uri, "{resource_type}", kind, 1)
			got := strings.Join(routeAbilities(&http.Request{Method: method, Pattern: method + " " + path}), " and ")
			if got = strings.ReplaceAll(got, ",", " or "); got != want {
				t.Errorf("%s %s needs %q in Go and %q in PHP", method, path, got, want)
			}
			checked++
		}
	}
	if checked < 1000 {
		t.Errorf("checked only %d routes", checked)
	}
}
