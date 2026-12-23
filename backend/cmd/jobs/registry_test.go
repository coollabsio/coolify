package main

import (
	"os"
	"strings"
	"testing"
)

// The job registry must use real PHP job names. New job classes must get a
// handler or an explicit migration decision before the gap can grow.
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
		if handlers[name] == nil {
			remaining = append(remaining, name)
		}
	}
	for name, handler := range handlers {
		if !names[name] || handler == nil {
			t.Errorf("invalid job registration: %s", name)
		}
	}
	t.Logf("%d of %d PHP jobs registered for synthetic execution, %d remaining: %s",
		len(names)-len(remaining), len(names), len(remaining), strings.Join(remaining, ", "))
	if len(remaining) > 46 {
		t.Error("unregistered PHP job count increased")
	}
}
