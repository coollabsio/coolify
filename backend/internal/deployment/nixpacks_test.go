package deployment

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestNixpacksRepositoryVariables(t *testing.T) {
	config, args, err := nixConfig(`{"providers":[],"variables":{"NODE_ENV":"development","GREET":"it's ready","PATH":"."},"phases":{"setup":{"nixPkgs":["nodejs_22"],"aptPkgs":["wget"]},"build":{"cmds":["npm run build"]}},"start":{"cmd":"node index.js"}}`, [][2]string{{"NODE_ENV", "production"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(args, []string{`'GREET=it'\''s ready'`, "'PATH=.'"}) {
		t.Fatal("repository arguments must carry shell-quoted values and exclude team variables")
	}
	var plan struct {
		Variables map[string]string
		Phases    struct {
			Setup struct{ AptPkgs []string }
			Build struct{ Cmds []string }
		}
	}
	if err = json.Unmarshal([]byte(config), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Variables["NODE_ENV"] != "production" || !slices.Equal(plan.Phases.Setup.AptPkgs, []string{"wget", "curl"}) || !slices.Equal(plan.Phases.Build.Cmds, []string{"npm run build"}) {
		t.Fatal("incorrect Nixpacks plan merge")
	}
}
