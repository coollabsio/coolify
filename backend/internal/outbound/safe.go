package outbound

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/phpvalue"
)

// Rule is App\Rules\SafeWebhookUrl. The zero value allows only public addresses and the targets that
// the instance admin allowlisted. Loopback, link-local and cloud metadata addresses always need more.
type Rule struct {
	// TrustedHosts may resolve to a private address.
	TrustedHosts []string
	// AllowPrivate allows private, CGNAT and unique local addresses and internal host names.
	AllowPrivate bool
	// Schemes are the accepted URL schemes, http and https when empty.
	Schemes []string
	// PreferSystemDNS asks the system resolver before the custom DNS servers.
	PreferSystemDNS bool
	// DNSTimeout is the wait for each query to a custom DNS server, 5 seconds when 0.
	DNSTimeout time.Duration
}

// GitSource is SafeWebhookUrl::forGitSource(): self-hosted instances can use Git servers on a private network.
func (c *Client) GitSource() Rule { return Rule{AllowPrivate: !c.Cloud} }

// SMTPHost is SafeWebhookUrl::forSmtpHost().
func (c *Client) SMTPHost() Rule {
	return Rule{AllowPrivate: !c.Cloud, PreferSystemDNS: true, DNSTimeout: 2 * time.Second}
}

var defaultPorts = map[string]int{"https": 443, "http": 80, "sftp": 22, "ftps": 21}

// These are in ranges that private networks use, or are public, so they are blocked by address.
var cloudMetadata = prefixes("100.100.100.200/32", "168.63.129.16/32", "fd00:ec2::/32", "fd20:ce::254/128",
	"fd00:c1::a9fe:a9fe/128", "fd00:42::42/128", "fd00:a9fe:a9fe::1/128")

var specialUse = prefixes("0.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "192.0.0.0/24", "192.0.2.0/24",
	"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
	"::/128", "::1/128", "::ffff:0:0/96", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:2::/48",
	"2001:db8::/32", "2002::/16", "fc00::/7", "fe80::/10", "ff00::/8",
	// FILTER_FLAG_NO_RES_RANGE of PHP refuses IPv4-compatible addresses, but only when they are written with dots.
	"::/96")

var private = prefixes("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7")

func prefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(list))
	for i, text := range list {
		out[i] = netip.MustParsePrefix(text)
	}
	return out
}

func inAny(ip netip.Addr, list []netip.Prefix) bool {
	return slices.ContainsFunc(list, func(p netip.Prefix) bool { return p.Contains(ip) })
}

type settings struct {
	allowLocalhost bool
	allowlist      []string
	dnsServers     []netip.Addr
}

// loadSettings reads the instance settings for each request, so a change applies at once. Without a row
// or a database, nothing private is allowed.
func (c *Client) loadSettings(ctx context.Context) settings {
	var s settings
	if c.DB == nil {
		return s
	}
	var localhost sql.NullBool
	var hosts, servers sql.NullString
	err := c.DB.QueryRowContext(ctx, `SELECT webhook_allow_localhost, webhook_allowed_internal_hosts::text, custom_dns_servers FROM instance_settings WHERE id = 0`).
		Scan(&localhost, &hosts, &servers)
	if err != nil {
		return s
	}
	s.allowLocalhost = localhost.Bool
	var entries []any
	if json.Unmarshal([]byte(hosts.String), &entries) != nil {
		var text string
		if json.Unmarshal([]byte(hosts.String), &text) == nil {
			for entry := range strings.SplitSeq(text, ",") {
				entries = append(entries, entry)
			}
		}
	}
	for _, entry := range entries {
		if text, ok := entry.(string); ok {
			if text = strings.TrimRight(strings.ToLower(phpvalue.Trim(text)), "."); text != "" && text != "0" {
				s.allowlist = append(s.allowlist, text)
			}
		}
	}
	for server := range strings.SplitSeq(servers.String, ",") {
		if ip, ok := ParseIP(strings.Trim(phpvalue.Trim(server), "[]")); ok {
			s.dnsServers = append(s.dnsServers, ip)
		}
	}
	return s
}

func ParseIP(text string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(text)
	return ip, err == nil && ip.Zone() == ""
}

func (s settings) allowedHost(rule Rule, host string) bool {
	if slices.ContainsFunc(rule.TrustedHosts, func(trusted string) bool { return strings.ToLower(trusted) == host }) {
		return true
	}
	return slices.ContainsFunc(s.allowlist, func(entry string) bool { return !strings.Contains(entry, "/") && entry == host })
}

func (s settings) allowlisted(ip netip.Addr) bool {
	return slices.ContainsFunc(s.allowlist, func(entry string) bool {
		if network, bits, ok := strings.Cut(entry, "/"); ok {
			address, valid := ParseIP(network)
			length, err := strconv.ParseUint(bits, 10, 16)
			if !valid || err != nil {
				return false
			}
			prefix, err := address.Prefix(int(length))
			return err == nil && prefix.Contains(ip)
		}
		address, ok := ParseIP(entry)
		return ok && address == ip
	})
}

func (s settings) allowedIP(rule Rule, ip netip.Addr, host string) bool {
	ip = ip.Unmap()
	switch {
	case linkLocal(ip) || inAny(ip, cloudMetadata):
		return false
	case !inAny(ip, private) && !inAny(ip, specialUse):
		return true
	case ip.IsLoopback():
		return s.allowLocalhost && (s.allowedHost(rule, host) || s.allowlisted(ip))
	case inAny(ip, private):
		return rule.AllowPrivate || s.allowedHost(rule, host) || s.allowlisted(ip)
	case rule.AllowPrivate && netip.MustParsePrefix("100.64.0.0/10").Contains(ip):
		return true
	}
	return s.allowlisted(ip)
}

// linkLocal is false for an IPv4 address in IPv6 form, which changes only the message. allowedIP unmaps it first.
func linkLocal(ip netip.Addr) bool { return !ip.Is4In6() && ip.IsLinkLocalUnicast() }

func blockedHost(rule Rule, host string) bool {
	if host == "localhost" {
		return true
	}
	return !rule.AllowPrivate && (strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal"))
}

// Target is a checked URL. IPs has the addresses that a connection may use, and is empty when Host is an address.
type Target struct {
	Host string
	Port int
	IPs  []netip.Addr
}

// address returns the addresses to connect to, IPv4 first.
func (t Target) addresses() []netip.Addr {
	if ip, ok := ParseIP(t.Host); ok {
		return []netip.Addr{ip}
	}
	out := slices.Clone(t.IPs)
	slices.SortStableFunc(out, func(a, b netip.Addr) int {
		switch {
		case a.Is4() == b.Is4():
			return 0
		case a.Is4():
			return -1
		}
		return 1
	})
	return out
}

// RefusedURL tells why a request cannot go to an address.
type RefusedURL string

func (r RefusedURL) Error() string { return string(r) }

// Resolve is SafeWebhookUrl::resolveUrlForRequest(). The connection must use the returned addresses,
// so a DNS change after the check cannot send it elsewhere.
func (c *Client) Resolve(ctx context.Context, rule Rule, url string) (Target, error) {
	parsed, ok := parseURL(url)
	if !ok || strings.ContainsAny(url, "{}") {
		return Target{}, RefusedURL("Webhook URL is invalid.")
	}
	if parsed.host == "" {
		return Target{}, RefusedURL("Webhook URL host could not be resolved.")
	}
	if strings.HasSuffix(parsed.host, ".") {
		return Target{}, RefusedURL("Webhook URL host must not end with a trailing dot.")
	}
	if !slices.Contains(rule.schemes(), parsed.scheme) {
		return Target{}, RefusedURL("Webhook URL scheme is unsafe.")
	}
	host := normalizeHost(parsed.host)
	if !validHost(host) {
		return Target{}, RefusedURL("Webhook URL host is invalid.")
	}
	port := parsed.port
	if port == 0 {
		port = defaultPorts[parsed.scheme]
	}
	s := c.loadSettings(ctx)
	if ip, ok := ParseIP(host); ok {
		if !s.allowedIP(rule, ip, host) {
			return Target{}, RefusedURL("Webhook URL resolved to an unsafe IP address.")
		}
		return Target{Host: host, Port: port}, nil
	}
	ips := c.lookup(ctx, s, rule, host)
	if len(ips) == 0 {
		return Target{}, RefusedURL("Webhook URL host could not be resolved.")
	}
	for _, ip := range ips {
		if !s.allowedIP(rule, ip, host) {
			return Target{}, RefusedURL("Webhook URL resolved to an unsafe IP address.")
		}
	}
	if blockedHost(rule, host) && !s.allowedHost(rule, host) {
		return Target{}, RefusedURL("Webhook URL host is unsafe.")
	}
	return Target{host, port, ips}, nil
}

// Validate is SafeWebhookUrl::validate(). It returns the Laravel message, or "" when the URL is allowed.
// attribute is the displayed field name. settingsURL is route('settings.advanced') of the instance.
func (c *Client) Validate(ctx context.Context, rule Rule, attribute, url, settingsURL string) string {
	parsed, ok := parseURL(url)
	if !ok || strings.ContainsAny(url, "{}") {
		return "The " + attribute + " must be a valid URL."
	}
	if !slices.Contains(rule.schemes(), parsed.scheme) {
		return "The " + attribute + " must use the " + strings.Join(rule.schemes(), " or ") + " scheme."
	}
	if strings.HasSuffix(parsed.host, ".") {
		return "The " + attribute + " host must not end with a trailing dot."
	}
	host := normalizeHost(parsed.host)
	if !validHost(host) {
		return "The " + attribute + " must contain a valid host."
	}
	privateTarget := fmt.Sprintf("The %s points to a local or private address that is not allowed. Configure allowed internal targets: %s#endpoint-section", attribute, settingsURL)
	s := c.loadSettings(ctx)
	if blockedHost(rule, host) && !s.allowedHost(rule, host) {
		return privateTarget
	}
	verb, ips := "must not resolve to a link-local address.", []netip.Addr(nil)
	if ip, ok := ParseIP(host); ok {
		verb, ips = "must not point to link-local addresses.", []netip.Addr{ip}
	} else if ips = c.lookup(ctx, s, rule, host); len(ips) == 0 {
		return "The " + attribute + " host could not be resolved."
	}
	for _, ip := range ips {
		if s.allowedIP(rule, ip, host) {
			continue
		}
		if linkLocal(ip) {
			return "The " + attribute + " " + verb
		}
		return privateTarget
	}
	return ""
}

func (r Rule) schemes() []string {
	if len(r.Schemes) == 0 {
		return []string{"http", "https"}
	}
	return r.Schemes
}

func normalizeHost(host string) string {
	host = strings.ToLower(host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	return strings.TrimRight(host, ".")
}

var hostLabel = regexp.MustCompile(`^[A-Za-z0-9_](?:[A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?$`)

func validHost(host string) bool {
	if _, ok := ParseIP(host); ok {
		return true
	}
	if host == "" || len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func (c *Client) lookup(ctx context.Context, s settings, rule Rule, host string) []netip.Addr {
	if c.LookupHost != nil {
		return c.LookupHost(host)
	}
	if host == "localhost" {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.IPv6Loopback()}
	}
	system := func() []netip.Addr { return query(ctx, net.DefaultResolver, host, 10*time.Second) }
	custom := func() []netip.Addr {
		timeout := rule.DNSTimeout
		if timeout == 0 {
			timeout = 5 * time.Second
		}
		var ips []netip.Addr
		for _, server := range s.dnsServers {
			resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort(server.String(), "53"))
			}}
			// The dot keeps the search domains of this machine out of the query.
			for _, ip := range query(ctx, resolver, host+".", timeout) {
				if !slices.Contains(ips, ip) {
					ips = append(ips, ip)
				}
			}
		}
		return ips
	}
	first, second := custom, system
	if rule.PreferSystemDNS {
		first, second = system, custom
	}
	if ips := first(); len(ips) > 0 {
		return ips
	}
	return second()
}

func query(ctx context.Context, resolver *net.Resolver, host string, timeout time.Duration) []netip.Addr {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	found, err := resolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil
	}
	ips := make([]netip.Addr, 0, len(found))
	for _, ip := range found {
		if ip = ip.Unmap(); ip.Zone() == "" && !slices.Contains(ips, ip) {
			ips = append(ips, ip)
		}
	}
	return ips
}

type urlParts struct {
	scheme, host string
	port         int
}

var (
	urlPattern   = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*)://([^/?#]+)`)
	hostlessURL  = regexp.MustCompile(`^(mailto:|news:|file:///)`)
	urlCharacter = regexp.MustCompile("^[A-Za-z0-9$\\-_.+!*'(),{}|\\\\^~\\[\\]`<>#%\";/?:@&=]*$")
	userInfo     = regexp.MustCompile(`^(?:[A-Za-z0-9\-._~!$&'()*+,;=:]|%[0-9A-Fa-f]{2})*$`)
)

// parseURL accepts what FILTER_VALIDATE_URL accepts. The host is empty for mailto, news and file URLs.
func parseURL(url string) (urlParts, bool) {
	if !urlCharacter.MatchString(url) {
		return urlParts{}, false
	}
	if scheme := hostlessURL.FindStringSubmatch(url); scheme != nil {
		return urlParts{scheme: strings.TrimRight(scheme[1], ":/")}, true
	}
	match := urlPattern.FindStringSubmatch(url)
	if match == nil {
		return urlParts{}, false
	}
	parts := urlParts{scheme: strings.ToLower(match[1])}
	authority := match[2]
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		if !userInfo.MatchString(authority[:at]) {
			return urlParts{}, false
		}
		authority = authority[at+1:]
	}
	parts.host = authority
	if colon := strings.LastIndexByte(authority, ':'); colon >= 0 && !strings.HasSuffix(authority, "]") {
		parts.host = authority[:colon]
		if text := authority[colon+1:]; text != "" {
			port, err := strconv.ParseUint(text, 10, 16)
			if err != nil || len(text) > 5 {
				return urlParts{}, false
			}
			parts.port = int(port)
		}
	}
	if parts.host == "" {
		return urlParts{}, false
	}
	if parts.scheme != "http" && parts.scheme != "https" {
		return parts, true
	}
	if strings.HasPrefix(parts.host, "[") && strings.HasSuffix(parts.host, "]") {
		ip, ok := ParseIP(parts.host[1 : len(parts.host)-1])
		return parts, ok && ip.Is6()
	}
	return parts, validDomain(parts.host)
}

func alphanumeric(char byte) bool {
	return char >= '0' && char <= '9' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z'
}

func validDomain(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if label == "" || len(label) > 63 || !alphanumeric(label[0]) || !alphanumeric(label[len(label)-1]) {
			return false
		}
		for i := range len(label) {
			if label[i] != '-' && !alphanumeric(label[i]) {
				return false
			}
		}
	}
	return true
}

// RedactURL keeps only the scheme, the host and the port, for logs and errors.
func RedactURL(url string) string {
	parts, ok := parseURL(url)
	if !ok {
		return "[invalid-url]"
	}
	if parts.port != 0 {
		return fmt.Sprintf("%s://%s:%d", parts.scheme, strings.ToLower(parts.host), parts.port)
	}
	return parts.scheme + "://" + strings.ToLower(parts.host)
}
