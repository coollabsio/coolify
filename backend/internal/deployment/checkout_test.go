package deployment

import (
	"os"
	"strings"
	"testing"

	"app/internal/golden"
)

func TestCheckoutStopsWhenForkCommitChanges(t *testing.T) {
	pins, err := os.ReadFile("testdata/provider_known_hosts")
	if err != nil {
		t.Fatal(err)
	}
	cases, err := golden.Load("../../../tests/Fixtures/golden/applications")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if c.Name != "compose-fork-preview" {
			continue
		}
		// Resolve the branch normally, then simulate a different checked-out
		// revision before the planner reads any Compose or build input.
		replies := c.Fixture["server_replies"].([]any)
		c.Fixture["server_replies"] = append([]any{map[string]any{"match": "rev-parse HEAD", "stdout": strings.Repeat("a", 40)}}, replies...)
		got := PlanComposeFork(c.Fixture, string(pins))
		if got.Error == nil || *got.Error != "fork commit needs approval" || len(got.Calls) == 0 || !strings.Contains(got.Calls[len(got.Calls)-1].Script, "rev-parse HEAD") {
			t.Fatal("checkout must stop at the fork revision check")
		}
		return
	}
	t.Fatal("missing fork preview fixture")
}
