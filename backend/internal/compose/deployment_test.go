package compose

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
)

// testdata/deployment.json has what oldRawParser() and previewSharedNetworkHostnameWarnings() of the PHP model gave.
func TestDeploymentMatchesPHP(t *testing.T) {
	raw, err := os.ReadFile("testdata/deployment.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Raw      []struct{ Source, Want, Error string }
		Warnings []struct {
			Source    string
			Connect   bool
			Variables [][2]string
			Want      []string
		}
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases.Raw) == 0 || len(cases.Warnings) == 0 {
		t.Fatal(err)
	}
	for _, c := range cases.Raw {
		got, _, err := RawDeployment(c.Source, "u1", "/data/coolify/applications/u1")
		failure := ""
		if parser := (*Error)(nil); errors.As(err, &parser) {
			failure = parser.Class + ": " + parser.Message
		}
		if got != c.Want || failure != c.Error {
			t.Errorf("%s\n got %s%s\nwant %s%s", c.Source, got, failure, c.Want, c.Error)
		}
	}
	for _, c := range cases.Warnings {
		var variables []NamedValue
		for _, variable := range c.Variables {
			variables = append(variables, NamedValue{variable[0], variable[1]})
		}
		if got := SharedNetworkWarnings("5", c.Source, c.Connect, variables); !slices.Equal(got, c.Want) {
			t.Errorf("%s\n got %q\nwant %q", c.Source, got, c.Want)
		}
	}
}

func TestRawDeploymentMakesBindDirectories(t *testing.T) {
	_, commands, err := RawDeployment("services:\n  a:\n    volumes:\n      - ./data:/data\n      - named:/n\n      - /tmp:/tmp\n      - ${DIR:-./d}:/d\n      - {type: bind, source: ../x, target: /x}\n      - {type: volume, source: v, target: /v}\n",
		"u1", "/data/coolify/applications/u1")
	want := []string{
		"mkdir -p -- '/data/coolify/applications/u1/data' > /dev/null 2>&1 || true",
		"mkdir -p -- '/data/coolify/applications/x' > /dev/null 2>&1 || true",
	}
	if err != nil || !slices.Equal(commands, want) {
		t.Errorf("%q %v", commands, err)
	}
}
