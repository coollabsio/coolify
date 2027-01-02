package deploy

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/dns"
	"app/internal/envvars"
	"app/internal/notify"
	"app/internal/phpvalue"
	"app/internal/previews"
	"app/internal/secretmanager"
	"app/internal/sqltext"
	"app/models"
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
func (d *deployment) variables(preview bool, order, where sqltext.SQL) (rows []*models.EnvironmentVariable) {
	d.tx(func(u *apiwrite.Unit) (err error) {
		rows, err = models.List[models.EnvironmentVariable](u.Ctx, order, "resourceable_type=$1 AND resourceable_id=$2 AND is_preview=$3"+where, d.application.Model.Class, d.application.ID(), preview)
		return err
	})
	return rows
}

// ownVariables reads the production variables, or the preview variables in a preview.
func (d *deployment) ownVariables(order, where sqltext.SQL) []*models.EnvironmentVariable {
	return d.variables(d.pullRequest != 0, order, where)
}

// deployedVariables is ownVariables without the preview variables that this preview must not get.
func (d *deployment) deployedVariables(order, where sqltext.SQL) []*models.EnvironmentVariable {
	withheld := d.previewIDsWithProductionValues()
	return slices.DeleteFunc(d.ownVariables(order, where), func(variable *models.EnvironmentVariable) bool { return withheld[variable.ID] })
}

// variableOrder is orderEnvironmentVariables(): a variable can use the variables above it in the .env file.
func (d *deployment) variableOrder() sqltext.SQL {
	if d.setting.IsEnvSortingEnabled {
		return "key"
	}
	return `"order",id`
}

func hasKey(variables []*models.EnvironmentVariable, key string) bool {
	return slices.ContainsFunc(variables, func(variable *models.EnvironmentVariable) bool { return variable.Key == key })
}

// storedValue is $env->value, nil without a value.
func (d *deployment) storedValue(variable *models.EnvironmentVariable) *string {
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
func (d *deployment) sharedResolved(variable *models.EnvironmentVariable) string {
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
func (d *deployment) legacyValue(variable *models.EnvironmentVariable) string {
	return envvars.LegacyEscaped(variable, d.sharedResolved(variable))
}

// hasRemoteBuildSecrets is has_remote_buildtime_secret_references().
func (d *deployment) hasRemoteBuildSecrets() bool {
	return slices.ContainsFunc(d.ownVariables(storedOrder, onlyBuildtime), d.usesRemoteSecret)
}

// usesRemoteSecret is uses_remote_secret_references(). Without a source, a literal keeps "{{vault.KEY}}" as text; other
// references fail.
func (d *deployment) usesRemoteSecret(variable *models.EnvironmentVariable) bool {
	value := d.storedValue(variable)
	return value != nil && secretmanager.HasReference(*value) && (!variable.IsLiteral || d.hasSecretSource())
}

func (d *deployment) hasSecretSource() bool {
	if d.remoteSecrets != nil {
		return true
	}
	if d.secretSource == nil {
		d.tx(func(u *apiwrite.Unit) error {
			found, err := models.Exists[models.SecretManagerLink](u.Ctx, "resourceable_type=$1 AND resourceable_id=$2", d.application.Model.Class, d.application.ID())
			d.secretSource = &found
			return err
		})
	}
	return *d.secretSource
}

// resolveVariable is resolve_environment_variable_raw(): the value with shared variables and secrets, without escaping.
func (d *deployment) resolveVariable(variable *models.EnvironmentVariable) string {
	value := d.sharedResolved(variable)
	if variable.IsLiteral && !d.hasSecretSource() || !secretmanager.HasReference(value) {
		return value
	}
	for _, source := range secretmanager.Sources(value) {
		d.fetchSecrets(source)
	}
	if missing := secretmanager.Missing(value, d.remoteSecrets); len(missing) > 0 {
		message := "Missing secret keys: " + strings.Join(missing, ", ") + " (referenced by " + variable.Key + "). Check the secret manager source of this application."
		d.warn("%s", message)
		throw(loggedFailure(message))
	}
	return secretmanager.Substitute(value, d.remoteSecrets)
}

// fetchSecrets reads one source of the application, once for the deployment. The values stay in memory and in the .env
// file on the server.
func (d *deployment) fetchSecrets(name string) {
	if id, done := d.fetchedSources[name]; done {
		var allowed bool
		d.tx(func(u *apiwrite.Unit) (err error) {
			allowed, err = secretmanager.AllowsToken(u, d.application, d.team, id)
			return err
		})
		if !allowed {
			throw(failure(secretmanager.Revoked))
		}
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
	if source.Token == nil {
		throw(failure(secretmanager.Unavailable))
	}
	provider, label := dns.Token{Provider: source.Token.Provider}.ProviderName(), ""
	if name != secretmanager.Default {
		label = "source " + name + ", "
	}
	description := provider + " (" + label + source.Token.Name + ", " + source.Summary() + ")"
	if failed != nil {
		if d.ctx.Err() != nil {
			d.throw(failed)
		}
		d.warn("%s", "Failed to fetch secrets from "+description+": "+failed.Error())
		throw(failure("Could not fetch secrets from %s. The deployment was stopped so the application does not start with missing secrets.", provider))
	}
	if d.remoteSecrets == nil {
		d.remoteSecrets, d.fetchedSources = map[string]string{}, map[string]int64{}
	}
	for key, value := range secrets {
		d.remoteSecrets[secretmanager.Label(name, key)] = value
	}
	d.fetchedSources[name] = source.Token.ID
	d.remoteValues = secretmanager.LogValues(slices.Collect(maps.Values(d.remoteSecrets))...)
	d.line("%s", fmt.Sprintf("Fetched %d secrets from %s.", len(secrets), description))
}

// generatedByCompose is isGeneratedDockerComposeEnvironmentVariable(): Coolify makes these values for each deployment.
func (d *deployment) generatedByCompose(variable *models.EnvironmentVariable) bool {
	key := variable.Key
	return d.buildPack == "dockercompose" && (strings.HasPrefix(key, "SERVICE_FQDN_") || strings.HasPrefix(key, "SERVICE_URL_") || strings.HasPrefix(key, "SERVICE_NAME_"))
}

// omitted is shouldOmitBlankComposeEnvironmentVariable(): Docker Compose applies its own default.
func (d *deployment) omitted(variable *models.EnvironmentVariable) bool {
	if d.buildPack != "dockercompose" || variable.PreserveComposeNull || d.storedValue(variable) != nil {
		return false
	}
	source := d.application.Raw("docker_compose_raw")
	if source == nil {
		source = d.application.Raw("docker_compose")
	}
	return !apiwrite.Blank(source) && compose.UnsetVariable(apiwrite.String(source), variable.Key)
}

// checkCompose throws an error of the Compose parser with its message.
func (d *deployment) checkCompose(err error) {
	if parser, ok := err.(*compose.Error); ok {
		throw(&exception{message: parser.Message, cause: err})
	}
	d.check(err)
}

// composeServiceNames gives the SERVICE_NAME_ variables of the services in the Compose file.
func (d *deployment) composeServiceNames() *php.Array {
	source, pullRequest := "docker_compose", int64(0)
	if d.pullRequest != 0 || d.setting.IsRawComposeDeploymentEnabled {
		source = "docker_compose_raw"
	}
	if d.pullRequest != 0 && compose.RenamesPreviewServices(composestore.ParsingVersion(d.application.Text("compose_parsing_version")), d.application.Text("docker_compose_raw"), d.setting.ConnectToDockerNetwork) {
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
	domains := d.application.Text("docker_compose_domains")
	overrides, _ := php.DecodeJSON(apiwrite.String(d.application.Raw("domain_port_overrides"))).(*php.Array)
	if d.pullRequest != 0 {
		if d.preview == nil {
			return php.NewArray()
		}
		domains, overrides = phpvalue.OrEmpty(d.preview.DockerComposeDomains), previews.PortOverrides(d.preview)
	}
	var stored []string
	for _, variable := range d.variables(false, storedOrder, "") {
		stored = append(stored, variable.Key)
	}
	urls, err := compose.ServiceURLVariables(domains, stored, overrides)
	d.checkCompose(err)
	return urls
}
