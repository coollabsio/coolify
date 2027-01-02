package domains

import (
	"net/netip"
	"strings"

	"app/internal/compose"
)

// RedirectPairs appends one missing counterpart per host, including generated hosts.
func RedirectPairs(urls []string) []string {
	known := map[string]bool{}
	for _, url := range urls {
		known[strings.ToLower(compose.SplitDomain(url).Host)] = true
	}
	paired := urls
	for _, url := range urls {
		p := compose.SplitDomain(url)
		host := strings.ToLower(p.Host)
		if _, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil || host == "" || host == "localhost" {
			continue
		}
		if strings.HasPrefix(host, "www.") {
			p.Host = p.Host[4:]
		} else {
			p.Host = "www." + p.Host
		}
		key := strings.ToLower(p.Host)
		if key != "" && !known[key] {
			known[key] = true
			paired = append(paired, p.String())
		}
	}
	return paired
}

// MissingRedirectMessage is DomainUrls::missingRedirectDomainMessage.
func MissingRedirectMessage(urls []string, target string) string {
	var www, other bool
	for _, url := range urls {
		host := strings.ToLower(compose.SplitDomain(url).Host)
		if strings.HasPrefix(host, "www.") {
			www = true
		} else if host != "" {
			other = true
		}
	}
	if www && other {
		return ""
	}
	missing := "www"
	if www {
		missing = "non-www"
	}
	hint := "DNS validation failed. Check your DNS records."
	if address := strings.Trim(target, "[]"); address != "" {
		kind := "A"
		if ip, err := netip.ParseAddr(address); err == nil && ip.Is6() {
			kind = "AAAA"
		}
		hint = "Required DNS record type " + kind + " pointing to " + address
	}
	return "Redirect requires both www and non-www domains, but the " + missing + " host could not be added automatically (e.g. only IP/sslip hosts).<br><br>Please add the " + missing + " domain manually (" + hint + ")."
}
