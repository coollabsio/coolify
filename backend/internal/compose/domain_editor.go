package compose

import (
	"regexp"

	"app/internal/compose/php"
)

// WebServices names the services of a Compose file that are not databases. An unreadable file has none.
func WebServices(source string) []string {
	names := []string{}
	document, err := ParseDocument(source)
	if err != nil {
		return names
	}
	services := collect(get(document, "services"))
	for _, name := range services.StringKeys() {
		if image := get(services.Get(name), "image"); image == nil || !isDatabase(text(image), nil) {
			names = append(names, name)
		}
	}
	return names
}

// Endpoint is one URL of a service application that serves several ports, for example the console of MinIO.
type Endpoint struct {
	Key, Label string
	Port       int
}

var endpointLabels = map[string]string{
	"MINIO_BROWSER_REDIRECT_URL": "Console", "MINIO_SERVER_URL": "S3 API", "LOGTO_ENDPOINT": "App", "LOGTO_ADMIN_ENDPOINT": "Admin",
	"GARAGE_S3_API_URL": "S3 API", "GARAGE_WEB_URL": "Website", "GARAGE_ADMIN_URL": "Admin API",
}

// Endpoints is ServiceApplication::serviceEndpoints(). headline is Str::headline().
func Endpoints(s *Service, part *Part, headline func(string) string) (list []Endpoint, err error) {
	defer recoverError(&err)
	for _, e := range newServiceParser(s).endpoints(part) {
		label := endpointLabels[e.variable]
		if label == "" {
			label = headline(e.key)
		}
		list = append(list, Endpoint{e.key, label, e.port})
	}
	return list, nil
}

// InternalPort is ServiceApplication::getRequiredPort(). A service that PHP cannot read has no port.
func InternalPort(s *Service, part *Part) *int {
	var port *int
	var err error
	func() {
		defer recoverError(&err)
		port = RequiredPort(s, part)
	}()
	if err != nil {
		return nil
	}
	return port
}

var basicAuthLabel = regexp.MustCompile(`(?i)basic_?auth`)

// HasBasicAuthLabel is ServiceApplication::hasProxyBasicAuth().
func HasBasicAuthLabel(source, service string) bool {
	document, err := ParseDocument(source)
	if err != nil {
		return false
	}
	labels, _ := get(collect(get(document, "services")).Get(service), "labels").(*php.Array)
	if labels == nil {
		return false
	}
	for _, key := range labels.Keys() {
		label, named := key.(string)
		if !named {
			label = text(labels.Get(key))
		}
		if basicAuthLabel.MatchString(label) {
			return true
		}
	}
	return false
}
