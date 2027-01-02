package compose

import (
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// DomainParts are the parts of a domain in a form: DomainUrlParts. Path includes the query and the fragment.
type DomainParts struct{ Scheme, Host, Port, Path string }

// SplitDomain is DomainUrlParts::split().
func SplitDomain(domain string) DomainParts {
	parts := splitDomain(domain)
	return DomainParts{parts.scheme, parts.host, parts.port, parts.path}
}

// String is DomainUrlParts::compose().
func (d DomainParts) String() string { return domainParts{d.Scheme, d.Host, d.Port, d.Path}.String() }

// PublicDomain is getFqdnWithoutPort().
func PublicDomain(domain string) string { return urlWithoutPort(domain) }

// EditableDomains is the attribute "url" of a service application: its domains with the ports that the user chose.
func EditableDomains(domains *string, overrides *php.Array) *string {
	if blank(domains) {
		return nil
	}
	var list []string
	for domain := range strings.SplitSeq(*domains, ",") {
		domain = phpvalue.Trim(domain)
		if port := overridePort(overrides, withoutPort(domain)); port != nil {
			parts := splitDomain(withoutPort(domain))
			parts.port = php.String(port)
			domain = parts.String()
		}
		list = append(list, domain)
	}
	return ptr(strings.Join(list, ","))
}
