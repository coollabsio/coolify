package deploy

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/dns"
	"app/internal/envvars"
	"app/internal/notify"
	"app/internal/secretmanager"
)

// Conditions of a query for environment variables. LIKE has the wildcard "_", as in PHP.
const (
	notBuildpackControl = " AND key NOT LIKE 'NIXPACKS_%' AND key NOT LIKE 'RAILPACK_%'"
	notBuildOnlyControl = " AND (key IN ('NIXPACKS_PHP_ROOT_DIR','NIXPACKS_PHP_FALLBACK_PATH','NIXPACKS_SPA_OUTPUT_DIR','RAILPACK_SKIP_MIGRATIONS') OR key NOT LIKE 'NIXPACKS_%' AND key NOT LIKE 'RAILPACK_%')"
	onlyBuildtime       = " AND is_buildtime"
	// storedOrder is the order of a PHP query without ORDER BY.
	storedOrder = "ctid"
)

// variables reads the production or the preview variables of the application.
func (d *deployment) variables(preview bool, order, where string) (rows []*apiwrite.Record) {
	d.tx(func(u *apiwrite.Unit) (err error) {
		rows, err = u.List("environment_variable", order, "resourceable_type=$1 AND resourceable_id=$2 AND is_preview=$3"+where, d.application.Model.Class, d.application.ID(), preview)
		return err
	})
	return rows
}

// ownVariables reads the production variables, or the preview variables in a preview.
func (d *deployment) ownVariables(order, where string) []*apiwrite.Record {
	return d.variables(d.pullRequest != 0, order, where)
}

// deployedVariables is ownVariables without the preview variables that this preview must not get.
func (d *deployment) deployedVariables(order, where string) []*apiwrite.Record {
	withheld := d.previewIDsWithProductionValues()
	return slices.DeleteFunc(d.ownVariables(order, where), func(variable *apiwrite.Record) bool { return withheld[variable.ID()] })
}

// variableOrder is orderEnvironmentVariables(): a variable can use the variables above it in the .env file.
func (d *deployment) variableOrder() string {
	if yes(d.setting, "is_env_sorting_enabled") {
		return "key"
	}
	return `"order",id`
}

func hasKey(variables []*apiwrite.Record, key string) bool {
	return slices.ContainsFunc(variables, func(variable *apiwrite.Record) bool { return variable.Text("key") == key })
}

// storedValue is $env->value, nil without a value.
func (d *deployment) storedValue(variable *apiwrite.Record) *string {
	value, err := envvars.Value(&apiwrite.Unit{Ctx: d.ctx, Service: d.Write}, variable)
	d.check(err)
	return value
}

func (d *deployment) withOwner(fn func(owner *envvars.Owner) error) {
	d.tx(func(u *apiwrite.Unit) error {
		owner, err := envvars.OwnerOf(u, d.application)
		if err != nil {
			return err
		}
		return fn(owner)
	})
}

// sharedResolved replaces the references to shared variables: get_real_environment_variables_with_server().
func (d *deployment) sharedResolved(variable *apiwrite.Record) string {
	value := d.storedValue(variable)
	if value == nil {
		return ""
	}
	d.withOwner(func(owner *envvars.Owner) (err error) {
		value, err = owner.Resolve(value, &d.mainServer.ID, envvars.Everything)
		return err
	})
	return *value
}

// legacyValue is getResolvedValueWithServer(), which always has the old escaping.
func (d *deployment) legacyValue(variable *apiwrite.Record) string {
	return envvars.LegacyEscaped(variable, d.sharedResolved(variable))
}

// hasRemoteBuildSecrets is has_remote_buildtime_secret_references().
func (d *deployment) hasRemoteBuildSecrets() bool {
	return slices.ContainsFunc(d.ownVariables(storedOrder, onlyBuildtime), d.usesRemoteSecret)
}

// usesRemoteSecret is uses_remote_secret_references(). Without a source, a literal keeps "{{vault.KEY}}" as text; other
// references fail.
func (d *deployment) usesRemoteSecret(variable *apiwrite.Record) bool {
	value := d.storedValue(variable)
	return value != nil && secretmanager.HasReference(*value) && (!yes(variable, "is_literal") || d.hasSecretSource())
}

func (d *deployment) hasSecretSource() bool {
	if d.remoteSecrets != nil {
		return true
	}
	if d.secretSource == nil {
		d.tx(func(u *apiwrite.Unit) error {
			found, err := u.Exists("secret_manager_links WHERE resourceable_type=$1 AND resourceable_id=$2", d.application.Model.Class, d.application.ID())
			d.secretSource = &found
			return err
		})
	}
	return *d.secretSource
}

// resolveVariable is resolve_environment_variable_raw(): the value with shared variables and secrets, without escaping.
func (d *deployment) resolveVariable(variable *apiwrite.Record) string {
	value := d.sharedResolved(variable)
	if yes(variable, "is_literal") && !d.hasSecretSource() || !secretmanager.HasReference(value) {
		return value
	}
	for _, source := range secretmanager.Sources(value) {
		d.fetchSecrets(source)
	}
	if missing := secretmanager.Missing(value, d.remoteSecrets); len(missing) > 0 {
		message := "Missing secret keys: " + strings.Join(missing, ", ") + " (referenced by " + variable.Text("key") + "). Check the secret manager source of this application."
		d.warn("%s", message)
		throw(loggedFailure(message))
	}
	return secretmanager.Substitute(value, d.remoteSecrets)
}

// fetchSecrets reads one source of the application, once for the deployment. The values stay in memory and in the .env
// file on the server.
func (d *deployment) fetchSecrets(name string) {
	if d.fetchedSources[name] {
		return
	}
	var source *secretmanager.Source
	var secrets map[string]string
	var failed error
	settings := notify.AppURL() + "/settings/advanced"
	// Fetch commits before it asks the provider.
	d.tx(func(u *apiwrite.Unit) (err error) {
		if source, err = secretmanager.Find(u, d.application, d.team, name); err == nil && source != nil {
			secrets, failed = source.Fetch(settings)
		}
		return err
	})
	if source == nil {
		if name == secretmanager.Default {
			throw(failure("Environment variables reference remote secrets ({{vault.KEY}}), but no secret manager source is configured for this application."))
		}
		throw(failure("Environment variables reference the secret manager source \"%s\" ({{vault.%s.KEY}}), but this application has no source with that name.", name, name))
	}
	provider, label := dns.Token{Provider: source.Token.Text("provider")}.ProviderName(), ""
	if name != secretmanager.Default {
		label = "source " + name + ", "
	}
	description := provider + " (" + label + source.Token.Text("name") + ", " + source.Summary() + ")"
	if failed != nil {
		if d.ctx.Err() != nil {
			d.throw(failed)
		}
		d.warn("%s", "Failed to fetch secrets from "+description+": "+failed.Error())
		throw(failure("Could not fetch secrets from %s. The deployment was stopped so the application does not start with missing secrets.", provider))
	}
	if d.remoteSecrets == nil {
		d.remoteSecrets, d.fetchedSources = map[string]string{}, map[string]bool{}
	}
	for key, value := range secrets {
		d.remoteSecrets[secretmanager.Label(name, key)] = value
	}
	d.fetchedSources[name] = true
	d.remoteValues = remoteLogValues(d.remoteSecrets)
	d.line("%s", fmt.Sprintf("Fetched %d secrets from %s.", len(secrets), description))
}

var lineBreak = regexp.MustCompile(`\r\n|\r|\n`)

// remoteLogValues is remoteSecretLogRedactionValues(): the forms in which a secret can appear in the log.
func remoteLogValues(secrets map[string]string) []string {
	var out []string
	for _, key := range slices.Sorted(maps.Keys(secrets)) {
		secret := secrets[key]
		forms := []string{secret, bashQuoted(secret), strings.ReplaceAll(secret, "'", `'\''`), lineBreak.ReplaceAllString(secret, `\n`), secretmanager.ComposeFile(secret)}
		if strings.ContainsAny(secret, "\r\n") {
			forms = append(forms, lineBreak.Split(secret, -1)...)
		}
		for _, form := range forms {
			if secret != "" && form != "" && !slices.Contains(out, form) {
				out = append(out, form)
			}
		}
	}
	return out
}

// generatedByCompose is isGeneratedDockerComposeEnvironmentVariable(): Coolify makes these values for each deployment.
func (d *deployment) generatedByCompose(variable *apiwrite.Record) bool {
	key := variable.Text("key")
	return d.buildPack == "dockercompose" && (strings.HasPrefix(key, "SERVICE_FQDN_") || strings.HasPrefix(key, "SERVICE_URL_") || strings.HasPrefix(key, "SERVICE_NAME_"))
}

// omitted is shouldOmitBlankComposeEnvironmentVariable(): Docker Compose applies its own default.
func (d *deployment) omitted(variable *apiwrite.Record) bool {
	if d.buildPack != "dockercompose" || yes(variable, "preserve_compose_null") || d.storedValue(variable) != nil {
		return false
	}
	source := d.application.Raw("docker_compose_raw")
	if source == nil {
		source = d.application.Raw("docker_compose")
	}
	return !apiwrite.Blank(source) && compose.UnsetVariable(apiwrite.String(source), variable.Text("key"))
}

// checkCompose throws an error of the Compose parser with the class that PHP reports.
func (d *deployment) checkCompose(err error) {
	if parser, ok := err.(*compose.Error); ok {
		class := parser.Class
		switch class {
		case "ParseException":
			class = `Symfony\Component\Yaml\Exception\ParseException`
		case "InvalidArgument":
			class = `Spatie\Url\Exceptions\InvalidArgument`
		}
		throw(&exception{class: class, message: parser.Message, cause: err})
	}
	d.check(err)
}

// composeServiceNames gives the SERVICE_NAME_ variables of the services in the Compose file.
func (d *deployment) composeServiceNames() *php.Array {
	source, pullRequest := "docker_compose", int64(0)
	if d.pullRequest != 0 || yes(d.setting, "is_raw_compose_deployment_enabled") {
		source = "docker_compose_raw"
	}
	if d.pullRequest != 0 && (d.composeVersion() < 3 || compose.RenamesPreviewServices(d.application.Text("docker_compose_raw"), yes(d.setting, "connect_to_docker_network"))) {
		pullRequest = d.pullRequest
	}
	names, err := compose.ServiceNameVariables(d.application.Text(source), int(pullRequest))
	d.checkCompose(err)
	return names
}

func (d *deployment) composeVersion() int64 {
	return int64(php.Int(d.application.Text("compose_parsing_version")))
}

// composeServiceURLs is composeServiceUrlVariables(): the SERVICE_URL_ and SERVICE_FQDN_ variables from the domains.
func (d *deployment) composeServiceURLs() *php.Array {
	owner := d.application
	if d.pullRequest != 0 {
		owner = d.preview
	}
	if owner == nil {
		return php.NewArray()
	}
	var stored []string
	for _, variable := range d.variables(false, storedOrder, "") {
		stored = append(stored, variable.Text("key"))
	}
	overrides, _ := php.DecodeJSON(apiwrite.String(owner.Raw("domain_port_overrides"))).(*php.Array)
	urls, err := compose.ServiceURLVariables(owner.Text("docker_compose_domains"), stored, overrides)
	d.checkCompose(err)
	return urls
}
