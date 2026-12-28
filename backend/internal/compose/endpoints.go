package compose

import (
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// endpoint is one published port of a service part, for example the console of MinIO.
type endpoint struct {
	key, variable string
	port          int
	prefix        string
	forceHTTPS    bool
	path          string
}

var (
	minioEndpoints = []endpoint{
		{"console", "MINIO_BROWSER_REDIRECT_URL", 9001, "console-", true, ""},
		{"s3", "MINIO_SERVER_URL", 9000, "minio-", true, ""},
	}
	logtoEndpoints = []endpoint{
		{"app", "LOGTO_ENDPOINT", 3001, "logto-", false, ""},
		{"admin", "LOGTO_ADMIN_ENDPOINT", 3002, "logto-admin-", false, ""},
	}
	garageEndpoints = []endpoint{
		{"s3", "GARAGE_S3_API_URL", 3900, "s3-", true, ""},
		{"web", "GARAGE_WEB_URL", 3902, "web-", true, ""},
		{"admin", "GARAGE_ADMIN_URL", 3903, "admin-", true, ""},
	}
	endpointImages = map[string][]endpoint{
		"quay.io/minio/minio":      minioEndpoints,
		"minio/minio":              minioEndpoints,
		"ghcr.io/coollabsio/minio": minioEndpoints,
		"coollabsio/minio":         minioEndpoints,
		"pgsty/silo":               minioEndpoints,
		"docker.io/pgsty/silo":     minioEndpoints,
		"svhd/logto":               logtoEndpoints,
		"dxflrs/garage":            garageEndpoints,
	}
)

func isEndpointVariable(key string) bool {
	return slices.ContainsFunc(slices.Concat(minioEndpoints, logtoEndpoints, garageEndpoints),
		func(e endpoint) bool { return e.variable == key })
}

func imageEndpoints(image *string) []endpoint {
	return endpointImages[before(phpvalue.OrEmpty(sanitized(image)), ":")]
}

func findEndpoint(endpoints []endpoint, match func(endpoint) bool) *endpoint {
	if i := slices.IndexFunc(endpoints, match); i >= 0 {
		return &endpoints[i]
	}
	return nil
}

func endpointByKey(endpoints []endpoint, key any) *endpoint {
	return findEndpoint(endpoints, func(e endpoint) bool { return e.key == key })
}

// endpoints is serviceEndpoints() of a service application.
func (p *parser) endpoints(part *Part) []endpoint {
	if p.IsLegacy() {
		return nil // The legacy parser routes the URL variables itself.
	}
	endpoints := imageEndpoints(part.Image)
	if len(endpoints) == 0 {
		return p.composeEndpoints(part)
	}
	for _, e := range endpoints {
		if p.variable(e.variable, false) == nil {
			return nil
		}
	}
	for _, other := range p.service.applications() {
		image := other.Image
		if other == p.savingPart {
			image = p.storedImage
		}
		if candidates := imageEndpoints(image); !other.IsRemoved && len(candidates) > 0 && candidates[0].variable == endpoints[0].variable {
			if other == part {
				return endpoints
			}
			return nil
		}
	}
	return nil
}

// composeEndpoints is ServiceEndpoints::fromCompose(): a service that declares
// URLs for two or more ports has one endpoint for each port.
func (p *parser) composeEndpoints(part *Part) []endpoint {
	if p.ComposeRaw == "" {
		return nil
	}
	services := collect(get(mustParse(p.ComposeRaw), "services"))
	if !services.Has(part.Name) {
		return nil
	}
	type declaration struct {
		key, name, path string
		ports           []int
	}
	var declarations []*declaration
	environment := environmentOf(services.Get(part.Name))
	for _, key := range environment.StringKeys() {
		if !isServiceURLKey(key) || p.isCopiedDeclaration(services, part, key) {
			continue
		}
		parsed := parseServiceVariable(key)
		i := slices.IndexFunc(declarations, func(d *declaration) bool { return d.key == parsed.service })
		if i < 0 {
			i = len(declarations)
			declarations = append(declarations, &declaration{key: parsed.service, name: serviceNameInKey(key)})
		}
		if parsed.port != "" {
			declarations[i].ports = append(declarations[i].ports, php.Int(parsed.port))
		}
		if value := text(environment.Get(key)); strings.HasPrefix(value, "/") && value != "/" {
			declarations[i].path = value
		}
	}
	var endpoints []endpoint
	for _, d := range declarations {
		slices.Sort(d.ports)
		if len(slices.Compact(d.ports)) != 1 {
			return nil
		}
		endpoints = append(endpoints, endpoint{
			key: d.key, variable: "SERVICE_URL_" + d.name, port: d.ports[0],
			prefix: strings.ReplaceAll(d.key, "_", "-") + "-", path: d.path,
		})
	}
	if len(endpoints) < 2 {
		return nil
	}
	return endpoints
}

func (part *Part) domains() []string {
	if part.FQDN == nil {
		return nil
	}
	return strings.Split(*part.FQDN, ",")
}

// domainOf returns the domain that routes to the endpoint.
func (part *Part) domainOf(endpointKey string) (string, bool) {
	for _, domain := range part.DomainEndpoints.StringKeys() {
		if part.DomainEndpoints.Get(domain) == endpointKey {
			return domain, true
		}
	}
	return "", false
}

// endpointURL is the domain of the endpoint that declares SERVICE_URL_<name>.
func (p *parser) endpointURL(part *Part, name string) (string, bool) {
	if part.DomainEndpoints == nil {
		return "", false
	}
	found := findEndpoint(p.endpoints(part), func(e endpoint) bool {
		return phpvalue.ASCIILower(e.variable) == phpvalue.ASCIILower("SERVICE_URL_"+name)
	})
	if found == nil {
		return "", false
	}
	return part.domainOf(found.key)
}

// importEndpoints assigns domains to endpoints. An upgrade keeps empty endpoints empty.
func (p *parser) importEndpoints(part *Part, generateMissing bool) {
	if part.DomainEndpoints != nil {
		return
	}
	endpoints := p.endpoints(part)
	if len(endpoints) == 0 {
		return
	}
	if len(imageEndpoints(part.Image)) == 0 {
		p.importComposeEndpoints(part, endpoints, generateMissing)
		return
	}
	domains := php.NewArray()
	for _, e := range endpoints {
		variable := p.variable(e.variable, false)
		if variable == nil {
			continue
		}
		var domain string
		if blank(variable.Value) {
			if !generateMissing {
				continue
			}
			domain = p.Server.generateURL(e.prefix+part.UUID, e.forceHTTPS)
			p.updateValue(variable, &domain)
		} else {
			domain = withoutPort(phpvalue.Trim(*variable.Value))
		}
		if !domains.Has(domain) {
			domains.Set(domain, e.key)
		}
	}
	p.saveEndpoints(part, domains)
}

func (p *parser) importComposeEndpoints(part *Part, endpoints []endpoint, generateMissing bool) {
	byPort := func(port int) *endpoint {
		return findEndpoint(endpoints, func(e endpoint) bool { return e.port == port })
	}
	primary := &endpoints[0]
	if port := p.partPort(part); port != nil && byPort(*port) != nil {
		primary = byPort(*port)
	}
	domains := php.NewArray()
	for _, domain := range part.domains() {
		if domain = phpvalue.Trim(domain); domain == "" {
			continue
		}
		portless := withoutPort(domain)
		var port any = splitDomain(domain).port
		if port == "" {
			port = overridePort(part.DomainPortOverrides, portless)
		}
		if php.Blank(port) {
			domains.Set(portless, primary.key)
			continue
		}
		target := byPort(php.Int(port))
		if target == nil {
			return
		}
		domains.Set(portless, target.key)
	}
	for _, e := range endpoints {
		if generateMissing && !slices.Contains(domains.Values(), any(e.key)) {
			if domain := p.Server.generateURL(e.prefix+p.UUID, false) + e.path; !domains.Has(domain) {
				domains.Set(domain, e.key)
			}
		}
	}
	if domains.Len() == 0 {
		part.IsDomainRemoved = true
	}
	p.saveEndpoints(part, domains)
}

func (p *parser) saveEndpoints(part *Part, domains *php.Array) {
	part.DomainPortOverrides = nil
	part.DomainEndpoints = domains
	var fqdn *string
	if domains.Len() > 0 {
		fqdn = ptr(strings.Join(domains.StringKeys(), ","))
	}
	p.saveDomain(part, fqdn)
}

// syncEndpointVariables writes the endpoint domains into MINIO_SERVER_URL and the like.
func (p *parser) syncEndpointVariables(part *Part) *php.Array {
	synced := php.NewArray()
	if part.DomainEndpoints == nil || len(imageEndpoints(part.Image)) == 0 {
		return synced
	}
	for _, e := range p.endpoints(part) {
		variable := p.variable(e.variable, false)
		if variable == nil {
			continue
		}
		domain, _ := part.domainOf(e.key)
		if phpvalue.OrEmpty(variable.Value) != domain {
			p.updateValue(variable, &domain)
		}
		synced.Set(e.variable, domain)
	}
	return synced
}

// applyEndpointVariable moves a new value of an endpoint variable into the domains.
func (p *parser) applyEndpointVariable(part *Part, key, value string) {
	value = phpvalue.Trim(value)
	if part.DomainEndpoints == nil || (!blank(&value) && !isValidDomain(value)) {
		return
	}
	target := findEndpoint(p.endpoints(part), func(e endpoint) bool { return e.variable == key })
	if target == nil {
		return
	}
	current, hasCurrent := part.domainOf(target.key)
	domain := ""
	if !blank(&value) {
		domain = withoutPort(value)
	}
	if hasCurrent == (domain != "") && current == domain {
		return
	}
	replacement := ""
	if domain != "" {
		parts := splitDomain(domain)
		parts.port = php.String(target.port)
		replacement = parts.String()
	}
	var domains []string
	for _, existing := range part.domains() {
		existing = withoutPort(phpvalue.Trim(existing))
		if domain != "" && existing == domain {
			continue
		}
		if hasCurrent && existing == current {
			existing, replacement = replacement, ""
		}
		if existing != "" {
			domains = append(domains, existing)
		}
	}
	if replacement != "" {
		domains = append(domains, replacement)
	}
	var fqdn *string
	if len(domains) > 0 {
		fqdn = ptr(strings.Join(domains, ","))
	}
	p.saveDomain(part, fqdn)
}

// normalizeEndpoints gives each domain of the part an endpoint, and routes it to the port of that endpoint.
func (p *parser) normalizeEndpoints(part *Part) {
	if part.IsDatabase || part.DomainEndpoints == nil {
		return
	}
	endpoints := p.endpoints(part)
	if len(endpoints) == 0 {
		return
	}
	previous := part.DomainEndpoints
	domains := php.NewArray()
	for _, domain := range part.domains() {
		if domain = withoutPort(phpvalue.Trim(domain)); domain == "" {
			continue
		}
		port := php.Int(overridePort(part.DomainPortOverrides, domain))
		found := findEndpoint(endpoints, func(e endpoint) bool { return e.port == port })
		if found == nil {
			found = endpointByKey(endpoints, previous.Get(domain))
		}
		if found == nil {
			domains.Set(domain, nil)
		} else {
			domains.Set(domain, found.key)
		}
	}
	for _, domain := range domains.Filter(func(_, key any) bool { return key == nil }).StringKeys() {
		counterpart := wwwCounterpart(domain)
		key := domains.Get(counterpart)
		if key == nil {
			if found := endpointByKey(endpoints, previous.Get(counterpart)); found != nil {
				key = found.key
			} else if unused := findEndpoint(endpoints, func(e endpoint) bool { return !slices.Contains(domains.Values(), any(e.key)) }); unused != nil {
				key = unused.key
			} else {
				key = endpoints[0].key
			}
		}
		domains.Set(domain, key)
	}
	part.DomainEndpoints = domains
	part.DomainPortOverrides = nil
	if domains.Len() > 0 {
		part.DomainPortOverrides = php.NewArray()
		for _, domain := range domains.StringKeys() {
			part.DomainPortOverrides.Set(domain, endpointByKey(endpoints, domains.Get(domain)).port)
		}
	}
}
