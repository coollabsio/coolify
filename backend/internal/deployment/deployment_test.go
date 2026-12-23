package deployment

import (
	"os"
	"strings"
	"testing"

	"app/internal/golden"
)

func TestApplicationDeploy(t *testing.T) {
	// Railpack's build cache hash depends on the fixture installation's key.
	// Only use the versioned PHP test configuration, never the runtime environment.
	data, err := os.ReadFile("../../../.env.testing")
	if err != nil {
		t.Fatal(err)
	}
	var key string
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "APP_KEY="); ok {
			key = strings.Trim(strings.TrimSpace(value), "'\"")
			break
		}
	}
	if key == "" {
		t.Fatal("missing test installation key")
	}
	// These public pins mirror GIT_PINNED_HOST_KEYS in bootstrap/helpers/applications.php.
	pins, err := os.ReadFile("testdata/provider_known_hosts")
	if err != nil {
		t.Fatal(err)
	}
	cases, err := golden.Load("../../../tests/Fixtures/golden/applications")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) < 40 {
		t.Fatalf("expected at least 40 application fixtures, loaded %d", len(cases))
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			got, err := Plan(c.Fixture, string(pins), []byte(key))
			if err != nil {
				t.Fatal(err)
			}
			if err := golden.Compare(c.Expected, got); err != nil {
				t.Fatal(err)
			}
		})
	}
}
