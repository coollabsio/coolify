package dns

import (
	"strings"

	"app/internal/phpvalue"
)

// LabelURLs is Application::proxyLabelUrls() for manually managed labels: the
// hosts of labelHostnames with the scheme that the proxy serves.
func LabelURLs(customLabels string) []string {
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
	secure := phpvalue.New() // host => whether one route uses HTTPS
	add := func(host string, https bool) {
		if routedHost.MatchString(host) {
			before, _ := secure.Get(host).(bool)
			secure.Set(host, before || https)
		}
	}
	routers := map[string]map[string]string{}
	var names []string
	for _, key := range values.Keys() {
		if match := traefikRouter.FindStringSubmatch(key); match != nil {
			if routers[match[1]] == nil {
				routers[match[1]] = map[string]string{}
				names = append(names, match[1])
			}
			routers[match[1]][match[2]] = values.Get(key).(string)
		}
	}
	if enabled, _ := values.Get("traefik.enable").(string); phpvalue.ASCIILower(enabled) == "false" {
		names = nil
	}
	for _, name := range names {
		https := false
		for option, value := range routers[name] {
			option = phpvalue.ASCIILower(option)
			https = https || strings.HasPrefix(option, "tls.") || option == "tls" && phpvalue.ASCIILower(value) == "true"
		}
		if rule := routers[name]["rule"]; phpvalue.Filled(rule) {
			for _, arguments := range hostRule.FindAllStringSubmatch(rule, -1) {
				for _, host := range quotedHost.FindAllStringSubmatch(arguments[2], -1) {
					add(phpvalue.ASCIILower(phpvalue.Trim(host[1])), https)
				}
			}
		}
	}
	for _, key := range values.Keys() {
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
		address := phpvalue.Trim(values.Get(key).(string))
		if !caddyAddress.MatchString(address) || !caddyPath.MatchString(path) {
			continue
		}
		for _, site := range addressBreak.Split(address, -1) {
			if site == "" {
				continue
			}
			https := !strings.HasPrefix(site, "http://") && !strings.HasSuffix(site, ":80")
			if !strings.HasPrefix(site, "http://") && !strings.HasPrefix(site, "https://") {
				site = "https://" + site
			}
			if parsed, ok := phpvalue.ParseURL(site); ok && parsed.Host != "" {
				add(phpvalue.ASCIILower(parsed.Host), https)
			}
		}
	}
	var urls []string
	for _, host := range secure.Keys() {
		scheme := "http://"
		if secure.Get(host) == true {
			scheme = "https://"
		}
		urls = append(urls, scheme+host)
	}
	return urls
}
