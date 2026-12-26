package webauth

import (
	"net/netip"
	"net/url"
	"strings"
)

// relyingParty is the domain and the origins that passkeys belong to.
type relyingParty struct {
	id      string
	origins []string
}

// relyingParty is PasskeyRelyingParty::resolve(). It is nil when the instance has no passkeys, or this address cannot have them.
func (c *Context) relyingParty() (*relyingParty, error) {
	settings, err := c.Settings()
	if err != nil || !settings.Passkeys {
		return nil, err
	}
	host := hostname(c.HostTemp)
	for _, address := range []string{settings.FQDN, Setting("APP_URL", "http://localhost")} {
		u, err := url.Parse(address)
		if err != nil || !strings.EqualFold(u.Scheme, "https") || strings.ToLower(u.Hostname()) != host {
			continue
		}
		if _, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
			continue
		}
		party := &relyingParty{host, []string{"https://" + host}}
		if u.Port() != "" {
			party.origins[0] += ":" + u.Port()
		} else if port := strings.TrimPrefix(c.HostTemp, host); port != "" && port != ":80" && port != ":443" {
			// The stored domain has no port.
			party.origins = append(party.origins, "https://"+host+port)
		}
		return party, nil
	}
	if host == "localhost" {
		return &relyingParty{host, []string{c.root()}}, nil
	}
	return nil, nil
}
