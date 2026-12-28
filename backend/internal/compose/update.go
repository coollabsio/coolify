package compose

import (
	"errors"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// SetDomain saves the domains of a service application with the model events
// of PHP. Call UpdateCompose after it.
func SetDomain(s *Service, part *Part, domains *string) (err error) {
	defer recoverError(&err)
	s.Changes = nil
	newServiceParser(s).saveDomain(part, domains)
	return nil
}

// RequiredPort is ServiceApplication::getRequiredPort().
func RequiredPort(s *Service, part *Part) *int { return newServiceParser(s).partPort(part) }

// UpdateCompose is updateCompose(). It writes the image of the part into the
// Compose file, and its domains into the SERVICE_URL_ and SERVICE_FQDN_ variables.
func UpdateCompose(s *Service, part *Part) error {
	var err error
	s.Changes = nil
	func() {
		defer recoverError(&err)
		newServiceParser(s).updateCompose(part)
	}()
	var failure *Error
	if !errors.As(err, &failure) {
		return nil
	}
	if failure.Class == "UniqueConstraintViolationException" {
		return nil // PHP returns a text here, and its callers ignore it
	}
	return &Error{Class: "Exception", Message: failure.Message}
}

// declaredURL is a SERVICE_URL_ name with the ports that the Compose file declares for it.
type declaredURL struct {
	name  string
	ports []string
}

func (p *parser) updateCompose(part *Part) {
	if !php.Truthy(p.ComposeRaw) {
		fail("No compose file found or not a valid YAML file.")
	}
	document := mustParse(p.ComposeRaw)
	image := phpvalue.OrEmpty(sanitized(part.Image))
	if image != "" && getText(document, "services", part.Name, "image") != image {
		document = setImage(document, part.Name, image)
		p.ComposeRaw = dumpDocument(document)
		p.record(Updated, Columns{{"docker_compose_raw", ptr(p.ComposeRaw)}})
		p.saveImage(part, image)
	}
	urls := p.declaredURLs(document, part)
	for _, url := range urls {
		p.deleteVariables(func(variable *Variable) bool {
			name := withoutURLPrefix(variable.Key)
			return isServiceURLKey(variable.Key) && (name == url.name ||
				slices.ContainsFunc(url.ports, func(port string) bool { return name == url.name+"_"+port }))
		})
	}
	if !php.Truthy(phpvalue.OrEmpty(part.FQDN)) {
		return
	}
	for _, url := range urls {
		p.writeURL(part, url)
	}
}

// setImage is data_set($document, ['services', $name, 'image'], $image), which adds each missing level.
func setImage(document any, name, image string) *php.Array {
	level := func(value any) *php.Array {
		if array, ok := value.(*php.Array); ok {
			return array
		}
		return php.NewArray()
	}
	root := level(document)
	services := level(root.Get("services"))
	service := level(services.Get(name))
	service.Set("image", image)
	services.Set(name, service)
	root.Set("services", services)
	return root
}

func (p *parser) declaredURLs(document any, part *Part) []*declaredURL {
	environment := get(document, "services", part.Name, "environment")
	if environment != nil && !php.IsArray(environment) {
		fail("foreach() argument must be of type array|object, string given")
	}
	var urls []*declaredURL
	services := collect(get(document, "services"))
	for _, key := range unique(serviceURLKeys(environment)) {
		if p.isCopiedDeclaration(services, part, key) {
			continue
		}
		name := serviceNameInKey(key)
		i := slices.IndexFunc(urls, func(url *declaredURL) bool { return strings.EqualFold(url.name, name) })
		if i < 0 {
			i = len(urls)
			urls = append(urls, &declaredURL{name: name})
		}
		if port := parseServiceVariable(key).port; php.Truthy(port) {
			urls[i].ports = append(urls[i].ports, port)
		}
	}
	return urls
}

func (p *parser) writeURL(part *Part, url *declaredURL) {
	first := ""
	ok := false
	if !part.IsDatabase {
		first, ok = p.endpointURL(part, url.name)
	}
	if !ok {
		first = firstDomain(part.FQDN)
	}
	set := func(key, value string) {
		// This path never writes the comment of a variable.
		if variable := p.variable(key, false); variable != nil {
			p.updateValue(variable, &value)
		} else {
			p.addVariable(key, false, newVariable{value: &value})
		}
	}
	port := parseURL(first).Port
	set("SERVICE_URL_"+url.name, urlWithoutPort(first))
	set("SERVICE_FQDN_"+url.name, hostWithoutPort(first))
	ports := unique(url.ports)
	if port != nil && *port != 0 && !slices.ContainsFunc(ports, func(other string) bool { return php.LooseEqual(*port, other) }) {
		ports = append(ports, php.String(*port))
	}
	for _, port := range ports {
		domain := domainForPort(*part.FQDN, port, part.DomainPortOverrides)
		set("SERVICE_URL_"+url.name+"_"+port, urlWithoutPort(domain)+":"+port)
		set("SERVICE_FQDN_"+url.name+"_"+port, hostWithoutPort(domain)+":"+port)
	}
}
