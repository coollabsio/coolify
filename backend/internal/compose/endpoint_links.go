package compose

import "strconv"

// EndpointLinks are the URLs of generateServiceSpecificFqdns() that the Links menu shows. special is false for a part that
// shows its domains. An empty variable gets a URL, so the caller saves the service when it has changes.
func (s *Service) EndpointLinks(part *Part, parsingVersion int64) (urls []string, special bool, err error) {
	defer recoverError(&err)
	endpoints, p := imageEndpoints(part.Image), newServiceParser(s)
	if len(endpoints) == 0 || parsingVersion >= 3 && (part.DomainEndpoints != nil || len(p.endpoints(part)) == 0) {
		return nil, false, nil
	}
	for _, e := range endpoints {
		if p.variable(e.variable, false) == nil {
			return nil, true, nil
		}
	}
	for _, e := range endpoints {
		variable := p.variable(e.variable, false)
		if textOf(variable.Value) == "" {
			p.updateValue(variable, ptr(s.Server.generateURL(e.prefix+part.UUID, e.forceHTTPS)))
		}
		urls = append(urls, textOf(variable.Value)+":"+strconv.Itoa(e.port))
	}
	return urls, true, nil
}

// URLWithoutPort is getFqdnWithoutPort().
func URLWithoutPort(domain string) string { return urlWithoutPort(domain) }
