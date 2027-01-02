package deploy

import (
	"fmt"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/config"
	"app/internal/deployqueue"
	"app/internal/dns"
	"app/internal/envvars"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/secretmanager"
	"app/internal/sqltext"
	"app/models"
)

// environmentState holds the fields that only this part of the job uses.
type environmentState struct {
	// remoteSecrets are the values of the secret managers by label, nil before the first fetch.
	remoteSecrets  map[string]string
	fetchedSources map[string]int64
	secretSource   *bool // Whether the application has a source.
	// withheldPreviewIDs is previewVariableIdsWithProductionValues, nil until it is read.
	withheldPreviewIDs map[int64]bool
}

// debugLine is a line that only a development instance writes.
func (d *deployment) debugLine(format string, args ...any) {
	if config.Get().Local() {
		d.line("%s", "[DEBUG] "+fmt.Sprintf(format, args...))
	}
}

const debugRule = "========================================"

// infoLine adds a line of type info.
func (d *deployment) infoLine(text string) { d.entry(deployqueue.Entry{Text: text, Kind: "info"}) }

// productionDomains is productionFqdn(): the domains as the proxy routes them, nil without one.
func (d *deployment) productionDomains() *string {
	app := d.application
	var urls []string
	if d.buildPack != "dockercompose" && !d.setting.IsContainerLabelReadonlyEnabled && !apiwrite.Blank(app.Raw("custom_labels")) {
		urls = dns.LabelURLs(app.Text("custom_labels"))
	}
	if len(urls) == 0 {
		for url := range strings.SplitSeq(app.Text("fqdn"), ",") {
			if url = phpvalue.Trim(url); php.Truthy(url) {
				urls = append(urls, url)
			}
		}
	}
	if len(urls) == 0 {
		return nil
	}
	return new(strings.Join(urls, ","))
}

// domains are the domains of this deployment, nil without one.
func (d *deployment) domains() *string {
	if d.pullRequest == 0 {
		return d.productionDomains()
	}
	if d.preview == nil {
		throw(&exception{message: "The preview of this pull request does not exist."})
	}
	return d.preview.FQDN
}

// domainURLs gives the valid domains of a list: their URLs without a port, and their hosts.
func domainURLs(domains *string) (urls, hosts []string) {
	if domains == nil {
		return nil, nil
	}
	for domain := range strings.SplitSeq(*domains, ",") {
		if domain = phpvalue.Trim(domain); !compose.ValidDomain(domain) {
			continue
		}
		url, err := php.NewURL(domain)
		if err != nil {
			throw(&exception{message: err.Error()})
		}
		urls, hosts = append(urls, url.WithoutPort().String()), append(hosts, url.Host)
	}
	return urls, hosts
}

// deployedBranch is coolifyBranch(), nil without a branch.
func (d *deployment) deployedBranch() *string {
	if d.pullRequest != 0 {
		return new("pull/" + php.String(int(d.pullRequest)) + "/head")
	}
	if d.application.Raw("git_branch") == nil {
		return nil
	}
	return new(d.application.Text("git_branch"))
}

// setCoolifyVariables is set_coolify_variables().
func (d *deployment) setCoolifyVariables() {
	d.coolifyVariables = ""
	add := func(key, value string) { d.coolifyVariables += key + "=" + remote.Quote(value) + " " }
	if d.setting.IncludeSourceCommitInBuild {
		add("SOURCE_COMMIT", d.commit)
	}
	if urls, hosts := domainURLs(d.domains()); len(urls) > 0 {
		url, host := strings.Join(urls, ","), strings.Join(hosts, ",")
		if d.composeVersion() < 3 {
			url, host = host, url
		}
		add("COOLIFY_URL", url)
		add("COOLIFY_FQDN", host)
	}
	if branch := d.deployedBranch(); branch != nil {
		add("COOLIFY_BRANCH", *branch)
	}
	add("COOLIFY_RESOURCE_UUID", d.application.UUID())
}

// coolifyVariablesFor is generate_coolify_env_variables(). A value can be nil. The values that change with each
// deployment, or with a change of the project or the server, are only for the runtime: they would break the build cache.
func (d *deployment) coolifyVariablesFor(buildTime bool) *php.Array {
	own := d.deployedVariables(storedOrder, "")
	out := php.NewArray()
	add := func(key string, value any) {
		if !hasKey(own, key) {
			out.Set(key, value)
		}
	}
	if !buildTime || d.setting.IncludeSourceCommitInBuild {
		add("SOURCE_COMMIT", d.commit)
	}
	domains := d.domains()
	_, hosts := domainURLs(domains)
	var list any
	if domains != nil {
		list = *domains
	}
	// Before parser version 3 the two names had each other's value.
	first, second := "COOLIFY_URL", "COOLIFY_FQDN"
	if d.composeVersion() < 3 {
		first, second = second, first
	}
	if !hasKey(own, "COOLIFY_FQDN") {
		out.Set(first, list)
	}
	if !hasKey(own, "COOLIFY_URL") {
		out.Set(second, strings.Join(hosts, ","))
	}
	if version := d.application.Text("compose_parsing_version"); d.buildPack != "dockercompose" || version == "1" || version == "2" {
		var branch any
		if name := d.deployedBranch(); name != nil {
			branch = *name
		}
		add("COOLIFY_BRANCH", branch)
		add("COOLIFY_RESOURCE_UUID", d.application.UUID())
		if !buildTime {
			add("COOLIFY_CONTAINER_NAME", d.containerName)
		}
	} else if !buildTime {
		// The parser sets it in each Compose service. Docker Compose reads it from .env for ${COOLIFY_RESOURCE_UUID}.
		add("COOLIFY_RESOURCE_UUID", d.application.UUID())
	}
	if buildTime || !d.setting.IncludeCoolifyDefaultVariables {
		return out
	}
	var project, environment, ip string
	d.tx(func(u *apiwrite.Unit) (err error) {
		if ip, err = models.ServerIP(u.Ctx, d.mainServer.row); err != nil {
			return err
		}
		return u.Tx.QueryRowContext(u.Ctx, "SELECT p.name,e.name FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", d.application.Raw("environment_id")).Scan(&project, &environment)
	})
	add("COOLIFY_APP_NAME", d.application.Text("name"))
	add("COOLIFY_PROJECT_NAME", project)
	add("COOLIFY_ENVIRONMENT_NAME", environment)
	add("COOLIFY_SERVER_IP", ip)
	return out
}

// runtimeVariables is generate_runtime_environment_variables(): the KEY=VALUE lines of the .env file.
func (d *deployment) runtimeVariables() *php.Array {
	order, isCompose := d.variableOrder(), d.buildPack == "dockercompose"
	own := slices.DeleteFunc(d.deployedVariables(order, notBuildOnlyControl), d.generatedByCompose)
	var lines []string
	push := func(key, value string) { lines = append(lines, key+"="+value) }
	extra := d.coolifyVariablesFor(false)
	for _, key := range extra.StringKeys() {
		push(key, composeQuoted(php.String(extra.Get(key)), false))
	}
	if isCompose {
		urls, names := d.composeServiceURLs(), d.composeServiceNames()
		for _, set := range []*php.Array{urls, names} {
			for _, key := range set.StringKeys() {
				push(key, php.String(set.Get(key)))
			}
		}
	}
	// Variables that use a SERVICE_ variable come after the others.
	var last []*models.EnvironmentVariable
	assign := func(variable *models.EnvironmentVariable) {
		if !d.omitted(variable) {
			push(variable.Key, d.runtimeValue(variable))
		}
	}
	for _, variable := range own {
		if !variable.IsRuntime {
			continue
		}
		if value := d.storedValue(variable); value != nil && (strings.HasPrefix(*value, "$SERVICE_") || strings.Contains(*value, "${SERVICE_")) {
			last = append(last, variable)
			continue
		}
		assign(variable)
	}
	for _, variable := range last {
		assign(variable)
	}
	if d.previewGetsProductionFallback() {
		previews := d.variables(true, storedOrder, "")
		for _, variable := range d.variables(false, order, notBuildOnlyControl) {
			if variable.IsRuntime && !d.generatedByCompose(variable) && !hasKey(previews, variable.Key) {
				assign(variable)
			}
		}
	}
	// The .env file of a Compose application goes to every service, so it has no PORT and no HOST.
	if !isCompose {
		ports := d.mainPorts()
		if d.pullRequest == 0 {
			d.warnAboutPortMismatch(ports)
		}
		deployed := d.deployedVariables(storedOrder, "")
		missing := func(key string) bool {
			return !hasKey(deployed, key) && (d.pullRequest == 0 || !slices.ContainsFunc(lines, func(line string) bool { return strings.HasPrefix(line, key+"=") }))
		}
		if len(ports) > 0 && missing("PORT") {
			push("PORT", ports[0])
		}
		if missing("HOST") {
			push("HOST", "0.0.0.0")
		}
	}
	return php.Strings(lines...)
}

// mainPorts is main_port().
func (d *deployment) mainPorts() []string {
	if d.setting.IsStatic {
		return []string{"80"}
	}
	if d.application.Raw("ports_exposes") == nil {
		return nil
	}
	return strings.Split(d.application.Text("ports_exposes"), ",")
}

// warnAboutPortMismatch compares PORT with the exposed ports. Labels that the user edits route the proxy, so then the
// ports do not matter.
func (d *deployment) warnAboutPortMismatch(ports []string) {
	if !d.setting.IsContainerLabelReadonlyEnabled {
		return
	}
	var value *string
	d.withOwner(func(owner *envvars.Owner) error {
		variables, err := owner.List(false)
		if err != nil {
			return err
		}
		for _, variable := range variables {
			if variable.Key == "PORT" {
				value, err = owner.RealValue(variable, envvars.Everything)
				return err
			}
		}
		return nil
	})
	if value == nil || !php.IsNumeric(phpvalue.Trim(*value)) {
		return
	}
	port := php.Int(phpvalue.Trim(*value))
	if port == 0 || len(ports) == 0 || slices.ContainsFunc(ports, func(exposed string) bool { return php.LooseEqual(port, exposed) }) {
		return
	}
	d.warn("%s", fmt.Sprintf("Warning: PORT environment variable (%d) does not match configured ports_exposes: %s. It could case \"bad gateway\" or \"no server\" errors. Check the \"General\" page to fix it.", port, strings.Join(ports, ",")))
}

// runtimeValue is the value of runtimeEnvironmentAssignment(). Variables saved before exact escaping keep the old line,
// so their containers get the same value as before.
func (d *deployment) runtimeValue(variable *models.EnvironmentVariable) string {
	exact := false
	d.withOwner(func(owner *envvars.Owner) (err error) {
		exact, err = owner.UsesExactEscaping(variable)
		return err
	})
	if !exact {
		if d.usesRemoteSecret(variable) {
			return secretmanager.Dotenv(d.resolveVariable(variable))
		}
		return d.legacyValue(variable)
	}
	resolved := d.sharedResolved(variable)
	if stored := d.storedValue(variable); stored != nil && secretmanager.HasReference(*stored) || secretmanager.HasReference(resolved) {
		return composeQuoted(d.resolveVariable(variable), false)
	}
	start := phpvalue.TrimLeft(resolved)
	document := (strings.HasPrefix(start, "{") || strings.HasPrefix(start, "[")) && php.ValidJSON(resolved)
	return composeQuoted(resolved, !document && !variable.IsLiteral && !variable.IsMultiline)
}

// buildtimeVariables is generate_buildtime_environment_variables(): KEY=VALUE lines that Bash sources before the build.
// A later source of a name replaces the value of an earlier one.
func (d *deployment) buildtimeVariables() *php.Array {
	d.debugLine(debugRule)
	d.debugLine("Generating build-time environment variables")
	d.debugLine(debugRule)
	values := php.NewArray()
	if d.buildPack == "nixpacks" {
		d.addNixpacksPlan(values)
	}
	quote := func(set *php.Array) {
		for _, key := range set.Keys() {
			values.Set(key, remote.Quote(php.String(set.Get(key))))
		}
	}
	quote(d.coolifyVariablesFor(true))
	if d.buildPack == "dockercompose" {
		quote(d.composeServiceNames())
		quote(d.composeServiceURLs())
	}
	for _, variable := range d.userBuildVariables(d.variableOrder()) {
		key := variable.Key
		if d.buildPack == "railpack" && dockerClientVariable(key) {
			continue
		}
		if d.usesRemoteSecret(variable) {
			values.Set(key, remote.Quote(d.resolveVariable(variable)))
			continue
		}
		kind, value := "normal (allows expansion)", d.legacyValue(variable)
		if variable.IsLiteral || variable.IsMultiline {
			kind, value = "literal/multiline", remote.Quote(strings.Trim(value, "'"))
		} else {
			value = bashDoubleQuoted(value)
		}
		if values.Has(key) {
			d.debugLine("User override: %s (value replaced)", key)
		}
		values.Set(key, value)
		d.debugLine("Build-time env: %s", key)
		d.debugLine("  Type: %s", kind)
		d.debugLine("  Value length: %d", len(value))
	}
	lines := php.NewArray()
	for _, key := range values.StringKeys() {
		lines.Append(d.validBuildtimeKey(key, "the build-time environment") + "=" + php.String(values.Get(key)))
	}
	d.debugLine(debugRule)
	d.debugLine("Total build-time env variables: %d", lines.Len())
	d.debugLine(debugRule)
	return lines
}

// addNixpacksPlan adds the variables of the plan that Coolify or the team chose. The shell that starts the Docker CLI
// sources this file, so the other names of the plan reach the build only as build arguments.
func (d *deployment) addNixpacksPlan(values *php.Array) {
	plan := d.nixpacksPlanJSON.Array("variables")
	if plan.Len() == 0 {
		return
	}
	planOnly := d.nixpacksPlanVariables()
	d.debugLine("Adding %d nixpacks plan variables to buildtime.env", plan.Len())
	for _, key := range plan.StringKeys() {
		if strings.HasPrefix(key, "COOLIFY_") || strings.HasPrefix(key, "SERVICE_") {
			continue
		}
		if d.validBuildtimeKey(key, "the Nixpacks plan"); planOnly.Has(key) {
			continue
		}
		values.Set(key, remote.Quote(php.String(plan.Get(key))))
		d.debugLine("Nixpacks var: %s", key)
	}
}

// userBuildVariables are the build-time variables of the user, without those that a build cannot use.
func (d *deployment) userBuildVariables(order sqltext.SQL) []*models.EnvironmentVariable {
	return slices.DeleteFunc(d.withoutLegacyKeys(d.deployedVariables(order, notBuildpackControl+onlyBuildtime)), func(variable *models.EnvironmentVariable) bool {
		return d.generatedByCompose(variable) || d.omitted(variable)
	})
}

// generateEnvironment is generate_env_variables(): the values for build arguments and build secrets.
func (d *deployment) generateEnvironment() {
	d.envArgs = php.NewArray()
	if d.setting.IncludeSourceCommitInBuild {
		d.envArgs.Set("SOURCE_COMMIT", d.commit)
	}
	own := d.coolifyVariablesFor(true)
	for _, key := range own.Keys() {
		if value := own.Get(key); value != nil && value != "" {
			d.envArgs.Set(key, value)
		}
	}
	for _, variable := range d.userBuildVariables(storedOrder) {
		value := ""
		if d.usesRemoteSecret(variable) {
			value = d.resolveVariable(variable)
		} else {
			value = d.legacyValue(variable)
		}
		d.envArgs.Set(variable.Key, value)
	}
}
