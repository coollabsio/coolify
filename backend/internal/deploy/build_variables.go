package deploy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/remote"
)

// buildProblem is an entry of getProblematicBuildVariables().
type buildProblem struct{ affects, issue, recommendation string }

var buildProblems = map[string]buildProblem{
	"NODE_ENV":               {"Node.js/npm/yarn/bun/pnpm", "Skips devDependencies installation which are often required for building (webpack, typescript, etc.)", `Uncheck "Available at Buildtime" or use "development" during build`},
	"NPM_CONFIG_PRODUCTION":  {"npm/pnpm", "Forces npm to skip devDependencies", "Remove from build-time variables or set to false"},
	"YARN_PRODUCTION":        {"Yarn/pnpm", "Forces yarn to skip devDependencies", "Remove from build-time variables or set to false"},
	"COMPOSER_NO_DEV":        {"PHP/Composer", "Skips require-dev packages which may include build tools", `Set as "Runtime only" or remove from build-time variables`},
	"MIX_ENV":                {"Elixir/Phoenix", "Production mode may skip development dependencies needed for compilation", `Use "dev" for build or set as "Runtime only"`},
	"RAILS_ENV":              {"Ruby on Rails", "May affect asset precompilation and dependency handling", `Consider using "development" for build phase`},
	"RACK_ENV":               {"Ruby/Rack", "May affect dependency handling and build behavior", `Consider using "development" for build phase`},
	"BUNDLE_WITHOUT":         {"Ruby/Bundler", "Excludes gem groups that may contain build dependencies", "Remove from build-time variables or adjust groups"},
	"FLASK_ENV":              {"Python/Flask", "May affect debug mode and development tools availability", `Usually safe, but consider "development" for complex builds`},
	"DJANGO_SETTINGS_MODULE": {"Python/Django", "Production settings may disable debug tools needed during build", "Use development settings for build phase"},
	"APP_ENV":                {"Laravel/Symfony", "May affect dependency installation and build optimizations", `Consider using "local" or "development" for build`},
	"ASPNETCORE_ENVIRONMENT": {".NET/ASP.NET Core", "May affect build-time configurations and optimizations", "Usually safe, but verify build requirements"},
	"CI":                     {"Various tools", "Changes behavior in many tools (disables interactivity, changes caching)", "Usually beneficial for builds, but be aware of behavior changes"},
}

// analyzeBuildVariables is analyzeBuildTimeVariables(): it warns about variables of the user that often break a build.
func (d *deployment) analyzeBuildVariables(variables *php.Array) {
	if variables.Len() == 0 {
		return
	}
	stored := d.ownVariables(storedOrder, onlyBuildtime)
	var found []string
	for _, key := range variables.StringKeys() {
		if _, known := buildProblems[key]; known && hasKey(stored, key) {
			found = append(found, key)
		}
	}
	if len(found) == 0 {
		return
	}
	d.line("----------------------------------------")
	for _, key := range found {
		problem := buildProblems[key]
		d.warningLine("⚠️ Build-time environment variable warning: " + key + "=" + php.String(variables.Get(key)))
		d.warningLine("   Affects: " + problem.affects)
		d.warningLine("   Issue: " + problem.issue)
		d.warningLine("   Recommendation: " + problem.recommendation)
		d.line("")
	}
	d.infoLine("💡 Tips to resolve build issues:")
	d.infoLine(`   1. Set these variables as "Runtime only" in the environment variables settings`)
	d.infoLine("   2. Use different values for build-time (e.g., NODE_ENV=development for build)")
	d.infoLine("   3. Consider using multi-stage Docker builds to separate build and runtime environments")
}

// generateBuildEnvironment is generate_build_env_variables(): the flags that give the variables to the build.
func (d *deployment) generateBuildEnvironment() {
	variables, planOnly := php.NewArray(), php.NewArray()
	if d.buildPack == "nixpacks" {
		if plan := d.nixpacksPlanJSON.Array("variables"); plan != nil {
			variables = plan
		}
		planOnly = d.nixpacksPlanVariables()
	} else {
		d.generateEnvironment()
		variables = d.envArgs.Clone()
	}
	d.analyzeBuildVariables(variables)

	// The build-time .env file does not have the variables that only the plan has, so their arguments carry the value.
	variables = variables.Filter(func(key, _ any) bool { return !planOnly.Has(key) })
	planArgs := php.NewArray()
	for _, key := range planOnly.StringKeys() {
		d.validBuildtimeKey(key, "the Nixpacks plan")
		planArgs.Set(key, "--build-arg "+bashQuoted(key+"="+php.String(planOnly.Get(key))))
	}
	if d.dockerSecrets {
		d.generateBuildSecrets(variables)
		if planArgs.Len() > 0 {
			d.buildSecrets = trim(d.buildSecrets + " " + joined(planArgs))
		}
		d.buildArgs = php.NewArray()
		return
	}
	hash := ""
	if variables.Len() > 0 {
		hash = d.secretsHash(variables)
	}
	// A scoped Compose variable reaches its builds through their build section.
	scopes := d.composeEnvironmentScopes()
	args := php.NewArray()
	for _, key := range variables.StringKeys() {
		if scopes.Has(key) {
			continue
		}
		requireValidKey(key)
		args.Set(key, "--build-arg "+remote.Quote(key))
	}
	d.buildArgs = args.Merge(planArgs)
	if hash != "" {
		d.buildArgs.Append("--build-arg " + remote.Quote("COOLIFY_BUILD_SECRETS_HASH="+hash))
	}
}

func requireValidKey(key string) {
	if !validKey(key) {
		throw(&exception{class: "InvalidArgumentException", message: "Invalid environment variable key."})
	}
}

// generateBuildSecrets is generate_build_secrets(). Docker ignores the values of secrets for the build cache, so their
// hash is a build argument.
func (d *deployment) generateBuildSecrets(variables *php.Array) {
	d.buildSecrets = ""
	if variables.Len() == 0 {
		return
	}
	var flags []string
	for _, key := range variables.StringKeys() {
		d.validBuildtimeKey(key, "the build secret environment")
		flags = append(flags, "--secret "+remote.Quote("id="+key+",env="+key))
	}
	d.buildSecrets = strings.Join(flags, " ") + " --build-arg " + remote.Quote("COOLIFY_BUILD_SECRETS_HASH="+d.secretsHash(d.rawBuildSecrets(variables)))
}

// ensureEnvironment generates the build variables unless an earlier step did.
func (d *deployment) ensureEnvironment() {
	if d.envArgs.Len() == 0 {
		d.generateEnvironment()
	}
}

// secretFlags is generate_docker_env_flags_for_secrets(): the values that the helper container holds for build secrets.
// Invalid names stay out: a build fails on them before it starts, and a deployment without a build does not need them.
func (d *deployment) secretFlags() string {
	d.helperSecretKeys = nil
	if !yes(d.setting, "use_build_secrets") || !d.passesBuildVariables() {
		return ""
	}
	d.ensureEnvironment()
	variables := d.envArgs.Filter(func(key, _ any) bool { return validKey(php.String(key)) })
	if d.buildPack == "railpack" {
		variables = d.withoutDockerClientVariables(variables)
	}
	if variables.Len() == 0 {
		return ""
	}
	variables = d.rawBuildSecrets(variables)
	var flags []string
	for _, key := range variables.StringKeys() {
		flags = append(flags, "-e "+remote.Quote(key+"="+php.String(variables.Get(key))))
	}
	d.helperSecretKeys = variables.StringKeys()
	return strings.Join(flags, " ")
}

// rawBuildSecrets is withRawBuildSecretValues(). Build arguments go through a shell, which removes the escapes of their
// values. A build secret gets the value of the helper container as it is, so it needs the raw value.
func (d *deployment) rawBuildSecrets(variables *php.Array) *php.Array {
	raw := variables.Clone()
	for _, variable := range d.deployedVariables(storedOrder, onlyBuildtime) {
		if key := variable.Text("key"); raw.Has(key) {
			raw.Set(key, d.resolveVariable(variable))
		}
	}
	return raw
}

// withoutHelperSecrets is withoutHelperBuildSecretEnvironment(). Docker Compose prefers the process environment over
// --env-file, so a command that starts services must not see the build-time values of the helper container.
func (d *deployment) withoutHelperSecrets(command string) string {
	if len(d.helperSecretKeys) == 0 {
		return command
	}
	return "unset " + strings.Join(d.helperSecretKeys, " ") + "; " + command
}

// secretsHash is generate_secrets_hash(). APP_KEY keeps the hash the same between deployments, so the build cache works.
func (d *deployment) secretsHash(variables *php.Array) string {
	if d.secretsHashKey == "" {
		d.secretsHashKey = os.Getenv("APP_KEY")
	}
	keys := variables.Keys()
	slices.SortStableFunc(keys, php.Compare)
	pairs := make([]string, len(keys))
	for i, key := range keys {
		pairs[i] = php.String(key) + "=" + php.String(variables.Get(key))
	}
	mac := hmac.New(sha256.New, []byte(d.secretsHashKey))
	mac.Write([]byte(strings.Join(pairs, "|")))
	return hex.EncodeToString(mac.Sum(nil))
}
