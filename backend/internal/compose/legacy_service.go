package compose

import (
	"slices"
	"strconv"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// parseLegacyService is the branch of parseDockerComposeFile() for a service.
// The caller writes the files of the service on the server afterwards.
func (p *parser) parseLegacyService() *php.Array {
	if !php.Truthy(p.ComposeRaw) {
		return php.NewArray()
	}
	p.Warnings = nil
	p.comments = environmentComments(p.ComposeRaw)
	raw := p.ComposeRaw // updateCompose() can change the saved text during the parse.
	source, err := ParseDocument(raw)
	if err != nil {
		failAs("RuntimeException", err.Error())
	}
	top := readTopLevel(source)
	top.volumes = dropNullVolumes(top.volumes)
	services := collect(get(source, "services"))
	hosts := make(map[string]string)
	for _, key := range services.Keys() {
		top.services.Set(key, p.buildLegacyService(php.String(key), services.Get(key), top, hosts))
	}
	for _, key := range top.services.Keys() {
		p.fillLegacyEnvironment(php.String(key), top.services.Array(key))
	}
	document := top.legacyDocument()
	p.finish(document, raw, []string{"content"})
	return document
}

// legacyPart finds the row of a Compose service. Only a converted part keeps its type when the image has another one.
func (p *parser) legacyPart(name, image string, section any) *Part {
	for _, part := range p.service.allParts() {
		if part.Name == name && part.IsMigrated {
			return part
		}
	}
	checkServiceSection(section)
	kind := isDatabase(image, section)
	if part := p.service.part(name, kind); part != nil {
		return part
	}
	return p.addPart(name, kind)
}

func (p *parser) buildLegacyService(name string, section any, top *topLevel, hosts map[string]string) *php.Array {
	mode, _ := get(section, "network_mode").(string)
	labels := legacyLabels(section)
	containerName := name + "-" + p.UUID
	image := getText(section, "image")
	part := p.legacyPart(name, image, section)
	p.saveImage(part, image)
	service, ok := section.(*php.Array)
	if !ok {
		service = php.NewArray()
	}
	service = service.Clone()

	declareLegacyNetworks(top, service.Get("networks"))
	part.Ports = ptr(publishedPorts(collect(service.Get("ports"))))
	if mode != "host" && !hasAnyPrefix(mode, "service:", "container:") {
		declareLegacyNetwork(top, p.UUID)
		service.Set("networks", legacyNetworks(service.Get("networks"), p.UUID))
	}
	if volumes := collect(service.Get("volumes")); volumes.Len() > 0 {
		for _, index := range volumes.Keys() {
			volumes.Set(index, p.mountLegacyVolume(part, top, volumes.Get(index)))
		}
		service.Set("volumes", volumes)
	}

	environment := php.NewArray()
	variables := collect(service.Get("environment"))
	for _, key := range variables.Keys() {
		switch value := variables.Get(key).(type) {
		case *php.Array:
			if php.IsNumeric(key) {
				name, assigned := legacyVariable(key, value)
				environment.Set(key, name+"="+phpvalue.OrEmpty(assigned))
				continue
			}
			environment.Set(key, value)
		default:
			if !php.IsNumeric(key) || php.IsString(value) {
				environment.Set(key, value)
			}
		}
	}
	for _, key := range environment.Keys() {
		p.declareLegacyVariable(part, environment, key, hosts)
	}

	var domains []string
	if endpoints := imageEndpoints(part.Image); !part.IsDatabase && len(endpoints) > 0 {
		domains = p.endpointURLs(part, endpoints)
	} else {
		domains = slices.DeleteFunc(part.domains(), func(domain string) bool { return !php.Truthy(domain) })
	}
	labels = labels.Merge(p.managedLabels(containerName, part.Name, part))
	if !part.IsDatabase && len(domains) > 0 {
		route := proxyRoute{
			uuid: p.UUID, service: name, image: getText(service, "image"), domains: domains, noindex: part.NoindexDomains,
			portOverrides: part.DomainPortOverrides, port: p.partPort(part),
			forceHTTPS: part.ForceHTTPS, permanentRedirect: part.PermanentRedirect, gzip: part.Gzip, stripPrefix: part.StripPrefix,
			redirect: phpvalue.OrEmpty(part.Redirect), certificateResolver: p.Server.resolver(part.CertificateResolver),
			analytics: p.Server.TrafficAnalytics, logAppend: p.Server.CaddyLogAppend,
		}
		labels = p.mergeProxyLabels(labels, route, route)
	}
	if p.Server.LogDrain != nil && part.LogDrain {
		service.Set("logging", p.Server.LogDrain.Clone())
	}
	if service.Get("restart") == "no" || php.Truthy(service.Get("exclude_from_hc")) {
		part.ExcludeFromStatus = true
	}
	p.legacySection(service, labels, containerName, environment)
	if failure := try(func() { p.updateCompose(part) }); failure != nil && failure.Class != "UniqueConstraintViolationException" {
		failAs("Exception", failure.Message)
	}
	return service
}

// mountLegacyVolume saves the storage of a volume. The storages belong to their
// mount path, so a changed source moves the row.
func (p *parser) mountLegacyVolume(part *Part, top *topLevel, volume any) any {
	var kind, source, target, mode string
	var content *string
	isDirectory := false
	long, isLong := volume.(*php.Array)
	if isLong {
		long = long.Clone()
		volume = long
	}
	switch written := volume.(type) {
	case string:
		parsed := parseVolume(written)
		kind, source, target, mode = "volume", parsed.source, parsed.target, parsed.mode
		name, hasName := p.savedVolumeName(source)
		if isLocalPath(source) && (!hasName || part.volume(name) == nil) {
			kind, isDirectory = "bind", true
		}
	case *php.Array:
		kind, source, target = getText(long, "type"), getText(long, "source"), getText(long, "target")
		if source != "" {
			checkBindSource(source)
		}
		checkShellSafe(target, "volume target")
		if value := long.Get("content"); value != nil {
			content = ptr(text(value))
		}
		isDirectory = php.Truthy(long.Get("isDirectory")) || php.Truthy(long.Get("is_directory"))
		checkContentSource(long)
		if saved := part.fileAt(target); saved != nil && php.Truthy(phpvalue.OrEmpty(saved.Content)) {
			content = saved.Content
		}
	default:
		failAs("Error", "Call to a member function value() on null")
	}
	switch kind {
	case "bind":
		if source == "/var/run/docker.sock" || source == "/tmp" || source == "/tmp/" {
			return volume
		}
		file := part.fileAt(target)
		if file == nil {
			file = &File{FsPath: source, MountPath: target, PreviewSuffix: true}
			part.Files = append(part.Files, file)
			file.Pending = p.hasBindFor(mountOwner{service: part.Name}, target)
			p.record(Created, file)
		}
		file.FsPath, file.Content, file.IsDirectory, file.Touched = source, content, isDirectory, true
	case "volume":
		name := p.UUID + "_" + php.Slug(source)
		declaration := top.volumes.Get(source)
		if p.usesExternalVolume(&part.Storages, top.volumes, source, name) || get(declaration, "driver_opts", "type") == "cifs" {
			return volume
		}
		saved := p.saveLegacyVolume(&part.Storages, name, target)
		top.volumes.Set(name, renamedVolume(declaration, name, saved.IgnoreDriverOptions, false))
		if isLong {
			long.Set("source", name)
		} else {
			volume = parsedVolume{name, target, mode}.String()
		}
	}
	p.record(FilesRead, part)
	return volume
}

func (s *Storages) fileAt(mountPath string) *File {
	for _, file := range s.Files {
		if file.MountPath == mountPath {
			return file
		}
	}
	return nil
}

func (p *parser) saveLegacyVolume(owner *Storages, name, mountPath string) *Volume {
	i := slices.IndexFunc(owner.Volumes, func(volume *Volume) bool { return volume.MountPath == mountPath })
	if other := owner.volume(name); other != nil && (i < 0 || owner.Volumes[i] != other) {
		failAs("UniqueConstraintViolationException", "The volume "+name+" already has another mount path.")
	}
	if i < 0 {
		return p.saveVolume(owner, name, mountPath)
	}
	owner.Volumes[i].Name = name
	return owner.Volumes[i]
}

func (p *parser) declareLegacyVariable(part *Part, environment *php.Array, entry any, hosts map[string]string) {
	key, value := legacyVariable(entry, environment.Get(entry))
	if strings.HasPrefix(key, "SERVICE_FQDN") {
		p.declareLegacyDomain(part, key, value, hosts)
		return
	}
	if value == nil || !strings.HasPrefix(*value, "$") {
		return
	}
	comment := p.comment(key)
	name := variableName(*value)
	if !strings.HasPrefix(name, "SERVICE_") {
		name, fallback := legacyDefault(name)
		if stored := p.variable(name, false); stored != nil {
			fallback = stored.Value
		}
		p.setVariable(name, newVariable{value: fallback, comment: comment})
		return
	}
	command, service, port, ok := legacyMagic(name)
	if !ok {
		return
	}
	isStored := p.variable(name, false) != nil
	if command != "FQDN" && command != "URL" {
		if generated := p.secret(name, command, false); !isStored {
			p.addVariable(name, false, newVariable{value: generated, comment: comment})
		}
		return
	}
	if !isStored {
		host := p.legacyHost(service+"-"+p.UUID, port)
		p.addVariable(name, false, newVariable{value: &host, comment: comment})
		if !part.IsDatabase && command == "FQDN" && part.FQDN == nil {
			p.saveDomain(part, &host)
		}
	}
	if !part.IsDatabase && command == "FQDN" && p.Server.ProxyType == "CADDY" && p.needsLegacyPort(part, name) {
		if stored := p.variable(name, false); stored != nil {
			p.routeLegacyPort(part, stored.Value)
		}
	}
}

// declareLegacyDomain handles "SERVICE_FQDN_WEB_3000=/path" in the environment of the service.
func (p *parser) declareLegacyDomain(part *Part, key string, value *string, hosts map[string]string) {
	if part.FQDN == nil {
		host := p.Server.generateHost(phpvalue.ASCIILower(beforeLast(after(key, "SERVICE_FQDN_"), "_")) + "-" + p.UUID)
		underscores := strings.Count(key, "_")
		if last := afterLast(key, "_"); underscores == 3 || php.IsNumeric(last) {
			host += ":" + last
		}
		if underscores >= 2 {
			if generated, ok := hosts[key]; ok {
				host = generated
			} else {
				hosts[key] = host
			}
			host += phpvalue.OrEmpty(value)
		}
		if !part.IsDatabase {
			p.saveDomain(part, &host)
		}
		p.firstOrAdd(key, newVariable{value: &host, comment: p.comment(key)})
	}
	if p.needsLegacyPort(part, key) && p.variable(key, false) != nil {
		p.routeLegacyPort(part, part.FQDN)
	}
}

// needsLegacyPort tells whether the only domain of the part must have the port of the template.
func (p *parser) needsLegacyPort(part *Part, key string) bool {
	port := p.templatePort()
	return port != nil && *port != 0 && !strings.HasSuffix(key, "_"+strconv.Itoa(*port)) && !strings.Contains(phpvalue.OrEmpty(part.FQDN), ",")
}

func (p *parser) routeLegacyPort(part *Part, domain *string) {
	if domain == nil {
		failAs("TypeError", `Spatie\Url\Url::fromString(): Argument #1 ($url) must be of type string, null given`)
	}
	url, port := parseURL(*domain), p.templatePort()
	if url.Port == nil || *url.Port != *port {
		url.Port = port
		p.saveDomain(part, ptr(url.String()))
	}
}

// fillLegacyEnvironment writes the environment as a mapping, with the stored value of each variable.
func (p *parser) fillLegacyEnvironment(name string, service *php.Array) {
	environment, written := php.NewArray(), service.Array("environment")
	for _, key := range written.Keys() {
		value := written.Get(key)
		if php.IsNumeric(key) {
			name, assigned := legacyVariable(key, value)
			environment.Set(name, phpvalue.Nullable(assigned))
			continue
		}
		environment.Set(key, value)
	}
	environment.Set("COOLIFY_RESOURCE_UUID", p.UUID)
	environment.Set("COOLIFY_CONTAINER_NAME", name+"-"+p.UUID)
	if p.IncludeDefaults {
		for _, variable := range p.defaultVariables() {
			if !environment.Has(variable[0]) {
				environment.Set(variable[0], escapeDollar(variable[1]))
			}
		}
	}
	for _, key := range environment.Keys() {
		if strings.HasPrefix(text(environment.Get(key)), "$") {
			continue
		}
		if variable := p.variable(php.String(key), false); variable != nil {
			environment.Set(key, phpvalue.Nullable(variable.Value))
		}
	}
	service.Set("environment", environment)
}
