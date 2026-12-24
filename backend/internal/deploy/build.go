package deploy

import (
	"app/internal/compose/php"
)

// buildState holds the fields that only this part of the job uses.
type buildState struct{}

// pushToRegistry is push_to_docker_registry().
func (d *deployment) pushToRegistry() { panic("not ported") }

// validateRegistryImageConfiguration is validateDockerRegistryImageConfiguration(). It runs in the constructor.
func (d *deployment) validateRegistryImageConfiguration() { panic("not ported") }

// generateImageNames is generate_image_names().
func (d *deployment) generateImageNames() { panic("not ported") }

// generateNixpacksConfiguration is generate_nixpacks_confs().
func (d *deployment) generateNixpacksConfiguration() { panic("not ported") }

// nixpacksPlanVariables is nixpacksPlanOnlyVariables().
func (d *deployment) nixpacksPlanVariables() *php.Array { panic("not ported") }

// withoutDockerClientVariables is without_reserved_docker_client_variables().
func (d *deployment) withoutDockerClientVariables(variables *php.Array) *php.Array {
	panic("not ported")
}

// buildRailpackImage is build_railpack_image().
func (d *deployment) buildRailpackImage() { panic("not ported") }

// healthcheckCommand is generate_healthcheck_commands().
func (d *deployment) healthcheckCommand() string { panic("not ported") }

// buildStaticImage is build_static_image().
func (d *deployment) buildStaticImage() { panic("not ported") }

// buildImage is build_image().
func (d *deployment) buildImage() { panic("not ported") }

// dockerClientVariable is is_reserved_docker_client_env_key().
func dockerClientVariable(key string) bool { panic("not ported") }
