package compose

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

func newServiceParser(s *Service) *parser {
	return &parser{Resource: &s.Resource, service: s, magic: php.NewArray()}
}

// ParseService is serviceParser(). It returns the generated document, and an
// empty one for a Compose file that is not valid YAML.
func ParseService(s *Service) (document *php.Array, err error) {
	defer recoverError(&err)
	s.MovedDomains, s.Changes = nil, nil
	if p := newServiceParser(s); s.IsLegacy() {
		document = p.parseLegacyService()
	} else {
		document = p.parseService()
	}
	return document, nil
}

func (p *parser) parseService() *php.Array {
	source, services, ok := p.readServices()
	if !ok {
		return php.NewArray()
	}
	p.comments = environmentComments(p.ComposeRaw)
	p.deleteVariables(func(variable *Variable) bool {
		return strings.HasPrefix(variable.Key, "$") || strings.HasSuffix(variable.Key, "}")
	})
	existing := make(map[string]bool)
	for _, variable := range p.Variables {
		existing[variable.Key] = true
	}
	top := readTopLevel(source)
	p.declareNetworkVariables(top.networks)
	top.volumes = top.volumes.Filter(func(_, volume any) bool { return volume != nil })
	var legacyNulls []Variable
	for _, variable := range p.Variables {
		if variable.PreserveNull && variable.Value == nil {
			legacyNulls = append(legacyNulls, *variable)
		}
	}

	used := p.syncParts(services)
	for _, key := range services.Keys() {
		p.declareServiceDomains(services, php.String(key), services.Get(key))
	}
	drained := make(map[string]bool)
	for _, part := range p.service.allParts() {
		drained[part.Name] = part.LogDrain
	}
	names := serviceNames(services, 0)
	for _, key := range services.Keys() {
		name := php.String(key)
		service := p.readService(name, services.Get(key))
		if p.Server.LogDrain != nil && drained[name] {
			service.logging = p.Server.LogDrain.Clone()
		}
		top.services.Set(key, p.buildService(service, top, names, legacyNulls))
	}

	document := top.document()
	p.finish(document, p.ComposeRaw, contentFields)
	p.fillBareDefaults(existing)
	p.syncRequired()
	if len(used) > 0 {
		for _, part := range p.service.Parts {
			part.syncFileStatuses(p.mounted)
		}
	}
	return document
}

// syncParts gives each Compose service a row and marks the rows of removed services.
func (p *parser) syncParts(services *php.Array) []*Part {
	existing := p.service.applications()
	active := slices.DeleteFunc(slices.Clone(existing), func(part *Part) bool { return part.IsRemoved })
	var used []*Part
	for _, key := range services.Keys() {
		name, section := php.String(key), services.Get(key)
		checkServiceName(name)
		checkServiceScale(name, section)
		used = append(used, p.savePart(name, section))
	}
	p.service.markRemovedParts(used)
	p.moveRenamedDomains(existing, active)
	return used
}

func (p *parser) savePart(name string, section any) *Part {
	image := getText(section, "image")
	checkServiceSection(section)
	part := p.resolvePart(name, isDatabase(image, section))
	p.saveImage(part, image)
	return part
}

// declareServiceDomains adds the SERVICE_ variables of a Compose service and the domain of its application.
func (p *parser) declareServiceDomains(services *php.Array, name string, section any) {
	part := p.savePart(name, section)
	if strings.Contains(phpvalue.OrEmpty(part.Image), "pocketbase") {
		part.Gzip = false
	}
	environment := environmentOf(section)
	if !part.IsDatabase {
		p.importEndpoints(part, true)
	}
	magic := php.NewArray()
	addMagicNames(environment, magic)
	for _, key := range environment.StringKeys() {
		if isServiceURLKey(key) && !p.isCopiedDeclaration(services, part, key) {
			p.declareServiceURL(part, key, text(environment.Get(key)))
		}
	}
	p.magic = p.magic.Merge(magic)
	for _, key := range magic.StringKeys() {
		command := magicCommand(key)
		if command != "URL" && command != "FQDN" {
			p.firstOrAdd(key, newVariable{value: p.secret(key, command, false), comment: p.comment(key)})
			continue
		}
		p.declareReadURL(part, key, command)
	}
}

// declareServiceURL handles "SERVICE_URL_WEB_3000=/path" in the environment of the service.
func (p *parser) declareServiceURL(part *Part, key, value string) {
	parsed, name := parseServiceVariable(key), serviceNameInKey(key)
	hasPort := php.Truthy(parsed.port)
	generated := parsed.service + "-" + p.UUID
	host, url := p.Server.generateHost(generated), p.Server.generateURL(generated, false)
	portURL := ""
	if !part.IsDatabase && !blank(part.FQDN) {
		first, ok := p.endpointURL(part, name)
		if !ok {
			first = firstDomain(part.FQDN)
		}
		url = urlWithoutPort(first)
		host = url
		if hasPort {
			portURL = urlWithoutPort(domainForPort(*part.FQDN, parsed.port, part.DomainPortOverrides))
			if portURL == urlWithoutPort(firstDomain(part.FQDN)) {
				portURL = ""
			}
		}
	}
	host = after(host, "://")
	path := ""
	if strings.HasPrefix(value, "/") && value != "/" {
		path = value
	}
	addPath := func(text string) string { return strings.TrimSuffix(text, path) + path }
	host, url = addPath(host), addPath(url)
	hostWithPort, urlWithPort := host, url
	if portURL != "" {
		urlWithPort = addPath(portURL)
		hostWithPort = after(urlWithPort, "://")
	}
	if !part.IsDatabase && part.FQDN == nil && !part.IsDomainRemoved {
		p.saveDomain(part, &url)
	}
	set := func(key, value string) { p.setVariable(key, newVariable{value: &value, comment: p.comment(key)}) }
	set("SERVICE_FQDN_"+name, host)
	set("SERVICE_URL_"+name, url)
	if hasPort {
		set("SERVICE_FQDN_"+name+"_"+parsed.port, hostWithPort+":"+parsed.port)
		set("SERVICE_URL_"+name+"_"+parsed.port, urlWithPort+":"+parsed.port)
	}
}

// declareReadURL handles "$SERVICE_URL_WEB" in a value. command is "URL" or "FQDN".
func (p *parser) declareReadURL(part *Part, key, command string) {
	name := phpvalue.ASCIILower(after(key, "SERVICE_"+command+"_"))
	generated := strings.ReplaceAll(name, "_", "-") + "-" + p.UUID
	url := p.Server.generateURL(generated, false)
	values := map[string]string{"URL": url, "FQDN": p.generateFQDN(generated)}
	twin := map[string]string{"URL": "FQDN", "FQDN": "URL"}[command]

	withPort := regexp.MustCompile(`^` + regexp.QuoteMeta(key) + `_[0-9]+$`)
	isDeclared := slices.ContainsFunc(p.Variables, func(variable *Variable) bool {
		return variable.Key == key || withPort.MatchString(variable.Key)
	})
	if owner := p.findPartForVariable(name); owner == part && owner != nil && !isDeclared && !owner.IsDomainRemoved &&
		(!strings.Contains(phpvalue.OrEmpty(owner.FQDN), ":") || !phpvalue.IsDigits(afterLast(*owner.FQDN, ":"))) {
		p.saveDomain(owner, &url)
	}
	for _, variable := range [][2]string{{key, command}, {"SERVICE_" + twin + "_" + phpvalue.ASCIIUpper(name), twin}} {
		value := values[variable[1]]
		p.firstOrAdd(variable[0], newVariable{value: &value, comment: p.comment(variable[0])})
	}
}

// buildService updates the storages and variables of a Compose service and returns its generated section.
func (p *parser) buildService(s *composeService, top *topLevel, names *php.Array, legacyNulls []Variable) *php.Array {
	part := p.savePart(s.name, s.section)
	isDatabase := isDatabase(s.image, s.section)
	if part.IsMigrated {
		isDatabase = part.IsDatabase
	}
	containerName := s.name + "-" + p.UUID
	owner := mountOwner{Storages: &part.Storages, service: s.name}
	s.volumes = p.mountVolumes(owner, top, collect(get(s.section, "volumes")))
	s.joinNetworks(top, p.UUID, nil)
	ports := collect(get(s.section, "ports"))
	part.Ports = ptr(publishedPorts(ports))

	p.declareVariables(s)
	p.provide(s, "COOLIFY_RESOURCE_UUID", p.UUID)
	p.provide(s, "COOLIFY_CONTAINER_NAME", containerName)
	if !part.IsDatabase {
		p.importEndpoints(part, true)
		synced := p.syncEndpointVariables(part)
		for _, key := range synced.Keys() {
			if s.environment.Has(key) && !strings.HasPrefix(text(s.environment.Get(key)), "$") {
				s.environment.Set(key, synced.Get(key))
			}
		}
	}
	domains := part.domains()
	for i, domain := range domains {
		if domain == "0" {
			domains[i] = ""
		}
	}
	isRouted := !isDatabase && !part.IsDatabase && hasDomain(domains)
	if isRouted {
		s.provideDomains("COOLIFY_FQDN", domains, hostWithoutPort)
		s.provideDomains("COOLIFY_URL", domains, urlWithoutPort)
	}
	p.provideDefaults(s)
	p.fillEnvironment(s)

	displayName := part.Name
	if part.HumanName != nil {
		displayName = *part.HumanName
	}
	s.labels = p.withManagedLabels(s.labels, p.managedLabels(containerName, displayName, part))
	if isRouted {
		s.labels = p.addProxyLabels(s.labels, proxyRoute{
			uuid: p.UUID, service: s.name, image: s.image, domains: domains, noindex: part.NoindexDomains,
			portOverrides: part.DomainPortOverrides, port: p.partPort(part),
			forceHTTPS: part.ForceHTTPS, permanentRedirect: part.PermanentRedirect, gzip: part.Gzip, stripPrefix: part.StripPrefix,
			redirect: phpvalue.OrEmpty(part.Redirect), certificateResolver: p.Server.resolver(part.CertificateResolver),
			analytics: p.Server.TrafficAnalytics, logAppend: p.Server.CaddyLogAppend,
		}, s.networkMode, p.UUID)
	}
	if get(s.section, "restart") == "no" || php.Truthy(get(s.section, "exclude_from_hc")) {
		part.ExcludeFromStatus = true
	}

	service := s.document(containerName)
	if !service.Has("stop_grace_period") && !service.Has("extends") {
		service.Set("stop_grace_period", "30s")
	}
	s.addSections(service, ports, names, legacyNulls)
	setIfFilled(service, "depends_on", collect(get(s.section, "depends_on")))
	service.Set("env_file", environmentFiles(get(s.section, "env_file"), s.name))
	return service
}

// publishedPorts is the text in the ports column of a part.
func publishedPorts(ports *php.Array) string {
	var published []string
	for _, port := range ports.Values() {
		switch port := port.(type) {
		case string, int, float64:
			published = append(published, php.String(port))
		case *php.Array:
			mapping := getText(port, "target")
			if host := getText(port, "published"); host != "" {
				mapping = host + ":" + mapping
			}
			if protocol := getText(port, "protocol"); protocol != "" {
				mapping += "/" + protocol
			}
			published = append(published, mapping)
		}
	}
	return strings.Join(published, ",")
}
