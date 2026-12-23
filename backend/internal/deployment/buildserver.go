package deployment

import (
	"encoding/json"
	"errors"

	"app/internal/golden"
)

// PlanRegistryDeployment checks registry access after a Dockerfile build,
// then plans a rolling update on the deployment host. The helper can run
// locally or on a separate build server.
func PlanRegistryDeployment(fixture map[string]any, pins string) golden.Transcript {
	return plan(fixture, func(f helperInput, t *golden.Transport) error {
		a := f.Application
		if f.Deployment.PR != 0 || a.Pack != "dockerfile" || a.Tag != "" || a.BaseDirectory != "/" || a.Image == "" ||
			len(a.Variables) > 0 || (a.Settings.Builder && !identifier.MatchString(f.Builder.User)) {
			return errors.New("unsupported registry deployment")
		}
		var registry registryFixture
		data, err := json.Marshal(fixture)
		if err != nil || json.Unmarshal(data, &registry) != nil {
			return errors.New("invalid registry fixture")
		}
		commit, err := f.checkout(t, pins)
		if err != nil {
			return err
		}
		if err = f.dockerfileBuild(t, commit); err != nil {
			return err
		}
		return f.deployBuiltImage(t, commit, &registry)
	})
}
