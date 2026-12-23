package deployment

import (
	"errors"

	"app/internal/golden"
)

// Plan selects an offline deployment planner from the application settings.
// The caller supplies public Git host pins and the fixture installation's
// cache key. A simulated job failure belongs in the transcript. A missing
// planner is a comparison error, even if the PHP job also failed.
func Plan(fixture map[string]any, pins string, cacheKey []byte) (golden.Transcript, error) {
	app, _ := fixture["application"].(map[string]any)
	job, _ := fixture["deployment"].(map[string]any)
	pr, _ := job["pull_request_id"].(int)
	image, _ := app["docker_registry_image_name"].(string)
	switch app["build_pack"] {
	case "dockerimage":
		return PlanImage(fixture, pins), nil
	case "dockerfile":
		if pr != 0 {
			return PlanPreview(fixture, pins), nil
		}
		if image != "" {
			return PlanRegistryDeployment(fixture, pins), nil
		}
		return PlanDockerfile(fixture, pins), nil
	case "dockercompose":
		if pr != 0 {
			return PlanComposeFork(fixture, pins), nil
		}
		return PlanDockerCompose(fixture, pins), nil
	case "static":
		return PlanStatic(fixture, pins), nil
	case "nixpacks":
		return PlanNixpacks(fixture, pins), nil
	case "railpack":
		return PlanRailpack(fixture, pins, cacheKey), nil
	default:
		return golden.Transcript{}, errors.New("unsupported deployment build pack")
	}
}
