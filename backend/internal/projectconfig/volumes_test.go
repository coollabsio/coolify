package projectconfig

import (
	"app/internal/apiwrite"
	"testing"
)

func TestPlanPreservesDefaultDatabaseVolumes(t *testing.T) {
	const key = "postgres-data"
	mount := func(path string) *apiwrite.Map { return apiwrite.M(key, apiwrite.M("mount", path)) }
	standard := mount("/var/lib/postgresql")
	moved := mount("/mnt/data")
	for _, test := range []struct {
		name                     string
		stored, exported, wanted *apiwrite.Map
		changes                  bool
	}{
		{"explicit default", standard, nil, standard, false},
		{"unchanged custom path", moved, moved, moved, false},
		{"omitted custom path", moved, moved, nil, false},
		{"return to default", moved, moved, standard, true},
		{"missing volume", apiwrite.M(), nil, standard, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			current, desired := apiwrite.M(), apiwrite.M()
			if test.exported != nil {
				current.Set("storages", test.exported)
			}
			if test.wanted != nil {
				desired.Set("storages", test.wanted)
			}
			withStoredVolumes(desired, current, test.stored, []string{key})
			if got := len(between(current, desired)) > 0; got != test.changes {
				t.Fatalf("planned change = %t", got)
			}
		})
	}
}
