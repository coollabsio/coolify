package compose

import "strconv"

// EndpointLinks are the URLs of generateServiceSpecificFqdns() that the Links menu shows. special is false for a part that
// shows its domains. generates is true when PHP would first write a URL into an empty variable.
func (s *Service) EndpointLinks(part *Part, parsingVersion int64) (urls []string, special, generates bool, err error) {
	defer recoverError(&err)
	endpoints, p := imageEndpoints(part.Image), newServiceParser(s)
	if len(endpoints) == 0 || parsingVersion >= 3 && (part.DomainEndpoints != nil || len(p.endpoints(part)) == 0) {
		return nil, false, false, nil
	}
	for _, e := range endpoints {
		if p.variable(e.variable, false) == nil {
			return nil, true, false, nil
		}
	}
	for _, e := range endpoints {
		value := p.variable(e.variable, false).Value
		if value == nil || *value == "" {
			return nil, true, true, nil
		}
		urls = append(urls, *value+":"+strconv.Itoa(e.port))
	}
	return urls, true, false, nil
}

// URLWithoutPort is getFqdnWithoutPort().
func URLWithoutPort(domain string) string { return urlWithoutPort(domain) }
