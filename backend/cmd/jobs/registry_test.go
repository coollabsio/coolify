package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	// Add the package of a live handler that replaced a synthetic one.
	_ "app/internal/jobs/backups"
	_ "app/internal/jobs/hooks"
	_ "app/internal/jobs/messages"
	_ "app/internal/jobs/misc"
	_ "app/internal/jobs/ops"
	_ "app/internal/jobs/servers"
	"app/internal/live"
)

// The job registry must use real PHP job names. New job classes must get a
// handler, here or in the live worker, before the gap can grow.
func TestJobRegistryCoverage(t *testing.T) {
	entries, err := os.ReadDir("../../../app/Jobs")
	if err != nil {
		t.Fatal(err)
	}
	names := make(map[string]bool)
	var remaining []string
	for _, f := range entries {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".php") {
			continue
		}
		name := strings.TrimSuffix(f.Name(), ".php")
		names[name] = true
		if handlers[name] == nil && !slices.Contains(live.Names(), name) {
			remaining = append(remaining, name)
		}
	}
	for name, handler := range handlers {
		if !names[name] || handler == nil {
			t.Errorf("invalid job registration: %s", name)
		}
	}
	t.Logf("%d of %d PHP jobs have a synthetic or a live handler, %d remaining: %s",
		len(names)-len(remaining), len(names), len(remaining), strings.Join(remaining, ", "))
	if len(remaining) > 46 {
		t.Error("unregistered PHP job count increased")
	}
}
