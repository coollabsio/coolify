package compose

import (
	"net/netip"
	"strconv"
	"strings"

	"app/internal/compose/php"
)

// ApplicationRoutes holds what the proxy labels of an application without a
// Compose file depend on (generateLabelsApplication()).
type ApplicationRoutes struct {
	UUID                string   // with the suffix of a preview
	Domains             string   // fqdn, "" for a preview without a domain
	Noindex             []string // noindex_domains, or all domains of a preview
	PortOverrides       *php.Array
	Port                string // first exposed port
	ForceHTTPS          bool
	PermanentRedirect   bool
	Gzip                bool
	StripPrefix         bool
	Redirect            string
	CertificateResolver string
	Network             string // network of the destination
	Analytics           bool
	LogAppend           bool
	IPAllowlist         string
	Retry               bool // not for a preview
	TraefikBalancer     []Option
	CaddyBalancer       []Option
	BasicAuth           *BasicAuth
	Traefik, Caddy      bool // the proxies that get labels
}

// Option is one load balancer option in the order of PHP.
type Option struct{ Name, Value string }

// BasicAuth holds the password hash for each proxy.
type BasicAuth struct {
	Username, TraefikHash, CaddyHash string
	Argon2id, Directive              bool // Directive: basic_auth instead of basicauth
}

type applicationRoute struct {
	network   string
	allowlist []string
	retry     bool
	traefik   []Option
	caddy     []Option
	basicAuth *BasicAuth
}

// ApplicationLabels is generateLabelsApplication().
func ApplicationLabels(a ApplicationRoutes) []string {
	route := proxyRoute{
		uuid: a.UUID, domains: strings.Split(a.Domains, ","), noindex: a.Noindex, portOverrides: a.PortOverrides,
		forceHTTPS: a.ForceHTTPS, permanentRedirect: a.PermanentRedirect, gzip: a.Gzip, stripPrefix: a.StripPrefix,
		redirect: a.Redirect, certificateResolver: a.CertificateResolver, analytics: a.Analytics, logAppend: a.LogAppend,
		application: &applicationRoute{
			network: a.Network, allowlist: validAllowlist(a.IPAllowlist), retry: a.Retry,
			traefik: a.TraefikBalancer, caddy: a.CaddyBalancer, basicAuth: a.BasicAuth,
		},
	}
	if a.Domains == "" {
		route.domains = nil
	}
	if a.Port != "" {
		port := php.Int(a.Port)
		route.port = &port
	}
	labels := php.NewArray()
	if a.Traefik {
		labels = labels.Merge(route.traefikLabels(php.NewArray()))
	}
	if a.Caddy {
		labels = labels.Merge(route.caddyLabels())
	}
	var out []string
	for _, label := range labels.Values() {
		out = append(out, php.String(label))
	}
	return out
}

// AllowlistEntries is ValidIpAllowlist::entries().
func AllowlistEntries(value string) []string {
	return unique(strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune(" \t\n\r\v\f,", r) }))
}

// ValidAllowlistEntry is ValidIpAllowlist::isValidEntry().
func ValidAllowlistEntry(entry string) bool {
	host, prefix, found := strings.Cut(entry, "/")
	addr, err := netip.ParseAddr(host)
	if err != nil || addr.Zone() != "" {
		return false
	}
	if !found {
		return true
	}
	limit := 32
	if strings.Contains(host, ":") {
		limit = 128
	}
	if prefix == "" || strings.ContainsFunc(prefix, func(r rune) bool { return r < '0' || r > '9' }) {
		return false
	}
	bits, err := strconv.Atoi(prefix)
	return err == nil && bits <= limit
}

func validAllowlist(value string) []string {
	var out []string
	for _, entry := range AllowlistEntries(value) {
		if ValidAllowlistEntry(entry) {
			out = append(out, entry)
		}
	}
	return out
}

func (a *applicationRoute) hasBasicAuth() bool { return a != nil && a.basicAuth != nil }

func (a *applicationRoute) allowlistMiddleware(uuid string) []string {
	if a == nil || len(a.allowlist) == 0 {
		return nil
	}
	return []string{"ip-allowlist-" + uuid}
}

// traefikMiddlewares declares the middlewares that all routers of the
// application share, and returns the ones that run last.
func (a *applicationRoute) traefikMiddlewares(labels *php.Array, uuid string) []string {
	const middlewares = "traefik.http.middlewares."
	if a.basicAuth != nil {
		labels.Append(middlewares + "http-basic-auth-" + uuid + ".basicauth.users=" + a.basicAuth.Username + ":" + a.basicAuth.TraefikHash)
	}
	if len(a.allowlist) > 0 {
		labels.Append(middlewares + "ip-allowlist-" + uuid + ".ipallowlist.sourcerange=" + strings.Join(a.allowlist, ","))
	}
	if !a.retry {
		return nil
	}
	labels.Append(middlewares + "retry-" + uuid + ".retry.attempts=5")
	return []string{"retry-" + uuid}
}

func (a *applicationRoute) traefikLoadBalancer(router string) []string {
	var labels []string
	sticky := false
	for _, option := range a.traefik {
		sticky = sticky || option.Name == "sticky.cookie"
		labels = append(labels, "traefik.http.services."+router+".loadbalancer."+option.Name+"="+option.Value)
	}
	if sticky && strings.HasPrefix(router, "https-") {
		labels = append(labels, "traefik.http.services."+router+".loadbalancer.sticky.cookie.secure=true")
	}
	return labels
}

func (a *applicationRoute) caddyUpstream(add func(...string), site, handle, index string) {
	upstream := handle + "." + index + "_reverse_proxy."
	if a.retry {
		add(upstream, "lb_try_duration=5s")
	}
	for _, option := range a.caddy {
		add(upstream, option.Name, "=", option.Value)
	}
	if len(a.allowlist) > 0 {
		add(site, ".@ip_not_allowed=not remote_ip ", strings.Join(a.allowlist, " "))
		add(handle, ".", index, "_respond=@ip_not_allowed 403")
	}
}

func (a *applicationRoute) caddyBasicAuth(add func(...string), site string) {
	if a.basicAuth == nil {
		return
	}
	directive := ".basicauth"
	if a.basicAuth.Directive {
		directive = ".basic_auth"
	}
	if a.basicAuth.Argon2id {
		add(site, directive, "=argon2id")
	}
	add(site, directive, ".", a.basicAuth.Username, `="`, a.basicAuth.CaddyHash, `"`)
}

// The domain functions below are shared with the rules and models of
// applications and services.

// NormalizeDomain is ValidationPatterns::normalizeApplicationDomainUrl().
func NormalizeDomain(domain string) string { return normalizeDomain(domain) }

// ValidDomain is ValidationPatterns::isValidApplicationDomainUrl().
func ValidDomain(domain string) bool { return isValidDomain(domain) }

// DomainList is ValidationPatterns::applicationDomainList().
func DomainList(domains *string) []string { return domainList(domains) }

// NormalizeDomainPorts is DomainPortOverrides::normalize().
func NormalizeDomainPorts(domains *string, overrides *php.Array) (*string, *php.Array) {
	return normalizePorts(domains, overrides)
}

// DomainWithoutPort is DomainPortOverrides::withoutPort().
func DomainWithoutPort(domain string) string { return withoutPort(domain) }

// WWWCounterpart adds or removes "www." of a domain.
func WWWCounterpart(domain string) string { return wwwCounterpart(domain) }

// KeepNoindex is HasNoindexDomains::setNoindexDomains() for the current domains of the resource.
func KeepNoindex(noindex, current []string) []string { return keepNoindex(noindex, current) }

// ComposeDomains lists the domains in docker_compose_domains.
func ComposeDomains(domains *string) []string {
	var out []string
	for _, entry := range decodeDomains(domains).Values() {
		out = append(out, domainList(domainEntry(entry))...)
	}
	return out
}

// GenerateURL is generateUrl().
func (s *Server) GenerateURL(prefix string) string { return s.generateURL(prefix, false) }
