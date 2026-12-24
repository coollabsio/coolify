package dns

import (
	"encoding/base64"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"app/internal/phpvalue"
)

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// Normalize is strtolower(rtrim($hostname, '.')).
func Normalize(hostname string) string { return asciiLower(strings.TrimRight(hostname, ".")) }

// Hostnames is ManagedDnsRecordCleanup::hostnamesOf(): the hosts in a list of
// URLs (fqdn) and in the domains per Compose service (docker_compose_domains).
func Hostnames(fqdn, composeDomains string) []string {
	urls := strings.Split(fqdn, ",")
	add := func(service any) {
		if entry, ok := service.(*phpvalue.Map); ok {
			domain, _ := entry.Get("domain").(string)
			urls = append(urls, strings.Split(domain, ",")...)
		}
	}
	domains, _ := phpvalue.Decode([]byte(composeDomains))
	switch services := domains.(type) {
	case *phpvalue.Map:
		for _, key := range services.Keys() {
			add(services.Get(key))
		}
	case []any:
		for _, service := range services {
			add(service)
		}
	}
	names := []string{}
	for _, url := range urls {
		url = phpvalue.Trim(url)
		if url == "" || url == "0" {
			continue
		}
		if !strings.Contains(url, "://") {
			url = "http://" + url
		}
		if parsed, ok := phpvalue.ParseURL(url); ok && parsed.Host != "" {
			if name := Normalize(parsed.Host); !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	return names
}

var (
	lineBreak     = regexp.MustCompile(`\r\n|\n|\r`)
	traefikRouter = regexp.MustCompile(`^traefik\.http\.routers\.([A-Za-z0-9_-]+)\.(.+)\n?$`)
	hostRule      = regexp.MustCompile(`(?i)(^|[^A-Za-z])Host\(([^)]*)\)`)
	quotedHost    = regexp.MustCompile("[`\"']([^`\"']+)[`\"']")
	caddySite     = regexp.MustCompile(`^caddy(_\d+)?\n?$`)
	caddyAddress  = regexp.MustCompile(`^[A-Za-z0-9.*:/_\[\], -]+\n?$`)
	caddyPath     = regexp.MustCompile(`^/[A-Za-z0-9/._~%*-]*\n?$`)
	addressBreak  = regexp.MustCompile(`[\s\v,]+`)
	routedHost    = regexp.MustCompile(`^[a-z0-9*][a-z0-9.*-]*\n?$`)
)

// labelHostnames are the hosts that manually managed container labels route:
// the hosts of Application::proxyLabelUrls(). A DNS record for them is in use.
func labelHostnames(customLabels string) []string {
	if !phpvalue.Filled(customLabels) {
		return nil
	}
	labels, ok := DecodeLabels(customLabels)
	if !ok {
		labels = customLabels
	}
	values := phpvalue.New()
	for _, label := range lineBreak.Split(labels, -1) {
		label = phpvalue.Trim(label)
		if key, value, found := strings.Cut(label, "="); found && !strings.HasPrefix(label, "#") {
			values.Set(phpvalue.Trim(key), value)
		}
	}
	var hosts []string
	add := func(host string) {
		if routedHost.MatchString(host) {
			if parsed, ok := phpvalue.ParseURL("https://" + host); ok && parsed.Host != "" {
				hosts = append(hosts, Normalize(parsed.Host))
			}
		}
	}
	enabled, _ := values.Get("traefik.enable").(string)
	for _, key := range values.Keys() {
		value := values.Get(key).(string)
		if match := traefikRouter.FindStringSubmatch(key); match != nil && match[2] == "rule" && asciiLower(enabled) != "false" {
			for _, rule := range hostRule.FindAllStringSubmatch(value, -1) {
				for _, host := range quotedHost.FindAllStringSubmatch(rule[2], -1) {
					add(asciiLower(phpvalue.Trim(host[1])))
				}
			}
		}
		if !caddySite.MatchString(key) {
			continue
		}
		path, ok := values.Get(key + ".handle_path").(string)
		if !ok {
			path, _ = values.Get(key + ".handle").(string)
		}
		if path = phpvalue.Trim(path); path == "" || path == "0" {
			path = "/*"
		}
		address := phpvalue.Trim(value)
		if !caddyAddress.MatchString(address) || !caddyPath.MatchString(path) {
			continue
		}
		for _, site := range addressBreak.Split(address, -1) {
			if site == "" {
				continue
			}
			if !strings.HasPrefix(site, "http://") && !strings.HasPrefix(site, "https://") {
				site = "https://" + site
			}
			if parsed, ok := phpvalue.ParseURL(site); ok {
				add(asciiLower(parsed.Host))
			}
		}
	}
	return hosts
}

// DecodeLabels is decodeBase64EncodedLabels(). Labels can be encoded twice.
func DecodeLabels(value string) (string, bool) {
	decoded, ok := strictBase64(value)
	if !ok {
		return "", false
	}
	labels := decoded
	for decoded != "" {
		next, ok := strictBase64(decoded)
		if !ok {
			break
		}
		decoded = next
		if utf8.ValidString(decoded) && !slices.ContainsFunc(lineBreak.Split(decoded, -1), func(line string) bool {
			return line != "" && strings.IndexByte(line, '=') < 1
		}) {
			labels = decoded
		}
	}
	return labels, utf8.ValidString(labels)
}

func strictBase64(value string) (string, bool) {
	decoded, err := base64.StdEncoding.DecodeString(value)
	return string(decoded), err == nil && base64.StdEncoding.EncodeToString(decoded) == value
}
