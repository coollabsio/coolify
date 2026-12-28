package compose

import (
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// GeneratePreviewDomain is generate_preview_fqdn(), for an application with one
// list of domains. It needs FQDN, ComposeDomains, DomainPortOverrides,
// PreviewURLTemplate, Generator, UUID and, for WithoutApplicationDomain, Server.
// changed is false when PHP does not save the preview.
func GeneratePreviewDomain(a *Application, preview *Preview, options PreviewDomains) (changed bool, err error) {
	defer recoverError(&err)
	if options.KeepExisting {
		if kept := a.withoutOwnDomains(preview.FQDN); !blank(kept) {
			preview.FQDN, preview.DomainPortOverrides = normalizePorts(kept, preview.DomainPortOverrides)
			return true, nil
		}
	}
	source := phpvalue.OrEmpty(a.FQDN)
	if !php.Truthy(source) && options.WithoutApplicationDomain {
		source = a.Server.generateURL(a.UUID, false)
	}
	if !php.Truthy(source) {
		return false, nil
	}
	source, _, _ = strings.Cut(source, ",")
	url, port := a.previewDomain(preview, source)
	overrides := php.NewArray()
	if port != nil {
		overrides.Set(url, *port)
	}
	// The saving event normalizes the domain.
	preview.FQDN, preview.DomainPortOverrides = normalizePorts(&url, overrides)
	return true, nil
}
