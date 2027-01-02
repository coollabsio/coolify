package compose

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// ApplicationParse selects what ParseApplication generates.
type ApplicationParse struct {
	PullRequest int // 0 for the application
	PreviewID   int
	Commit      string // tag of the images that Docker Compose builds
}

func newApplicationParser(a *Application, options ApplicationParse) *parser {
	a.isApplication = true
	return &parser{Resource: &a.Resource, application: a, magic: php.NewArray(), pullRequest: options.PullRequest}
}

// ParseApplication is applicationParser(). It returns the generated document,
// and an empty one for a Compose file that is not valid YAML. The legacy parser
// returns nil for such a file.
func ParseApplication(a *Application, options ApplicationParse) (document *php.Array, err error) {
	defer recoverError(&err)
	a.Changes = nil
	return newApplicationParser(a, options).parse(options), nil
}

func (p *parser) parse(options ApplicationParse) *php.Array {
	if p.IsLegacy() {
		return p.parseLegacyApplication(options)
	}
	return p.parseApplication(options)
}

func (a *Application) preview(id, pullRequest int) *Preview {
	for _, preview := range a.Previews {
		if id != 0 && preview.ID == id {
			return preview
		}
	}
	for _, preview := range a.Previews {
		if preview.PullRequestID == pullRequest {
			return preview
		}
	}
	return nil
}

// renamesServices is renamesPreviewComposeServices(). A preview on a network
// of the user needs its own service names, because the names resolve there.
// The legacy parser always renames them.
func (a *Application) renamesServices() bool {
	if a.IsLegacy() || a.Settings.ConnectToDockerNetwork {
		return true
	}
	document, err := ParseDocument(a.ComposeRaw)
	if err != nil {
		return false
	}
	networks, ok := get(document, "networks").(*php.Array)
	return ok && slices.ContainsFunc(networks.Values(), func(network any) bool {
		return !php.Blank(get(network, "name")) || php.Truthy(get(network, "external"))
	})
}

// applicationBuild is what the services of one application parse share.
type applicationBuild struct {
	ApplicationParse
	preview         *Preview
	domains         *php.Array // docker_compose_domains of the application or the preview
	names           *php.Array // the SERVICE_NAME_ variables
	legacyNulls     []Variable
	renamesServices bool
	containerSuffix string
	access          proxyAccess
}

func (p *parser) parseApplication(options ApplicationParse) *php.Array {
	a := p.application
	source, services, ok := p.readServices()
	if !ok {
		return php.NewArray()
	}
	isPreview := p.pullRequest != 0
	build := &applicationBuild{ApplicationParse: options, containerSuffix: a.containerSuffix(p), names: php.NewArray()}
	if isPreview {
		build.preview = a.preview(options.PreviewID, options.PullRequest)
		build.renamesServices = a.renamesServices()
		p.isPublicPreview = a.Settings.PublicPreviews && (build.preview == nil || !build.preview.KeepsProductionValue)
		p.keepsRows = a.UsePullRequestCompose
	}
	build.access = p.composeAccess()
	top := readTopLevel(source)
	if !p.keepsRows {
		p.declareNetworkVariables(top.networks)
	}
	for _, name := range top.volumes.Keys() {
		if top.volumes.Get(name) == nil {
			top.volumes.Set(name, php.NewArray())
		}
	}
	build.legacyNulls = p.legacyNulls()

	for _, key := range services.Keys() {
		checkServiceName(php.String(key))
		p.declareApplicationService(services, services.Get(key))
	}
	if a.BuildPack == "dockercompose" {
		pullRequest := 0
		if build.renamesServices {
			pullRequest = p.pullRequest
		}
		build.names = serviceNames(services, pullRequest)
	}
	for _, key := range services.Keys() {
		name := php.String(key)
		service := p.readService(name, services.Get(key))
		if p.Server.LogDrain != nil && a.Settings.LogDrain {
			service.logging = p.Server.LogDrain.Clone()
		}
		section := p.buildApplicationService(service, top, build)
		if build.renamesServices {
			name = previewName(name, p.pullRequest)
		}
		top.services.Set(name, section)
	}
	for _, name := range p.ownPreviewVolumes {
		top.volumes.Delete(name)
	}

	document := top.document()
	if !isPreview {
		p.finish(document, p.ComposeRaw, contentFields)
	} else if p.composeForgotten {
		p.Compose = nil
	}
	if !p.keepsRows {
		p.syncRequired()
		a.syncFileStatuses(p.mounted)
	}
	if !isPreview {
		p.syncDatabases(services)
	}
	return document
}

func (p *parser) legacyNulls() []Variable {
	var rows []Variable
	seen := make(map[string]bool)
	for _, preview := range []bool{p.pullRequest != 0, false} {
		for _, variable := range p.variables(preview) {
			if !seen[variable.Key] {
				seen[variable.Key] = true
				rows = append(rows, *variable)
			}
		}
	}
	return rows
}

// containerSuffix is generateApplicationContainerName().
func (a *Application) containerSuffix(p *parser) string {
	name := a.UUID
	if a.Settings.ConsistentContainerName && a.Settings.CustomInternalName != "" {
		name = a.Settings.CustomInternalName
	}
	switch {
	case p.pullRequest != 0:
		return previewName(name, p.pullRequest)
	case a.Settings.ConsistentContainerName:
		return name
	case a.Settings.CustomContainerNamePrefix != "":
		name = a.Settings.CustomContainerNamePrefix
	}
	return name + "-" + a.Now.Format("20060102T150405")
}

// saveDomain sets the fqdn of the application with the model events.
func (a *Application) saveDomain(fqdn string) {
	a.FQDN, a.DomainPortOverrides = normalizePorts(&fqdn, a.DomainPortOverrides)
	current := domainList(a.FQDN)
	domains := decodeDomains(a.ComposeDomains)
	for _, entry := range domains.Values() {
		current = append(current, domainList(domainEntry(entry))...)
	}
	a.NoindexDomains = keepNoindex(a.NoindexDomains, current)
	a.record(Updated, Columns{{"fqdn", copyText(a.FQDN)}, {"domain_port_overrides", a.DomainPortOverrides}, {"noindex_domains", a.NoindexDomains}})
}

// addDomain gives a Compose service a domain when it has no entry yet.
func (a *Application) addDomain(services *php.Array, name, domain string) {
	names := services.StringKeys()
	service, ok := findServiceName(name, names)
	if !ok {
		return
	}
	domains := decodeDomains(a.ComposeDomains)
	if hasDomainEntry(domains, service) {
		return
	}
	putServiceDomain(domains, service, domain, names)
	a.ComposeDomains = ptr(php.EncodeJSON(domains))
	a.record(Updated, Columns{{"docker_compose_domains", copyText(a.ComposeDomains)}})
}

func (p *parser) declareApplicationService(services *php.Array, section any) {
	environment := environmentOf(section)
	magic := php.NewArray()
	addMagicNames(environment, magic)
	for _, key := range environment.StringKeys() {
		if isServiceURLKey(key) {
			p.declareApplicationURL(services, key, text(environment.Get(key)))
		}
	}
	p.magic = p.magic.Merge(magic)
	for _, key := range magic.StringKeys() {
		switch command := magicCommand(key); {
		case command == "URL" || command == "FQDN":
			p.declareApplicationReadURL(services, key)
		case p.pullRequest != 0:
			p.declarePreviewSecret(key, command)
		default:
			p.firstOrAdd(key, newVariable{value: p.secret(key, command, false)})
		}
	}
}

// declareApplicationURL handles "SERVICE_URL_WEB_3000=/path" in the environment of a Compose service.
func (p *parser) declareApplicationURL(services *php.Array, key, value string) {
	a, parsed := p.application, parseServiceVariable(key)
	port, path := "", ""
	if php.Truthy(parsed.port) {
		port = ":" + parsed.port
	}
	if strings.HasPrefix(value, "/") && value != "/" {
		path = value
	}
	if strings.HasPrefix(key, "SERVICE_FQDN_") {
		domain := p.generateFQDN(p.UUID)
		if !blank(a.FQDN) {
			domain = *a.FQDN
		}
		domain += path
		if a.FQDN == nil && !p.keepsRows {
			p.loaded = nil
			a.saveDomain(domain + port)
		}
		if p.pullRequest == 0 {
			name := key
			if parsed.port != "" {
				name = beforeLast(key, "_")
			}
			p.setVariable(name, newVariable{value: &domain})
		}
	}
	if a.BuildPack == "dockercompose" && !p.keepsRows {
		url := p.Server.generateURL(strings.ReplaceAll(parsed.service, "_", "-")+"-"+p.UUID, false)
		a.addDomain(services, normalizeServiceName(parsed.service), url+path+port)
	}
}

// declareApplicationReadURL handles "$SERVICE_URL_WEB" in a value.
func (p *parser) declareApplicationReadURL(services *php.Array, key string) {
	parsed, name := parseServiceVariable(key), serviceNameInKey(key)
	generated := strings.ReplaceAll(parsed.service, "_", "-") + "-" + p.UUID
	host, url := p.Server.generateHost(generated), p.Server.generateURL(generated, false)
	hasPort := php.Truthy(parsed.port)
	if p.pullRequest == 0 {
		add := func(key, value string) { p.firstOrAdd(key, newVariable{value: &value}) }
		add("SERVICE_FQDN_"+name, host)
		add("SERVICE_URL_"+name, url)
		if hasPort {
			add("SERVICE_FQDN_"+name+"_"+parsed.port, host+":"+parsed.port)
			add("SERVICE_URL_"+name+"_"+parsed.port, url+":"+parsed.port)
		}
	}
	if p.application.BuildPack == "dockercompose" {
		if hasPort {
			url += ":" + parsed.port
		}
		p.application.addDomain(services, normalizeServiceName(parsed.service), url)
	}
}

// declarePreviewSecret gives a preview its own secret. A public preview never keeps the production value.
func (p *parser) declarePreviewSecret(key, command string) {
	value := p.secret(key, command, true)
	variable := p.variable(key, true)
	if variable == nil {
		p.addVariable(key, true, newVariable{value: value})
		return
	}
	var production *string
	if other := p.variable(key, false); other != nil {
		production = other.Value
	}
	if p.isPublicPreview && sameText(variable.Value, production) {
		p.updateValue(variable, value)
	}
}

// syncServiceURLs is syncComposeServiceUrlVariables().
func (p *parser) syncServiceURLs(name string, domains *string) {
	if blank(domains) {
		pattern := serviceURLPattern(name)
		for _, variable := range p.variables(false) {
			if pattern.MatchString(variable.Key) {
				p.updateValue(variable, nil)
			}
		}
		return
	}
	var keys []string
	for _, variable := range p.variables(false) {
		keys = append(keys, variable.Key)
	}
	values := serviceURLValues(name, *domains, keys, p.application.DomainPortOverrides)
	for _, key := range values.StringKeys() {
		p.setVariable(key, newVariable{value: ptr(values.Get(key).(string))})
	}
}

// buildApplicationService updates the storages and variables of a Compose service and returns its generated section.
func (p *parser) buildApplicationService(s *composeService, top *topLevel, build *applicationBuild) *php.Array {
	a := p.application
	isPreview := p.pullRequest != 0
	checkServiceSection(s.section)
	isDatabase := isDatabase(s.image, s.section)
	containerName := s.name + "-" + build.containerSuffix
	s.volumes = p.mountVolumes(mountOwner{Storages: &a.Storages}, top, collect(get(s.section, "volumes")))
	ports := collect(get(s.section, "ports"))
	p.joinApplicationNetworks(s, top, build)

	p.declareVariables(s)
	branch := a.GitBranch
	if isPreview {
		branch = "pull/" + strconv.Itoa(p.pullRequest) + "/head"
	}
	p.provide(s, "COOLIFY_BRANCH", `"`+branch+`"`)
	p.provide(s, "COOLIFY_RESOURCE_UUID", p.UUID)
	p.provide(s, "COOLIFY_CONTAINER_NAME", containerName)
	build.domains = p.composeDomains(build)
	for _, name := range build.domains.StringKeys() {
		p.provideServiceURL(s, name, domainEntry(build.domains.Get(name)))
	}
	var domains []string
	if list := serviceDomains(build.domains, s.name); !blank(list) {
		domains = strings.Split(*list, ",")
	}
	if isPreview {
		for i, domain := range domains {
			domains[i] = phpvalue.Trim(domain)
		}
	}
	isRouted := !isDatabase && hasDomain(domains)
	if isRouted {
		s.provideDomains("COOLIFY_URL", domains, urlWithoutPort)
		s.provideDomains("COOLIFY_FQDN", domains, hostWithoutPort)
	}
	p.provideDefaults(s)
	p.fillEnvironment(s)

	s.labels = p.withManagedLabels(s.labels, p.managedLabels(metricsName(s.name, p), p.Name, nil))
	if isRouted {
		s.labels = p.addProxyLabels(s.labels, p.applicationRoute(s, build, domains), s.networkMode, previewSuffixed(p.UUID, p.pullRequest))
	}

	service := s.document(containerName)
	limitReplicas(service, isPreview)
	if image, ok := a.imageOverride(s); ok {
		service.Set("image", image)
	}
	s.addSections(service, ports, build.names, build.legacyNulls)
	p.addDependencies(s, service, build)
	if !isNull(s.section, "build") && isNull(s.section, "image") && php.Truthy(build.Commit) {
		tag := build.Commit[:min(len(build.Commit), 128)]
		if isPreview {
			tag = "pr-" + strconv.Itoa(p.pullRequest)
		}
		service.Set("image", p.UUID+"_"+s.name+":"+tag)
	}
	return service
}

// metricsName is generateComposeContainerMetricsName().
func metricsName(service string, p *parser) string {
	name := php.Slug(service)
	if name != service {
		hash := sha256.Sum256([]byte(service))
		name += "-" + hex.EncodeToString(hash[:])[:8]
	}
	return previewName(name+"-"+p.UUID, p.pullRequest)
}

func previewSuffixed(name string, pullRequest int) string {
	if pullRequest == 0 {
		return name
	}
	return name + "-" + strconv.Itoa(pullRequest)
}

func (p *parser) joinApplicationNetworks(s *composeService, top *topLevel, build *applicationBuild) {
	var aliases any
	if p.pullRequest != 0 {
		alias := s.name
		if !build.renamesServices {
			alias = previewName(s.name, p.pullRequest)
		}
		aliases = php.Map("aliases", php.List(alias))
	}
	s.joinNetworks(top, previewSuffixed(p.UUID, p.pullRequest), aliases)
	if !s.networkMode && p.application.Settings.ConnectToDockerNetwork {
		s.networks.Set(p.Network, nil)
		top.networks.Set(p.Network, php.Map("name", p.Network, "external", true))
	}
}

func (p *parser) composeDomains(build *applicationBuild) *php.Array {
	switch {
	case p.application.BuildPack != "dockercompose":
		return php.NewArray()
	case p.pullRequest == 0:
		return decodeDomains(p.application.ComposeDomains)
	case build.preview != nil && build.PreviewID != 0 && build.preview.ID == build.PreviewID:
		return decodeDomains(build.preview.ComposeDomains)
	}
	return php.NewArray()
}

// provideServiceURL adds SERVICE_URL_ and SERVICE_FQDN_ of one Compose service to the environment of every service.
func (p *parser) provideServiceURL(s *composeService, name string, domains *string) {
	name = strings.ToUpper(normalizeServiceName(name))
	if !blank(domains) {
		url := parseURL(domainForPort(*domains, "", nil)).WithoutPort()
		s.provided.Set("SERVICE_URL_"+name, url.String())
		s.provided.Set("SERVICE_FQDN_"+name, url.Host)
	}
	if p.pullRequest == 0 {
		p.syncServiceURLs(name, domains)
	}
}

func (p *parser) applicationRoute(s *composeService, build *applicationBuild, domains []string) proxyRoute {
	a := p.application
	route := proxyRoute{
		uuid: previewSuffixed(p.UUID, p.pullRequest), service: s.name, image: s.image, domains: domains,
		noindex: a.NoindexDomains, portOverrides: a.DomainPortOverrides, port: firstPort(s.section),
		forceHTTPS: a.Settings.ForceHTTPS, permanentRedirect: a.Settings.PermanentRedirect,
		gzip: a.Settings.Gzip, stripPrefix: a.Settings.StripPrefix,
		certificateResolver: p.Server.resolver(a.Settings.CertificateResolver),
		analytics:           p.Server.TrafficAnalytics, logAppend: p.Server.CaddyLogAppend, access: build.access,
	}
	if p.pullRequest != 0 {
		route.noindex, route.portOverrides = domains, build.preview.DomainPortOverrides
	}
	if name, ok := findServiceName(s.name, build.domains.StringKeys()); ok {
		route.redirect, _ = get(build.domains.Get(name), "redirect").(string)
	}
	return route
}

// limitReplicas is applyComposeServiceReplicas(). Docker Compose cannot scale a service with a container name.
func limitReplicas(service *php.Array, isPreview bool) {
	if max(php.Int(service.Get("scale")), php.Int(get(service, "deploy", "replicas"))) <= 1 {
		return
	}
	if !isPreview {
		service.Delete("container_name")
		return
	}
	service.Delete("scale")
	deploy := collect(service.Get("deploy"))
	deploy.Set("replicas", 1)
	service.Set("deploy", deploy)
}

// imageOverride is composeImageOverride(): an image that the user updated in Coolify.
func (a *Application) imageOverride(s *composeService) (string, bool) {
	if a.ImageOverrides == nil || s.image == "" {
		return "", false
	}
	override := get(a.ImageOverrides, strings.Split(s.name, ".")...) // PHP reads a dot in the name as a path
	from, hasFrom := get(override, "from").(string)
	to, hasTo := get(override, "to").(string)
	return to, hasFrom && hasTo && phpvalue.Trim(s.image) == phpvalue.Trim(from)
}

func (p *parser) addDependencies(s *composeService, service *php.Array, build *applicationBuild) {
	dependencies := collect(get(s.section, "depends_on"))
	fileOwner := s.name
	if build.renamesServices {
		renamed := php.NewArray()
		for _, key := range dependencies.Keys() {
			if php.IsNumeric(key) {
				renamed.Set(key, previewName(text(dependencies.Get(key)), p.pullRequest))
			} else {
				renamed.Set(previewName(php.String(key), p.pullRequest), dependencies.Get(key))
			}
		}
		dependencies = renamed
		fileOwner = previewName(s.name, p.pullRequest)
	}
	setIfFilled(service, "depends_on", dependencies)
	service.Set("env_file", environmentFiles(get(s.section, "env_file"), fileOwner))
}

// syncDatabases is syncComposeApplicationDatabases(): Coolify can back up the databases of a Compose application.
func (p *parser) syncDatabases(services *php.Array) {
	a := p.application
	var used []*Database
	for _, key := range services.Keys() {
		name, section := php.String(key), services.Get(key)
		image, _ := get(section, "image").(string)
		image, ok := resolveImage(image, func(key string) string {
			if variable := p.variable(key, false); variable != nil {
				return phpvalue.OrEmpty(variable.Value)
			}
			return ""
		})
		if !php.IsArray(section) {
			section = nil
		}
		if !ok || !isDatabase(image, section) || !containsAny(databaseType(image), "mysql", "postgres", "postgis", "mariadb", "mongo", "cassandra") {
			continue
		}
		database := a.database(name)
		if database.Image != nil && backupEngine(database.kind()) != backupEngine(databaseType(image)) {
			database.DisableBackups = true
		}
		database.Image, database.IsRemoved = &image, false
		used = append(used, database)
	}
	for _, database := range a.Databases {
		if !slices.Contains(used, database) && !database.IsRemoved {
			database.IsRemoved, database.DisableBackups = true, true
		}
	}
}

func (a *Application) database(name string) *Database {
	for _, database := range a.Databases {
		if database.Name == name {
			return database
		}
	}
	database := &Database{Name: name}
	a.Databases = append(a.Databases, database)
	a.record(Created, database)
	return database
}

func (d *Database) kind() string {
	if !blank(d.CustomType) {
		return *d.CustomType
	}
	return databaseType(phpvalue.OrEmpty(sanitized(d.Image)))
}
