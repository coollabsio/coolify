package deploy

import (
	"app/internal/apiwrite"
	"app/internal/compose/php"
)

// environmentState holds the fields that only this part of the job uses.
type environmentState struct{}

// hasRemoteBuildSecrets is has_remote_buildtime_secret_references().
func (d *deployment) hasRemoteBuildSecrets() bool { panic("not ported") }

// resolveVariable is resolve_environment_variable_raw().
func (d *deployment) resolveVariable(variable *apiwrite.Record) string { panic("not ported") }

// usesRemoteSecret is uses_remote_secret_references().
func (d *deployment) usesRemoteSecret(variable *apiwrite.Record) bool { panic("not ported") }

// runtimeVariables is generate_runtime_environment_variables().
func (d *deployment) runtimeVariables() *php.Array { panic("not ported") }

// saveRuntimeEnvironment is save_runtime_environment_variables().
func (d *deployment) saveRuntimeEnvironment() *php.Array { panic("not ported") }

// buildtimeVariables is generate_buildtime_environment_variables().
func (d *deployment) buildtimeVariables() *php.Array { panic("not ported") }

// validBuildtimeKey is validatedBuildtimeEnvironmentVariableKey().
func (d *deployment) validBuildtimeKey(key, origin string) string { panic("not ported") }

// warnAboutVolumesOnMultipleServers is warnAboutVolumesOnMultipleServers().
func (d *deployment) warnAboutVolumesOnMultipleServers() { panic("not ported") }

// warnAboutMixedProxiesOnMultipleServers is warnAboutMixedProxiesOnMultipleServers().
func (d *deployment) warnAboutMixedProxiesOnMultipleServers() { panic("not ported") }

// ensureRegistryImageForMultipleServers is ensureRegistryImageForMultipleServers().
func (d *deployment) ensureRegistryImageForMultipleServers() { panic("not ported") }

// ensureRegistryImageIsNotShared is ensureRegistryImageIsNotShared().
func (d *deployment) ensureRegistryImageIsNotShared() { panic("not ported") }

// validateEnvironmentVariableKeys is validateDeploymentEnvironmentVariableKeys().
func (d *deployment) validateEnvironmentVariableKeys(buildsImage bool) { panic("not ported") }

// ensureWebhookPreviewDeploymentsAreEnabled is ensureWebhookPreviewDeploymentsAreEnabled().
func (d *deployment) ensureWebhookPreviewDeploymentsAreEnabled() { panic("not ported") }

// warnAboutPreviewVariablesNotPassed is warnAboutPreviewVariablesNotPassed().
func (d *deployment) warnAboutPreviewVariablesNotPassed() { panic("not ported") }

// previewIDsWithProductionValues is previewVariableIdsWithProductionValues().
func (d *deployment) previewIDsWithProductionValues() map[int64]bool { panic("not ported") }

// withoutLegacyKeys is withoutLegacyEnvironmentVariableKeys().
func (d *deployment) withoutLegacyKeys(variables []*apiwrite.Record) []*apiwrite.Record {
	panic("not ported")
}

// withoutDottedVariables is withoutDottedBuildVariables().
func (d *deployment) withoutDottedVariables(variables *php.Array, builder string) *php.Array {
	panic("not ported")
}

// saveBuildtimeEnvironment is save_buildtime_environment_variables(). nil reads the variables.
func (d *deployment) saveBuildtimeEnvironment(variables *php.Array) { panic("not ported") }

// setCoolifyVariables is set_coolify_variables().
func (d *deployment) setCoolifyVariables() { panic("not ported") }

// coolifyVariablesFor is generate_coolify_env_variables().
func (d *deployment) coolifyVariablesFor(buildTime bool) *php.Array { panic("not ported") }

// generateEnvironment is generate_env_variables().
func (d *deployment) generateEnvironment() { panic("not ported") }

// generateBuildEnvironment is generate_build_env_variables().
func (d *deployment) generateBuildEnvironment() { panic("not ported") }

// secretFlags is generate_docker_env_flags_for_secrets().
func (d *deployment) secretFlags() string { panic("not ported") }

// rawBuildSecrets is withRawBuildSecretValues().
func (d *deployment) rawBuildSecrets(variables *php.Array) *php.Array { panic("not ported") }

// withoutHelperSecrets is withoutHelperBuildSecretEnvironment().
func (d *deployment) withoutHelperSecrets(command string) string { panic("not ported") }

// secretsHash is generate_secrets_hash().
func (d *deployment) secretsHash(variables *php.Array) string { panic("not ported") }

// addBuildVariablesToDockerfile is add_build_env_variables_to_dockerfile().
func (d *deployment) addBuildVariablesToDockerfile() { panic("not ported") }

// modifyDockerfileForSecrets is modify_dockerfile_for_secrets(). service is "" outside of Compose.
func (d *deployment) modifyDockerfileForSecrets(path, service string) { panic("not ported") }

// fromLines is findFromInstructionLines(): the line numbers of the FROM instructions.
func fromLines(dockerfile []string) []int { panic("not ported") }
