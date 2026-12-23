package deployment

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"app/internal/golden"
)

func TestRollingUpdatePreservesConcurrentDeployments(t *testing.T) {
	// The same old container should be the only target even when the inventory
	// also contains previews, another application and a concurrent deployment.
	pins, err := os.ReadFile("testdata/provider_known_hosts")
	if err != nil {
		t.Fatal(err)
	}
	cases, err := golden.Load("../../../tests/Fixtures/golden/applications")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if c.Name != "rolling-update" {
			continue
		}
		fixture := c.Fixture
		id := fixture["application"].(map[string]any)["uuid"].(string)
		row := func(name, app string, pr int) string {
			return fmt.Sprintf("\n"+`{"Names":"%s","State":"running","Labels":"coolify.applicationUuid=%s,coolify.pullRequestId=%d"}`, name, app, pr)
		}
		for _, raw := range fixture["server_replies"].([]any) {
			reply := raw.(map[string]any)
			if !strings.Contains(reply["match"].(string), "label=coolify.applicationUuid=") {
				continue
			}
			old := reply["stdout"].(string)
			initial := old + row("preview", id, 42) + row("other", "other-app", 0)
			reply["stdout"] = []any{initial, initial, initial + row("concurrent", id, 0)}
			if err := golden.Compare(c.Expected, PlanImage(fixture, string(pins))); err != nil {
				t.Fatal(err)
			}
			return
		}
		t.Fatal("missing container inventory")
	}
	t.Fatal("missing rolling update fixture")
}

func TestRollingUpdateProxyDrain(t *testing.T) {
	retry := `{"traefik.http.middlewares.retry-app.retry.attempts":"5"}`
	for _, tc := range []struct {
		name, newLabels, oldLabels string
		changed, immediate         bool
	}{
		{"non-proxy changes", `{"coolify.version":"new"}`, `{"coolify.version":"old"}`, false, false},
		{"new retry middleware", retry, "{}", true, true},
		{"existing retry middleware", retry, "{}\n" + retry, true, false},
		{"changed Caddy route", `{"caddy_0":"example.org"}`, "{}", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed, immediate := proxyChanges(tc.newLabels + "\n" + tc.oldLabels)
			if changed != tc.changed || immediate != tc.immediate {
				t.Fatalf("changed=%t immediate=%t", changed, immediate)
			}
		})
	}
}
