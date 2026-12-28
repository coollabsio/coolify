package compose

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// PreviewDomains selects how GeneratePreviewDomains makes the domains of a preview.
type PreviewDomains struct {
	WithoutApplicationDomain bool // also give a domain to the services that have none in the application
	KeepExisting             bool // keep the domains that the preview already has
}

// GeneratePreviewDomains is generate_preview_fqdn_compose(). It parses the
// application for the pull request first, as PHP does.
func GeneratePreviewDomains(a *Application, preview *Preview, options PreviewDomains) (err error) {
	defer recoverError(&err)
	a.Changes = nil
	// The legacy parser saves domains of the preview, which the model in memory does not see.
	loaded := *preview
	document := newApplicationParser(a, ApplicationParse{PullRequest: preview.PullRequestID}).
		parse(ApplicationParse{PullRequest: preview.PullRequestID})
	generated := loaded
	a.generatePreviewDomains(&generated, a.routableServices(document, preview.PullRequestID), options)
	if !sameText(generated.FQDN, loaded.FQDN) {
		preview.FQDN = generated.FQDN
	}
	if !sameText(generated.ComposeDomains, loaded.ComposeDomains) {
		preview.ComposeDomains = generated.ComposeDomains
	}
	if !php.Identical(portsOrNil(generated.DomainPortOverrides), portsOrNil(loaded.DomainPortOverrides)) {
		preview.DomainPortOverrides = generated.DomainPortOverrides
	}
	return nil
}

func portsOrNil(ports *php.Array) any {
	if ports == nil {
		return nil
	}
	return ports
}

// routableServices returns the original names of the services that are not databases.
func (a *Application) routableServices(document *php.Array, pullRequest int) []string {
	var names []string
	renames := a.renamesServices()
	for _, name := range collect(document.Get("services")).StringKeys() {
		if image := get(document, "services", name, "image"); image != nil && isDatabase(text(image), nil) {
			continue
		}
		if renames {
			if i := strings.LastIndex(name, previewName("", pullRequest)); i >= 0 {
				name = name[:i] + name[i+len(previewName("", pullRequest)):]
			}
		}
		names = append(names, name)
	}
	return unique(names)
}

func (a *Application) generatePreviewDomains(preview *Preview, services []string, options PreviewDomains) {
	applicationDomains, previewDomains := decodeDomains(a.ComposeDomains), decodeDomains(preview.ComposeDomains)
	keys := append(applicationDomains.StringKeys(), previewDomains.StringKeys()...)
	unmapped := keys
	if len(services) > 0 {
		unmapped = slices.DeleteFunc(slices.Clone(keys), func(key string) bool {
			_, ok := findServiceName(key, services)
			return ok
		})
	}
	known := unique(append(slices.Clone(services), preferredNames(unmapped)...))
	applicationDomains = rekeyDomains(applicationDomains, known)
	previewDomains = rekeyDomains(previewDomains, known)
	names := unique(append(applicationDomains.StringKeys(), services...))

	domains, ports := php.NewArray(), php.NewArray()
	for _, name := range names {
		if options.KeepExisting {
			kept, overrides := normalizePorts(a.withoutOwnDomains(serviceDomains(previewDomains, name)), preview.DomainPortOverrides)
			if !blank(kept) {
				putServiceDomain(domains, name, *kept, names)
				if overrides != nil {
					ports = ports.Merge(overrides)
				}
				continue
			}
		}
		source := phpvalue.OrEmpty(serviceDomains(applicationDomains, name))
		if !php.Truthy(source) && options.WithoutApplicationDomain {
			source = a.Server.generateURL(php.Slug(name)+"-"+a.UUID, false)
		}
		var generated []string
		for _, domain := range splitDomains(source) {
			if domain == "0" {
				continue
			}
			url, port := a.previewDomain(preview, domain)
			generated = append(generated, url)
			if port != nil {
				ports.Set(url, *port)
			}
		}
		putServiceDomain(domains, name, strings.Join(generated, ","), names)
	}
	domains = rekeyDomains(domains, names)
	preview.ComposeDomains = ptr(php.EncodeJSON(domains))
	var all []string
	for _, entry := range domains.Values() {
		if domain := phpvalue.OrEmpty(domainEntry(entry)); php.Truthy(domain) {
			all = append(all, domain)
		}
	}
	old := preview.FQDN
	preview.FQDN = nil
	if len(all) > 0 {
		preview.FQDN = ptr(strings.Join(all, ","))
	}
	preview.DomainPortOverrides = nil
	if ports.Len() > 0 {
		preview.DomainPortOverrides = ports
	}
	if !sameText(old, preview.FQDN) {
		preview.FQDN, preview.DomainPortOverrides = normalizePorts(preview.FQDN, preview.DomainPortOverrides)
	}
}

var schemeInTemplate = regexp.MustCompile(`(?i)^(https?)://(.*)\n?$`)

// previewDomain is generatedPreviewDomain(): the domain of the application in the preview URL template.
func (a *Application) previewDomain(preview *Preview, domain string) (string, *int) {
	url := parseURL(domain)
	host := strings.ReplaceAll(a.PreviewURLTemplate, "{{random}}", a.Generator.PublicID(domain))
	host = strings.ReplaceAll(host, "{{domain}}", url.Host)
	host = strings.ReplaceAll(host, "{{pr_id}}", strconv.Itoa(preview.PullRequestID))
	scheme := url.Scheme
	if match := schemeInTemplate.FindStringSubmatch(host); match != nil {
		scheme, host = phpvalue.ASCIILower(match[1]), match[2]
	}
	if url.Path != "/" {
		host += url.Path
	}
	port := url.Port
	if port == nil {
		if override := overridePort(a.DomainPortOverrides, withoutPort(domain)); override != nil {
			port = ptr(php.Int(override))
		}
	}
	return scheme + "://" + host, port
}

// withoutOwnDomains drops the domains that route to the application itself.
func (a *Application) withoutOwnDomains(domains *string) *string {
	if blank(domains) {
		return nil
	}
	own := strings.Split(phpvalue.OrEmpty(a.FQDN), ",")
	for _, entry := range decodeDomains(a.ComposeDomains).Values() {
		own = append(own, strings.Split(phpvalue.OrEmpty(domainEntry(entry)), ",")...)
	}
	for i, domain := range own {
		own[i] = routingKey(domain)
	}
	kept := slices.DeleteFunc(splitDomains(*domains), func(domain string) bool {
		key := routingKey(domain)
		return key != "" && slices.Contains(own, key)
	})
	if len(kept) == 0 {
		return nil
	}
	return ptr(strings.Join(kept, ","))
}

func routingKey(domain string) string {
	parts := splitDomain(phpvalue.Trim(domain))
	if parts.host == "" {
		return ""
	}
	return phpvalue.ASCIILower(parts.host) + strings.TrimRight(parts.path, "/")
}

// preferredNames is preferredComposeServiceNamesFromDomainKeys(): of the
// spellings "my_api" and "my-api", the one with separators is the service name.
func preferredNames(keys []string) []string {
	var groups []string
	preferred := make(map[string]string)
	for _, key := range keys {
		group := normalizeServiceName(key)
		current, ok := preferred[group]
		if !ok {
			groups = append(groups, group)
		}
		if !ok || (current == group && key != group) {
			preferred[group] = key
		}
	}
	for i, group := range groups {
		groups[i] = preferred[group]
	}
	return groups
}

// rekeyDomains is rekeyComposeDomainsToServiceNames().
func rekeyDomains(domains *php.Array, names []string) *php.Array {
	rekeyed := php.NewArray()
	isCanonical := make(map[string]bool)
	for _, key := range domains.StringKeys() {
		name, ok := findServiceName(key, names)
		if !ok {
			name = key
		}
		entry, isArray := domains.Get(key).(*php.Array)
		if !isArray {
			entry = php.Map("domain", domains.Get(key))
		}
		existing := rekeyed.Array(name)
		if existing == nil {
			rekeyed.Set(name, entry)
			isCanonical[name] = key == name
			continue
		}
		merged := existing.Merge(entry)
		merged.Set("domain", preferredDomain(existing.Get("domain"), isCanonical[name], entry.Get("domain"), key == name))
		rekeyed.Set(name, merged)
		isCanonical[name] = isCanonical[name] || key == name
	}
	return rekeyed
}

func preferredDomain(existing any, existingIsCanonical bool, incoming any, incomingIsCanonical bool) any {
	hasExisting, hasIncoming := !php.Blank(existing), !php.Blank(incoming)
	switch {
	case hasExisting != hasIncoming:
		if hasIncoming {
			return incoming
		}
	case incomingIsCanonical && (!hasExisting || !existingIsCanonical):
		return incoming
	}
	return existing
}

// RekeyDomains gives the domains of a form the names of the services: rekeyComposeDomainsToServiceNames().
func RekeyDomains(domains *php.Array, services []string) *php.Array {
	return rekeyDomains(domains, services)
}

// FormDomains is ReadApplicationGeneralSettings::composeDomainsForForm() of docker_compose_domains. Each key has
// underscores for dots and dashes. Of two keys that become the same, a domain wins over a blank value.
func FormDomains(domains string) *php.Array {
	stored, form := decodeDomains(&domains), php.NewArray()
	entry := func(value any) *php.Array {
		if array, ok := value.(*php.Array); ok {
			return array
		}
		return php.Map("domain", value)
	}
	for _, key := range stored.StringKeys() {
		name, value := normalizeServiceName(key), stored.Get(key)
		if form.Has(name) {
			existing, incoming := entry(form.Get(name)), entry(value)
			merged := existing.Merge(incoming)
			merged.Set("domain", preferredDomain(existing.Get("domain"), false, incoming.Get("domain"), false))
			value = merged
		}
		form.Set(name, value)
	}
	return form
}
