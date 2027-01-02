package compose

import (
	"slices"
	"strconv"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// parseLegacyApplication is the branch of parseDockerComposeFile() for an
// application. It saves no storages, because PHP never did. It returns nil for
// a file that is not valid YAML.
func (p *parser) parseLegacyApplication(options ApplicationParse) *php.Array {
	if !php.Truthy(p.ComposeRaw) {
		return php.NewArray()
	}
	p.Warnings = nil
	source, err := ParseDocument(p.ComposeRaw)
	if err != nil {
		return nil
	}
	top := readTopLevel(source)
	declared := top.volumes.Clone()
	top.volumes = dropNullVolumes(top.volumes)
	if p.pullRequest != 0 {
		top.volumes = php.NewArray()
	}
	services := collect(get(source, "services"))
	for _, key := range services.Keys() {
		top.services.Set(key, p.buildLegacyApplicationService(php.String(key), services.Get(key), top, declared, options))
	}
	if p.pullRequest != 0 {
		for _, key := range top.services.Keys() {
			name := php.String(key)
			top.services.Set(previewName(name, p.pullRequest), top.services.Get(key))
			if !strings.Contains(name, ".") { // PHP reads a dot in the name as a path, and removes nothing.
				top.services.Delete(key)
			}
		}
	}
	document := top.legacyDocument()
	p.finish(document, p.ComposeRaw, nil)
	return document
}

func (p *parser) buildLegacyApplicationService(name string, section any, top *topLevel, declared *php.Array, options ApplicationParse) *php.Array {
	a := p.application
	variables := collect(get(section, "environment")).Merge(collect(get(section, "build", "args")))
	labels := legacyLabels(section)
	containerName := name + "-" + a.containerSuffix(p)
	service, ok := section.(*php.Array)
	if !ok {
		service = php.NewArray()
	}
	service = service.Clone()
	if volumes := collect(service.Get("volumes")); volumes.Len() > 0 && (p.ParsingVersion == "1" || p.ParsingVersion == "2") {
		for _, index := range volumes.Keys() {
			volumes.Set(index, p.legacyApplicationVolume(volumes.Get(index), top, declared))
		}
		service.Set("volumes", volumes)
	}
	if dependencies := collect(service.Get("depends_on")); p.pullRequest != 0 && dependencies.Len() > 0 {
		for _, key := range dependencies.Keys() {
			dependency := dependencies.Get(key)
			if dependency == nil || php.IsArray(dependency) {
				given := "null"
				if dependency != nil {
					given = "array"
				}
				failAs("TypeError", "addPreviewDeploymentSuffix(): Argument #1 ($name) must be of type string, "+given+" given")
			}
			dependencies.Set(key, previewName(php.String(dependency), p.pullRequest))
		}
		service.Set("depends_on", dependencies)
	}
	checkServiceSection(section)

	declareLegacyNetworks(top, service.Get("networks"))
	network := previewSuffixed(p.UUID, p.pullRequest)
	declareLegacyNetwork(top, network)
	networks := legacyNetworks(service.Get("networks"), network)
	if a.Settings.ConnectToDockerNetwork {
		networks.Set(p.Network, nil)
		declareLegacyNetwork(top, p.Network)
	}
	service.Set("networks", networks)

	for _, key := range variables.Keys() {
		p.declareLegacyApplicationVariable(name, containerName, key, variables.Get(key))
	}
	if domains := decodeDomains(a.ComposeDomains); domains.Len() > 0 {
		if list := serviceDomains(domains, name); php.Truthy(phpvalue.OrEmpty(list)) {
			labels = p.addLegacyRoutes(labels, name, service, domains, strings.Split(*list, ","), options)
		}
	}
	labels = labels.Merge(p.managedLabels(metricsName(name, p), p.Name, nil))
	if p.Server.LogDrain != nil && a.Settings.LogDrain {
		service.Set("logging", p.Server.LogDrain.Clone())
	}
	p.legacySection(service, labels, containerName, variables)
	return service
}

// legacyApplicationVolume gives the volume in the short syntax. Version 1 keeps
// the name of a volume, and version 2 puts the UUID before it.
func (p *parser) legacyApplicationVolume(volume any, top *topLevel, declared *php.Array) any {
	switch volume := volume.(type) {
	case string:
		short := p.legacyShortVolume(volume, top, declared)
		if p.ParsingVersion == "2" {
			p.record(FilesRead, nil)
		}
		return short
	case *php.Array:
		volume = volume.Clone()
		p.legacyLongVolume(volume, top, declared)
		return volume.Get("source")
	case nil:
		failAs("Error", "Call to a member function value() on null")
	}
	failAs("Error", "Call to a member function value() on "+kindOf(volume))
	return nil
}

func (p *parser) legacyShortVolume(volume string, top *topLevel, declared *php.Array) string {
	isAbsolute := strings.HasPrefix(volume, "/")
	if !isAbsolute && !strings.Contains(volume, ":") {
		return volume
	}
	parsed := parseVolume(volume)
	source := parsed.source
	switch {
	case isAbsolute:
		source = previewName(source, p.pullRequest)
	case hasAnyPrefix(source, ".", "~") || strings.HasPrefix(source, "$") && strings.Contains(source, "/"):
		if strings.HasPrefix(source, "$") {
			source = localPath(source, p.directory())
		}
		for _, prefix := range []string{".", "~"} {
			if strings.HasPrefix(source, prefix) {
				source = strings.Replace(source, prefix, p.directory(), 1)
			}
		}
		source = previewName(source, p.pullRequest)
	default:
		p.warnLegacyVolume(declared, source)
		source = p.legacyVolumeName(source, p.pullRequest)
		p.declareLegacyVolume(top, source, false)
		if p.ParsingVersion == "1" && p.pullRequest == 0 {
			return volume // for example "a:/a", where the "a" is read as a drive letter
		}
	}
	return parsedVolume{source, parsed.target, parsed.mode}.String()
}

func (p *parser) legacyLongVolume(volume *php.Array, top *topLevel, declared *php.Array) {
	if source, ok := volume.Get("source").(string); ok {
		checkBindSource(source)
	}
	if target, ok := volume.Get("target").(string); ok {
		checkShellSafe(target, "volume target")
	}
	if !php.Truthy(volume.Get("source")) || !php.Truthy(volume.Get("target")) {
		return
	}
	source, target, isSecond := text(volume.Get("source")), text(volume.Get("target")), p.ParsingVersion == "2"
	if hasAnyPrefix(source, ".", "~") || isSecond && strings.HasPrefix(source, "/") {
		// PHP replaces the first dot and the first tilde anywhere in the path.
		source = strings.Replace(source, ".", p.directory(), 1)
		source = strings.Replace(source, "~", p.directory(), 1)
		if !isSecond {
			source = previewName(source, p.pullRequest)
		}
	} else {
		p.warnLegacyVolume(declared, source)
		source = p.legacyVolumeName(source, p.pullRequest)
		if !strings.HasPrefix(source, "/") {
			p.declareLegacyVolume(top, source, true)
		}
	}
	short := source + ":" + target
	if php.Truthy(volume.Get("read_only")) {
		short += ":ro"
	}
	volume.Set("source", short)
}

// legacyVolumeName is legacyApplicationComposeVolumeName().
func (p *parser) legacyVolumeName(source string, pullRequest int) string {
	name := previewName(source, pullRequest)
	if p.ParsingVersion == "2" {
		return p.UUID + "-" + name
	}
	return name
}

func (p *parser) declareLegacyVolume(top *topLevel, name string, setsName bool) {
	if !top.volumes.Has(name) {
		top.volumes.Set(name, php.Map("name", name))
		return
	}
	declaration := top.volumes.Get(name)
	if get(declaration, "driver_opts", "type") == "cifs" || !isNull(declaration, "name") {
		return
	}
	if strings.Contains(name, ".") { // PHP reads a dot in the name as a path.
		failAs("ErrorException", `Indirect modification of overloaded element of Illuminate\Support\Collection has no effect`)
	}
	if setsName {
		array, ok := declaration.(*php.Array)
		if !ok {
			array = php.NewArray()
		}
		array = array.Clone()
		array.Set("name", name)
		top.volumes.Set(name, array)
	}
}

// warnLegacyVolume is warnLegacyApplicationComposeExternalVolume().
func (p *parser) warnLegacyVolume(declared *php.Array, source string) {
	declaration := declared.Get(source)
	kept := p.legacyVolumeName(source, 0)
	if p.pullRequest != 0 || !isExternalVolume(declaration) || kept == source {
		return
	}
	name := get(declaration, "name")
	if name == nil {
		name = get(declaration, "external", "name")
	}
	external := "external"
	if volume, ok := name.(string); ok && volume != source && dockerName.MatchString(volume) {
		external = "external (Docker volume '" + volume + "')"
	}
	p.warn("Volume '" + source + "' is declared as " + external + ", but this application uses an old Compose parser, so Coolify uses '" + kept +
		"'. To use the external volume, copy your data into it, then clone this application or create it again.")
}

func (p *parser) declareLegacyApplicationVariable(service, containerName string, entry, assigned any) {
	key, value := legacyVariable(entry, assigned)
	if strings.HasPrefix(key, "SERVICE_FQDN") || value == nil || !strings.HasPrefix(*value, "$") {
		return
	}
	name := variableName(*value)
	if !strings.HasPrefix(name, "SERVICE_") {
		name, fallback := legacyDefault(name)
		p.firstOrAdd(name, newVariable{value: fallback})
		return
	}
	command, owner, port, ok := legacyMagic(name)
	if !ok {
		return
	}
	var generated *string
	switch {
	case command == "FQDN" || command == "URL":
		prefix := owner + "-" + p.UUID
		if owner == service {
			prefix = containerName
		}
		generated = ptr(p.legacyHost(prefix, port))
	case slices.Contains(tokenCommands, command):
		failAs("Error", "Call to a member function environment_variables() on null")
	default:
		generated = p.secret(name, command, false)
	}
	// A preview variable with the name also counts.
	if p.variable(name, false) == nil && p.variable(name, true) == nil {
		p.addVariable(name, false, newVariable{value: generated})
	}
}

// addLegacyRoutes adds the proxy labels. Each domain gets a new router name in every parse.
func (p *parser) addLegacyRoutes(labels *php.Array, name string, service, configured *php.Array, domains []string, options ApplicationParse) *php.Array {
	a := p.application
	noindex, overrides := a.NoindexDomains, a.DomainPortOverrides
	if p.pullRequest != 0 {
		preview := a.preview(options.PreviewID, p.pullRequest)
		if preview == nil {
			failAs("RuntimeException", "Preview not found.")
		}
		domains = p.legacyPreviewDomains(preview, name, domains)
		noindex, overrides = domains, preview.DomainPortOverrides
	}
	redirect, _ := get(configured, name, "redirect").(string)
	route := proxyRoute{
		uuid: p.UUID, image: getText(service, "image"), domains: domains, noindex: noindex, portOverrides: overrides, port: firstPort(service),
		forceHTTPS: a.Settings.ForceHTTPS, permanentRedirect: a.Settings.PermanentRedirect, gzip: a.Settings.Gzip, stripPrefix: a.Settings.StripPrefix,
		redirect: redirect, certificateResolver: p.Server.resolver(a.Settings.CertificateResolver),
		analytics: p.Server.TrafficAnalytics, logAppend: p.Server.CaddyLogAppend,
	}
	caddy := route
	caddy.service = name
	if a.BuildPack == "dockercompose" {
		route.routerID = func(index int) string {
			return p.Generator.PublicID("router:" + name + ":" + strconv.Itoa(index))
		}
	}
	return p.mergeProxyLabels(labels, route, caddy)
}

// legacyPreviewDomains are the domains of a service in the preview. A preview without Compose domains gets generated ones.
func (p *parser) legacyPreviewDomains(preview *Preview, name string, domains []string) []string {
	if own := decodeDomains(preview.ComposeDomains); own.Len() > 0 {
		var list []string
		for domain := range strings.SplitSeq(phpvalue.OrEmpty(serviceDomains(own, name)), ",") {
			if domain = phpvalue.StrTrim(domain); php.Truthy(domain) {
				list = append(list, domain)
			}
		}
		return list
	}
	ports := php.NewArray()
	if preview.DomainPortOverrides != nil {
		ports = preview.DomainPortOverrides.Clone()
	}
	var generated []string
	for _, domain := range domains {
		url, port := p.application.previewDomain(preview, domain)
		generated = append(generated, url)
		if port != nil {
			ports.Set(url, *port)
		}
	}
	fqdn := strings.Join(generated, ",")
	if sameText(preview.FQDN, &fqdn) {
		preview.DomainPortOverrides = ports
	} else {
		preview.FQDN, preview.DomainPortOverrides = normalizePorts(&fqdn, ports)
	}
	return generated
}
