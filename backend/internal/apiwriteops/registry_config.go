package apiwriteops

import (
	"encoding/base64"
	"regexp"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
)

const (
	dockerHub       = "docker.io"
	registryPattern = `^(?:[a-z0-9]([a-z0-9.-]*[a-z0-9])?|\[[0-9a-f:.]+\])(:[0-9]{1,5})?$`
	registryHint    = "Enter a registry host, for example ghcr.io or registry.example.com:5000."
	phpTrim         = " \t\n\r\x00\v"
)

var (
	validRegistry = regexp.MustCompile(registryPattern)
	urlScheme     = regexp.MustCompile(`^[a-z][a-z0-9+.-]*://`)
)

// normalizeRegistry turns a config key such as "https://index.docker.io/v1/" into a registry host.
func normalizeRegistry(key string) string {
	host := urlScheme.ReplaceAllString(lower(strings.Trim(key, phpTrim)), "")
	host, _, _ = strings.Cut(host, "/")
	switch host {
	case "index.docker.io", "registry-1.docker.io", "registry.hub.docker.com":
		return dockerHub
	}
	return host
}

// lower is strtolower(), which changes only ASCII letters.
func lower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// registryFromImage follows the rule of Docker: the first path part is a registry
// only if it has a dot or a port, or is "localhost".
func registryFromImage(image string) string {
	first, _, found := strings.Cut(strings.Trim(image, phpTrim), "/")
	if found && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return normalizeRegistry(first)
	}
	return dockerHub
}

type registryLogin struct{ source, username any }

// savedLogins is DockerRegistryLogins::parseConfig(). Only names and usernames leave it, because the file holds credentials.
func savedLogins(config string) map[string]registryLogin {
	logins := map[string]registryLogin{}
	decoded, err := apiwrite.Decode([]byte(config))
	root, ok := decoded.(*apiwrite.Map)
	if err != nil || !ok {
		return logins
	}
	for _, source := range []string{"auths", "credHelpers"} {
		entries, ok := root.Get(source).(*apiwrite.Map)
		if !ok {
			continue
		}
		for _, key := range entries.Keys() {
			registry := normalizeRegistry(key)
			if _, known := logins[registry]; known || !validRegistry.MatchString(registry) {
				continue
			}
			login := registryLogin{source: source}
			if entry, ok := entries.Get(key).(*apiwrite.Map); ok && source == "auths" {
				login.username = savedUsername(entry)
			}
			logins[registry] = login
		}
	}
	return logins
}

// savedUsername keeps the username part of the base64 "username:password".
func savedUsername(entry *apiwrite.Map) any {
	if name, ok := entry.Get("username").(string); ok && name != "" {
		return name
	}
	auth, _ := entry.Get("auth").(string)
	decoded, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(auth, "="))
	name, _, found := strings.Cut(string(decoded), ":")
	if err != nil || !found || name == "" || !utf8.ValidString(name) {
		return nil
	}
	return name
}
