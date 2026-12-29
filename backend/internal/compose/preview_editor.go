package compose

import (
	"slices"

	"app/internal/compose/php"
)

// The functions below serve the forms that change the domains of a preview or of an application.

// RoutableServices names the services of a parsed file that are not databases. It is composeServices() of PreviewDomainEditor
// for a pull request, without the suffix that the parser adds.
func RoutableServices(a *Application, document *php.Array, pullRequest int) (names []string, err error) {
	defer recoverError(&err)
	return a.routableServices(document, pullRequest), nil
}

// PreviewDomainOf is generatedPreviewDomain(): the domain of the application in the preview URL template.
func PreviewDomainOf(a *Application, preview *Preview, domain string) (url string, port *int, err error) {
	defer recoverError(&err)
	url, port = a.previewDomain(preview, domain)
	return url, port, nil
}

// DomainText is composeDomainEntryString(): the domains of one entry of docker_compose_domains.
func DomainText(entry any) *string { return domainEntry(entry) }

// ServiceDomainText is getComposeServiceDomainString() for the column docker_compose_domains.
func ServiceDomainText(domains *string, service string) *string {
	return serviceDomains(decodeDomains(domains), service)
}

// ServicePorts is dockerComposeServicePorts(). An unreadable file has no ports.
func ServicePorts(source, service string) (ports []int) {
	if php.Blank(source) || php.Blank(service) {
		return nil
	}
	document, err := ParseDocument(source)
	if err != nil {
		return nil
	}
	definition := get(document, "services", service)
	for _, port := range collect(get(definition, "expose")).Merge(collect(get(definition, "ports"))).Values() {
		if number := firstPort(php.Map("expose", php.List(port))); number != nil && !slices.Contains(ports, *number) {
			ports = append(ports, *number)
		}
	}
	return ports
}
