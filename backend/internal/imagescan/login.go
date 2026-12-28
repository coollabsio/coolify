package imagescan

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

const (
	dockerHub  = "docker.io"
	readConfig = `cat "$HOME/.docker/config.json" 2>/dev/null || true`
)

var (
	urlScheme   = regexp.MustCompile(`^[a-z][a-z0-9+.-]*://`)
	base64Login = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)
)

// registryHost is DockerRegistryLogins::normalizeRegistry().
func registryHost(key string) string {
	host := urlScheme.ReplaceAllString(strings.ToLower(phpvalue.Trim(key)), "")
	host, _, _ = strings.Cut(host, "/")
	switch host {
	case "index.docker.io", "registry-1.docker.io", "registry.hub.docker.com":
		return dockerHub
	}
	return host
}

// findLogin takes the login of one registry out of a Docker config. Docker reads a credential helper first, which the
// scanner cannot use.
func findLogin(config, registry string) (login *Login, helper bool) {
	decoded, err := apiwrite.Decode([]byte(config))
	root, ok := decoded.(*apiwrite.Map)
	if err != nil || !ok {
		return nil, false
	}
	if store, ok := root.Get("credsStore").(string); ok && store != "" {
		return nil, true
	}
	if helpers, ok := root.Get("credHelpers").(*apiwrite.Map); ok {
		for _, key := range helpers.Keys() {
			if registryHost(key) == registry {
				return nil, true
			}
		}
	}
	entries, ok := root.Get("auths").(*apiwrite.Map)
	if !ok {
		return nil, false
	}
	for _, key := range entries.Keys() {
		entry, ok := entries.Get(key).(*apiwrite.Map)
		if !ok || registryHost(key) != registry {
			continue
		}
		if auth := basicAuth(entry); auth != "" {
			if registry == dockerHub {
				registry = "https://index.docker.io/v1/"
			}
			return &Login{fmt.Appendf(nil, `{"auths":{%q:{"auth":%q}}}`, registry, auth)}, false
		}
	}
	return nil, false
}

func basicAuth(entry *apiwrite.Map) string {
	if auth, _ := entry.Get("auth").(string); base64Login.MatchString(auth) {
		encoding := base64.RawStdEncoding
		if strings.HasSuffix(auth, "=") {
			encoding = base64.StdEncoding
		}
		if decoded, err := encoding.DecodeString(auth); err == nil && strings.Contains(string(decoded), ":") {
			return auth
		}
	}
	name, _ := entry.Get("username").(string)
	password, _ := entry.Get("password").(string)
	if name == "" || strings.Contains(name, ":") || password == "" {
		return ""
	}
	return base64.StdEncoding.EncodeToString([]byte(name + ":" + password))
}
