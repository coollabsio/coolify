package misc

import (
	"app/models"
	"testing"
)

func TestArchitectureDoesNotReplaceCustomRunnerLabel(t *testing.T) {
	for _, arch := range []string{"x86_64", "aarch64", "unknown"} {
		metadata := models.JSON(`{"arch":"` + arch + `"}`)
		cfg := runnerConfig{labels: []string{"build"}, architecture: models.RunnerArchitecture(&metadata)}
		for label, expected := range map[string]bool{"X64": arch == "x86_64", "ARM64": arch == "aarch64"} {
			if cfg.matches([]string{label}) || cfg.matches([]string{"BUILD", label}) != expected {
				t.Errorf("server %s, requested %s", arch, label)
			}
		}
	}
}
