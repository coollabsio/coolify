package compose

import (
	"html"
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

func (s *Service) applications() []*Part { return s.parts(false) }

func (s *Service) parts(databases bool) []*Part {
	var parts []*Part
	for _, part := range s.Parts {
		if part.IsDatabase == databases {
			parts = append(parts, part)
		}
	}
	return parts
}

func (s *Service) allParts() []*Part { return append(s.parts(false), s.parts(true)...) }

func (s *Service) part(name string, database bool) *Part {
	for _, part := range s.Parts {
		if part.IsDatabase == database && part.Name == name {
			return part
		}
	}
	return nil
}

// resolvePart finds the row of a Compose service, or adds one.
func (p *parser) resolvePart(name string, isDatabaseImage bool) *Part {
	for _, part := range p.service.allParts() {
		if part.Name == name && part.IsMigrated {
			return part
		}
	}
	application, database := p.service.part(name, false), p.service.part(name, true)
	candidates := []*Part{application, database}
	if isDatabaseImage {
		candidates = []*Part{database, application}
	}
	for _, part := range candidates {
		if part != nil {
			return part
		}
	}
	return p.addPart(name, isDatabaseImage)
}

func (p *parser) addPart(name string, isDatabase bool) *Part {
	part := &Part{UUID: p.Generator.PublicID(name), Name: name, IsDatabase: isDatabase, ForceHTTPS: true, Gzip: true, StripPrefix: true}
	if !isDatabase {
		part.Redirect = ptr("both")
	}
	p.service.Parts = append(p.service.Parts, part)
	p.record(Created, part)
	return part
}

// saveImage runs the model events for each parse: PHP compares the sanitized
// image with the text of the Compose file, so the row is always saved.
func (p *parser) saveImage(part *Part, image string) {
	p.savingPart, p.storedImage = part, part.Image
	part.Image, part.Touched = &image, true
	p.normalizeEndpoints(part)
	p.savingPart, p.storedImage = nil, nil
}

// saveDomain sets the fqdn of a part with the model events.
func (p *parser) saveDomain(part *Part, fqdn *string) {
	old := part.FQDN
	part.FQDN = fqdn
	if !sameText(old, fqdn) {
		part.FQDN, part.DomainPortOverrides = normalizePorts(fqdn, part.DomainPortOverrides)
		part.NoindexDomains = keepNoindex(part.NoindexDomains, domainList(part.FQDN))
		if !blank(part.FQDN) {
			part.IsDomainRemoved = false
		} else if !blank(old) {
			part.IsDomainRemoved = true
		}
	}
	p.normalizeEndpoints(part)
}

// markRemovedParts is markServicePartsRemovedFromCompose().
func (s *Service) markRemovedParts(used []*Part) {
	if len(used) == 0 {
		return
	}
	for _, part := range s.Parts {
		part.IsRemoved = !slices.Contains(used, part)
	}
}

var imageTag = regexp.MustCompile(`:[^/:]+\n?$`)

// moveRenamedDomains moves the domains when exactly one application with the
// same image was added and removed, because then the user renamed it.
func (p *parser) moveRenamedDomains(before, activeBefore []*Part) {
	var images []string
	added, removed := make(map[string][]*Part), make(map[string][]*Part)
	for _, part := range p.service.applications() {
		image := imageTag.ReplaceAllString(phpvalue.OrEmpty(sanitized(part.Image)), "")
		if !slices.Contains(before, part) {
			added[image] = append(added[image], part)
			images = append(images, image)
		}
		if part.IsRemoved && slices.Contains(activeBefore, part) {
			removed[image] = append(removed[image], part)
		}
	}
	for _, image := range unique(images) {
		if len(added[image]) != 1 || len(removed[image]) != 1 || blank(removed[image][0].FQDN) {
			continue
		}
		from, to := removed[image][0], added[image][0]
		to.DomainPortOverrides, to.DomainEndpoints = from.DomainPortOverrides, from.DomainEndpoints
		to.NoindexDomains, to.DomainDNSStatuses = from.NoindexDomains, from.DomainDNSStatuses
		to.Redirect, to.CertificateResolver = from.Redirect, from.CertificateResolver
		to.ForceHTTPS, to.PermanentRedirect = from.ForceHTTPS, from.PermanentRedirect
		p.saveDomain(to, from.FQDN)
		from.DomainPortOverrides, from.DomainEndpoints, from.NoindexDomains, from.DomainDNSStatuses = nil, nil, nil, nil
		p.saveDomain(from, nil)
		p.service.MovedDomains = append(p.service.MovedDomains, MovedDomains{From: from, To: to})
	}
}

var (
	htmlTag           = regexp.MustCompile(`(?s)<[^\s>][^>]*(?:>|$)`)
	controlCharacters = regexp.MustCompile(`[\x00-\x1F\x7F]`)
)

// sanitized is the image accessor: sanitize_string() of the stored value.
func sanitized(value *string) *string {
	if value == nil || !strings.ContainsAny(*value, "<>&\"'\n\t ") {
		return value
	}
	clean := html.EscapeString(htmlTag.ReplaceAllString(*value, ""))
	clean = strings.NewReplacer("&#34;", "&quot;", "&#39;", "&apos;").Replace(clean)
	return ptr(phpvalue.Trim(controlCharacters.ReplaceAllString(clean, "")))
}

// findPartForVariable is findServiceApplicationForEnvName().
func (p *parser) findPartForVariable(name string) *Part {
	var names []string
	for _, part := range p.service.applications() {
		names = append(names, part.Name)
	}
	found, ok := findServiceName(name, names)
	if !ok {
		if found, ok = findServiceName(strings.ReplaceAll(name, "_", "-"), names); !ok {
			return nil
		}
	}
	return p.service.part(found, false)
}

// isCopiedDeclaration is isCopiedServiceUrlDeclaration(): another service
// declares the URL of the owner with the same value to read it.
func (p *parser) isCopiedDeclaration(services *php.Array, current *Part, key string) bool {
	owner := p.findPartForVariable(parseServiceVariable(key).service)
	if owner == nil || owner.Name == current.Name {
		return false
	}
	declarations := environmentOf(services.Get(current.Name))
	if !declarations.Has(key) {
		return false
	}
	ofOwner := environmentOf(services.Get(owner.Name))
	twin := "SERVICE_URL_" + strings.TrimPrefix(key, "SERVICE_FQDN_")
	if name, ok := strings.CutPrefix(key, "SERVICE_URL_"); ok {
		twin = "SERVICE_FQDN_" + name
	}
	value := text(declarations.Get(key))
	return slices.ContainsFunc([]string{key, twin}, func(ownerKey string) bool {
		return ofOwner.Has(ownerKey) && text(ofOwner.Get(ownerKey)) == value
	})
}

// partPort is ServiceApplication::getRequiredPort(): the port in a
// SERVICE_URL_ variable, then the first published port, then the template port.
func (p *parser) partPort(part *Part) (port *int) {
	if p.ComposeRaw == "" {
		return p.templatePort()
	}
	document, err := ParseDocument(p.ComposeRaw)
	if err != nil {
		return nil
	}
	service := get(document, "services", part.Name)
	if !php.Truthy(service) {
		return p.templatePort()
	}
	if try(func() { port = p.declaredPort(part, service) }) != nil {
		return nil
	}
	return port
}

func (p *parser) templatePort() *int {
	if blank(&p.service.Type) {
		return nil
	}
	return p.service.TemplatePort
}

func (p *parser) declaredPort(part *Part, service any) *int {
	environment, declared := lookup(service, "environment")
	if declared && !php.IsArray(environment) {
		return nil // PHP fails to loop over the value
	}
	keys := serviceURLKeys(environment)
	for _, key := range keys {
		if port := parseServiceVariable(key).port; php.Truthy(port) {
			return ptr(php.Int(port))
		}
	}
	if port := firstPort(service); port != nil {
		return port
	}
	if len(keys) == 0 {
		return nil
	}
	if blank(&p.service.Type) {
		if port := p.savedRoutingPort(part, service); port != nil {
			return port
		}
	}
	return p.templatePort()
}

// serviceURLKeys returns the SERVICE_URL_ and SERVICE_FQDN_ names of an environment section.
func serviceURLKeys(environment any) []string {
	section, ok := environment.(*php.Array)
	if !ok {
		return nil
	}
	var keys []string
	for _, key := range section.Keys() {
		name, isName := key.(string)
		if item, isItem := section.Get(key).(string); !isName && isItem {
			name = phpvalue.StrTrim(before(item, "="))
		}
		if isServiceURLKey(name) {
			keys = append(keys, name)
		}
	}
	return keys
}

// firstPort is firstDockerComposeServicePort().
func firstPort(service any) *int {
	for _, definition := range collect(get(service, "expose")).Merge(collect(get(service, "ports"))).Values() {
		var port any
		protocol := any("tcp")
		if section, ok := definition.(*php.Array); ok {
			port = section.Get("target")
			if section.Has("protocol") {
				protocol = section.Get("protocol")
			}
		} else {
			published := text(definition)
			if strings.Contains(published, "/") {
				protocol = afterLast(published, "/")
			}
			port = afterLast(before(published, "/"), ":")
		}
		if number := php.Int(port); protocol == "tcp" && php.IsNumeric(port) && number >= 1 && number <= 65535 {
			return &number
		}
	}
	return nil
}

var (
	traefikPortLabel = regexp.MustCompile(`^traefik\.http\.services\.[^.]+\.loadbalancer\.server\.port\n?$`)
	caddyProxyLabel  = regexp.MustCompile(`^caddy(?:_\d+)?\..*reverse_proxy\n?$`)
	caddyUpstream    = regexp.MustCompile(`^\{\{upstreams ([0-9]+)\}\}\n?$`)
)

// savedRoutingPort is getSavedLegacyRoutingPort(): the port in the labels of the last parse, for the same image.
func (p *parser) savedRoutingPort(part *Part, service any) *int {
	saved := get(mustParse(phpvalue.OrEmpty(p.Compose)), "services", part.Name)
	image, ok := get(service, "image").(string)
	labels, isSection := get(saved, "labels").(*php.Array)
	if !ok || image == "" || get(saved, "image") != image || !isSection {
		return nil
	}
	var found *int
	for _, key := range labels.Keys() {
		value := labels.Get(key)
		if php.IsInt(key) {
			label, ok := value.(string)
			if !ok {
				return nil
			}
			name, assigned, hasValue := strings.Cut(label, "=")
			key, value = name, nil
			if hasValue {
				value = assigned
			}
		}
		switch {
		case traefikPortLabel.MatchString(key.(string)):
		case caddyProxyLabel.MatchString(key.(string)):
			upstream, _ := value.(string)
			match := caddyUpstream.FindStringSubmatch(upstream)
			if match == nil {
				return nil
			}
			value = match[1]
		default:
			continue
		}
		port := php.Int(value)
		if (!php.IsString(value) && !php.IsInt(value)) || !phpvalue.IsDigits(php.String(value)) || port < 1 || port > 65535 ||
			(found != nil && *found != port) {
			return nil
		}
		found = &port
	}
	return found
}
