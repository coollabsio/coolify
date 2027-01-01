package compose

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// domainParts is the result of DomainUrlParts::split(). path includes the query and the fragment.
type domainParts struct{ scheme, host, port, path string }

func splitDomain(domain string) domainParts {
	parts, ok := php.ParseURL(domain)
	if blank(&domain) || !ok || blank(parts.Host) {
		return domainParts{scheme: "https"}
	}
	result := domainParts{scheme: "https", host: *parts.Host, path: phpvalue.OrEmpty(parts.Path)}
	if scheme := phpvalue.ASCIILower(phpvalue.OrEmpty(parts.Scheme)); scheme == "http" {
		result.scheme = scheme
	}
	if parts.Port != nil {
		result.port = strconv.Itoa(*parts.Port)
	}
	if parts.Query != nil {
		result.path += "?" + *parts.Query
	}
	if parts.Fragment != nil {
		result.path += "#" + *parts.Fragment
	}
	return result
}

func (d domainParts) String() string {
	path := phpvalue.Trim(d.path)
	if path != "" && !hasAnyPrefix(path, "/", "?", "#") {
		path = "/" + path
	}
	host := phpvalue.Trim(d.host)
	if d.port != "" {
		host += ":" + d.port
	}
	return d.scheme + "://" + host + path
}

func withoutPort(domain string) string {
	parts := splitDomain(domain)
	parts.port = ""
	return parts.String()
}

// wwwCounterpart adds or removes "www." of a domain without a port.
func wwwCounterpart(domain string) string {
	parts := splitDomain(domain)
	parts.port = ""
	if parts.host == "" {
		return ""
	}
	if strings.HasPrefix(phpvalue.ASCIILower(parts.host), "www.") {
		parts.host = parts.host[4:]
	} else {
		parts.host = "www." + parts.host
	}
	return parts.String()
}

func isValidDomain(domain string) bool {
	parts, ok := php.ParseURL(domain)
	if !ok || phpvalue.OrEmpty(parts.Host) == "" || !slices.Contains([]string{"http", "https"}, phpvalue.ASCIILower(phpvalue.OrEmpty(parts.Scheme))) {
		return false
	}
	host := strings.ReplaceAll(*parts.Host, "_", "-")
	return php.ValidURL(joinURL(parts, *parts.Scheme+"://", host))
}

// normalizeDomain writes the scheme and the host in lowercase.
func normalizeDomain(domain string) string {
	parts, ok := php.ParseURL(domain)
	if !ok {
		return domain
	}
	scheme := ""
	if parts.Scheme != nil {
		scheme = phpvalue.ASCIILower(*parts.Scheme) + "://"
	}
	return joinURL(parts, scheme, phpvalue.ASCIILower(phpvalue.OrEmpty(parts.Host)))
}

func joinURL(parts php.URLParts, scheme, host string) string {
	var b strings.Builder
	b.WriteString(scheme)
	if parts.User != nil {
		b.WriteString(*parts.User)
		if parts.Pass != nil {
			b.WriteString(":" + *parts.Pass)
		}
		b.WriteString("@")
	}
	b.WriteString(host)
	if parts.Port != nil {
		b.WriteString(":" + strconv.Itoa(*parts.Port))
	}
	b.WriteString(phpvalue.OrEmpty(parts.Path))
	if parts.Query != nil {
		b.WriteString("?" + *parts.Query)
	}
	if parts.Fragment != nil {
		b.WriteString("#" + *parts.Fragment)
	}
	return b.String()
}

// splitDomains splits a comma-separated list and drops the empty items.
func splitDomains(domains string) []string {
	var list []string
	for domain := range strings.SplitSeq(domains, ",") {
		if domain = phpvalue.Trim(domain); domain != "" {
			list = append(list, domain)
		}
	}
	return list
}

func overridePort(overrides *php.Array, domain string) any {
	if overrides == nil {
		return nil
	}
	return overrides.Get(domain)
}

// normalizePorts moves the ports of the domains into the overrides, as
// DomainPortOverrides::normalize() does.
func normalizePorts(domains *string, existing *php.Array) (*string, *php.Array) {
	if blank(domains) {
		return nil, nil
	}
	ports := php.NewArray()
	for _, domain := range splitDomains(*domains) {
		if domain == "0" || !isValidDomain(domain) {
			continue
		}
		portless := withoutPort(domain)
		var port any
		if explicit := splitDomain(domain).port; explicit != "" {
			port = php.Int(explicit)
		} else {
			port = overridePort(existing, portless)
		}
		ports.Set(portless, port)
	}
	overrides := php.NewArray()
	for _, domain := range ports.StringKeys() {
		port := ports.Get(domain)
		if php.Blank(port) {
			port = ports.Get(wwwCounterpart(domain))
		}
		if !php.Blank(port) {
			overrides.Set(domain, php.Int(port))
		}
	}
	if ports.Len() == 0 {
		return nil, nil
	}
	if overrides.Len() == 0 {
		overrides = nil
	}
	return ptr(strings.Join(ports.StringKeys(), ",")), overrides
}

// parseURL panics as Url::fromString() throws.
func parseURL(domain string) *php.URL {
	url, err := php.NewURL(domain)
	if err != nil {
		failAs("InvalidArgument", err.Error())
	}
	return url
}

// readableURL is parseDomainUrlParts(). ok is false for a text without a host.
func readableURL(domain string) (url *php.URL, path string, ok bool) {
	url, err := php.NewURL(domain)
	if err != nil || url.Host == "" {
		return nil, "", false
	}
	if url.Path != "/" {
		path = url.Path
	}
	return url, path, true
}

// urlWithoutPort is getFqdnWithoutPort().
func urlWithoutPort(domain string) string {
	url, path, ok := readableURL(domain)
	if !ok || url.Scheme == "" {
		return domain
	}
	return url.Scheme + "://" + url.Host + path
}

// hostWithoutPort is getHostWithoutPort().
func hostWithoutPort(domain string) string {
	url, path, ok := readableURL(domain)
	if !ok {
		return domain
	}
	return url.Host + path
}

func firstDomain(domains *string) string {
	return phpvalue.Trim(before(phpvalue.OrEmpty(domains), ","))
}

// domainForPort returns the first domain that routes to the port, or the first domain.
func domainForPort(domains, port string, overrides *php.Array) string {
	list := splitDomains(domains)
	list = slices.DeleteFunc(list, func(domain string) bool { return domain == "0" })
	if port != "" {
		for _, domain := range list {
			if url := parseURL(domain); url.Port != nil && strconv.Itoa(*url.Port) == port {
				return domain
			} else if url.Port == nil && php.String(overridePort(overrides, withoutPort(domain))) == port {
				return domain
			}
		}
	}
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

// generateURL is generateUrl(). generateHost is generateFqdn() without a scheme.
func (s *Server) generateURL(prefix string, forceHTTPS bool) string {
	url := s.baseURL()
	if forceHTTPS {
		url.Scheme = "https"
	}
	return url.Scheme + "://" + s.generateHost(prefix)
}

func (s *Server) generateHost(prefix string) string {
	url := s.baseURL()
	if url.Path == "/" {
		url.Path = ""
	}
	return prefix + "." + url.Host + url.Path
}

// generateFQDN is generateFqdn() with the parsing version of the resource. Before version 5, the host has a scheme.
func (p *parser) generateFQDN(prefix string) string {
	if p.parsing() < 5 {
		return p.Server.generateURL(prefix, false)
	}
	return p.Server.generateHost(prefix)
}

func (s *Server) baseURL() *php.URL {
	if s.WildcardDomain == "" {
		return parseURL(s.FallbackDomain)
	}
	return parseURL(s.WildcardDomain)
}

func normalizeNoindex(domain string) string { return withoutPort(normalizeDomain(domain)) }

func noindexDomains(domains []string) []string {
	var list []string
	for _, domain := range domains {
		if !blank(&domain) {
			list = append(list, normalizeNoindex(domain))
		}
	}
	return unique(list)
}

// keepNoindex is syncNoindexDomains(): it drops the domains that the resource no longer has.
func keepNoindex(noindex, current []string) []string {
	if len(noindex) == 0 {
		return noindex
	}
	for i, domain := range current {
		current[i] = normalizeNoindex(domain)
	}
	kept := []string{}
	for _, domain := range noindexDomains(noindex) {
		if slices.Contains(current, domain) {
			kept = append(kept, domain)
		}
	}
	return kept
}

// domainList is ValidationPatterns::applicationDomainList().
func domainList(domains *string) []string {
	if blank(domains) {
		return nil
	}
	return splitDomains(phpvalue.StrTrim(strings.TrimSuffix(strings.TrimPrefix(*domains, ","), ",")))
}

func normalizeServiceName(name string) string {
	return strings.NewReplacer("-", "_", ".", "_").Replace(name)
}

// findServiceName is findComposeServiceName(). It returns "" when no name or more than one name matches.
func findServiceName(candidate string, names []string) (string, bool) {
	if slices.Contains(names, candidate) {
		return candidate, true
	}
	var found []string
	for _, name := range names {
		if normalizeServiceName(name) == normalizeServiceName(candidate) {
			found = append(found, name)
		}
	}
	if len(found) != 1 {
		return "", false
	}
	return found[0], true
}

// decodeDomains reads docker_compose_domains.
func decodeDomains(domains *string) *php.Array {
	if decoded, ok := php.DecodeJSON(phpvalue.OrEmpty(domains)).(*php.Array); ok {
		return decoded
	}
	return php.NewArray()
}

func domainEntry(entry any) *string {
	if array, ok := entry.(*php.Array); ok {
		entry = array.Get("domain")
	}
	if domain, ok := entry.(string); ok {
		return &domain
	}
	return nil
}

func hasDomainEntry(domains *php.Array, service string) bool {
	return slices.ContainsFunc(domains.StringKeys(), func(key string) bool {
		return normalizeServiceName(key) == normalizeServiceName(service)
	})
}

// serviceDomains is getComposeServiceDomainString().
func serviceDomains(domains *php.Array, service string) *string {
	var requested, first, filled *string
	found := false
	for _, key := range domains.StringKeys() {
		if normalizeServiceName(key) != normalizeServiceName(service) {
			continue
		}
		domain := domainEntry(domains.Get(key))
		if key == service {
			if !blank(domain) {
				return domain
			}
			requested = domain
		}
		if !found {
			first, found = domain, true
		}
		if filled == nil && !blank(domain) {
			filled = domain
		}
	}
	if filled != nil {
		return filled
	}
	if requested != nil {
		return requested
	}
	if domains.Has(service) {
		return nil
	}
	return first
}

// putServiceDomain is putComposeServiceDomain(). It merges the entries of all spellings of the service name.
func putServiceDomain(domains *php.Array, service string, domain any, names []string) {
	key, ok := findServiceName(service, names)
	if !ok {
		key = service
	}
	merged := php.Map("domain", domain)
	for _, existing := range domains.StringKeys() {
		if canonical, _ := findServiceName(existing, names); existing != key && canonical != key {
			continue
		}
		if entry, ok := domains.Get(existing).(*php.Array); ok {
			merged = entry.Merge(merged)
		}
		if existing != key {
			domains.Delete(existing)
		}
	}
	domains.Set(key, merged)
}

// serviceURLValues is composeServiceUrlValues(): the SERVICE_URL_ and SERVICE_FQDN_ variables of a service.
func serviceURLValues(name, domains string, keys []string, overrides *php.Array) *php.Array {
	pattern := serviceURLPattern(name)
	values := php.NewArray()
	for _, key := range append([]string{"SERVICE_URL_" + name, "SERVICE_FQDN_" + name}, keys...) {
		match := pattern.FindStringSubmatch(key)
		if match == nil {
			continue
		}
		url := parseURL(domainForPort(domains, match[2], overrides)).WithoutPort()
		value := url.Host
		if match[1] == "URL" {
			value = url.String()
		}
		if match[2] != "" {
			value += ":" + match[2]
		}
		values.Set(key, value)
	}
	return values
}

func serviceURLPattern(name string) *regexp.Regexp {
	return regexp.MustCompile(`^SERVICE_(URL|FQDN)_` + regexp.QuoteMeta(name) + `(?:_(\d+))?$`)
}
