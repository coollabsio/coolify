// Package jobplans runs the deployment and database start job lifecycles
// against the repository's synthetic PHP cases. No command leaves the process.
package jobplans

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"app/internal/dbstart/replay"
	"app/internal/deployment"
	"app/internal/golden"
)

const (
	deploy = "application.deploy"
	start  = "database.start"
)

type catalog struct {
	cases    []golden.Case
	resource string
	pins     string
	key      []byte
}

// Queue payloads never select paths, commands or credentials. The only key
// used by the planner is the test installation's Railpack cache fixture.
func load(operation string) (catalog, error) {
	root := os.Getenv("COOLIFY_ROOT")
	if root == "" {
		root = "."
		if _, err := os.Stat("go.mod"); err == nil {
			root = ".."
		}
	}
	var c catalog
	switch operation {
	case start:
		c.resource = "database"
	case deploy:
		c.resource = "application"
		pins, err := os.ReadFile(filepath.Join(root, "backend/internal/deployment/testdata/provider_known_hosts"))
		if err != nil {
			return c, err
		}
		c.pins = string(pins)
		data, err := os.ReadFile(filepath.Join(root, ".env.testing"))
		if err != nil {
			return c, err
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			if key, ok := strings.CutPrefix(line, "APP_KEY="); ok {
				c.key = []byte(strings.Trim(strings.TrimSpace(key), "'\""))
				break
			}
		}
		if len(c.key) == 0 {
			return c, errors.New("missing fixture cache key")
		}
	default:
		return c, errors.New("unknown job operation")
	}
	cases, err := golden.Load(filepath.Join(root, "tests/Fixtures/golden", c.resource+"s"))
	c.cases = cases
	return c, err
}

type outcome struct {
	status, message        string
	calls, files, requests int
}

func (c catalog) find(name string) (golden.Case, string, error) {
	for _, tc := range c.cases {
		if tc.Name == name {
			resource, _ := tc.Fixture[c.resource].(map[string]any)
			uuid, _ := resource["uuid"].(string)
			if uuid != "" {
				return tc, uuid, nil
			}
		}
	}
	return golden.Case{}, "", errors.New("unknown job fixture")
}

func (c catalog) run(name, uuid string) (outcome, error) {
	tc, owner, err := c.find(name)
	if err != nil || owner != uuid {
		return outcome{}, errors.New("plan resource mismatch")
	}
	var plan golden.Transcript
	if c.resource == "database" {
		plan = replay.Start(tc.Fixture)
	} else {
		plan, err = deployment.Plan(tc.Fixture, c.pins, c.key)
		if err != nil {
			return outcome{}, err
		}
	}
	// A mismatched command must roll back this attempt. A matching failure
	// is a terminal result of the simulated operation, not a queue retry.
	if err := golden.Compare(tc.Expected, plan); err != nil {
		return outcome{}, err
	}
	result := outcome{status: "finished", calls: len(plan.Calls), files: len(plan.Files), requests: len(plan.HTTP)}
	if plan.Error != nil {
		result.status, result.message = "failed", "Deployment failed."
		if c.resource == "database" {
			result.status, result.message = "error", "Database start failed."
		}
	}
	return result, nil
}
