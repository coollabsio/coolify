package compose

import (
	"strconv"

	"app/internal/phpvalue"
)

// EndpointLinks are the URLs of generateServiceSpecificFqdns() that the Links menu shows. special is false for a part that
// shows its domains. An empty variable gets a URL, so the caller saves the service when it has changes.
func (s *Service) EndpointLinks(part *Part, parsingVersion int64) (urls []string, special bool, err error) {
	defer recoverError(&err)
	endpoints, p := imageEndpoints(part.Image), newServiceParser(s)
	if len(endpoints) == 0 || parsingVersion >= 3 && (part.DomainEndpoints != nil || len(p.endpoints(part)) == 0) {
		return nil, false, nil
	}
	return p.endpointURLs(part, endpoints), true, nil
}

// endpointURLs is generateServiceSpecificFqdns(). It gives an empty variable a URL.
func (p *parser) endpointURLs(part *Part, endpoints []endpoint) (urls []string) {
	for _, e := range endpoints {
		if p.variable(e.variable, false) == nil {
			return nil
		}
	}
	for _, e := range endpoints {
		variable := p.variable(e.variable, false)
		if phpvalue.OrEmpty(variable.Value) == "" {
			p.updateValue(variable, ptr(p.Server.generateURL(e.prefix+part.UUID, e.forceHTTPS)))
		}
		urls = append(urls, phpvalue.OrEmpty(variable.Value)+":"+strconv.Itoa(e.port))
	}
	return urls
}

// URLWithoutPort is getFqdnWithoutPort().
func URLWithoutPort(domain string) string { return urlWithoutPort(domain) }
