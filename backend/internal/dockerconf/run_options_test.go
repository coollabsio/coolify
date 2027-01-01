package dockerconf

import (
	"encoding/json"
	"os"
	"testing"

	"app/internal/compose/php"
	"app/internal/compose/yaml"
)

// testdata/run_options.json has the output of convertDockerRunToCompose() and
// generateCustomDockerRunOptionsForDatabases() for each input.
func TestRunOptions(t *testing.T) {
	raw, err := os.ReadFile("testdata/run_options.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Input, Service string }
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatal(len(cases), err)
	}
	for _, c := range cases {
		service := php.Map("image", "x", "networks", php.List("net"), "ulimits", php.Map("nofile", php.Map("soft", 262144, "hard", 262144)),
			"restart", "unless-stopped", "volumes", php.NewArray())
		got := yaml.Dump(WithRunOptions(service, RunOptions(c.Input), "net"), yaml.Options{Inline: 10, Indent: 4})
		if got != c.Service {
			t.Errorf("%q:\n%s\nwant:\n%s", c.Input, got, c.Service)
		}
	}
}
