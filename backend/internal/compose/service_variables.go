package compose

import (
	"strings"

	"app/internal/compose/php"
)

// ServiceNameVariables is generateDockerComposeServiceName() for the services of a Compose file. A pull request other
// than 0 adds its suffix to the names.
func ServiceNameVariables(source string, pullRequest int) (*php.Array, error) {
	document, err := ParseDocument(source)
	if err != nil {
		return nil, err
	}
	return serviceNames(collect(get(document, "services")), pullRequest), nil
}

// ServiceURLVariables is composeServiceUrlVariables() of a deployment: the SERVICE_URL_ and SERVICE_FQDN_ variables from
// docker_compose_domains. stored are the keys of the application; the variables with a port among them get a value too.
func ServiceURLVariables(domains string, stored []string, overrides *php.Array) (values *php.Array, err error) {
	defer recoverError(&err)
	values = php.NewArray()
	entries := decodeDomains(&domains)
	for _, name := range entries.Keys() {
		domain := domainEntry(entries.Get(name))
		if domain == nil || php.Blank(*domain) {
			continue
		}
		values = values.Merge(serviceURLValues(strings.ToUpper(normalizeServiceName(php.String(name))), *domain, stored, overrides))
	}
	return values, nil
}

// RenamesPreviewServices is renamesPreviewComposeServices().
func RenamesPreviewServices(version, source string, connectToNetwork bool) bool {
	return (&Application{ComposeRaw: source, ParsingVersion: version, Settings: ApplicationSettings{ConnectToDockerNetwork: connectToNetwork}}).renamesServices()
}
