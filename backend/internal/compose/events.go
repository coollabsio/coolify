package compose

import (
	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// SyncDomains runs the saving events of a service application for its new
// domains. old is the stored fqdn.
func SyncDomains(s *Service, part *Part, old *string) (err error) {
	defer recoverError(&err)
	domains := part.FQDN
	part.FQDN = old
	newServiceParser(s).saveDomain(part, domains)
	return nil
}

// ApplyEndpointVariable is applyServiceEndpointVariable() of each service
// application: a new value of an endpoint variable changes its domain.
func ApplyEndpointVariable(s *Service, key string, value *string) (err error) {
	defer recoverError(&err)
	s.Changes = nil
	p := newServiceParser(s)
	for _, part := range s.applications() {
		p.applyEndpointVariable(part, key, phpvalue.OrEmpty(value))
	}
	return nil
}

// KeepLegacyPorts is keepSavedLegacyRoutingPorts(): it stores the routing ports
// that only the generated Compose file has, before that file is cleared.
func KeepLegacyPorts(s *Service) (err error) {
	defer recoverError(&err)
	s.Changes = nil
	if !blank(&s.Type) || blank(s.Compose) {
		return nil
	}
	saved := s.Compose
	p := newServiceParser(s)
	for _, part := range s.applications() {
		if blank(part.FQDN) {
			continue
		}
		port := p.partPort(part)
		s.Compose = nil
		other := p.partPort(part)
		s.Compose = saved
		if port == nil || other != nil && *port == *other {
			continue
		}
		overrides := php.NewArray()
		if part.DomainPortOverrides != nil {
			overrides = part.DomainPortOverrides.Clone()
		}
		for _, domain := range splitDomains(*part.FQDN) {
			if domain = withoutPort(domain); domain != "0" && overrides.Get(domain) == nil {
				overrides.Set(domain, *port)
			}
		}
		part.DomainPortOverrides = overrides
		p.normalizeEndpoints(part)
	}
	return nil
}

// Sanitized is the image accessor of a service application or database.
func Sanitized(image *string) *string { return sanitized(image) }
