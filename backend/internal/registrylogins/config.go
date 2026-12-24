// Package registrylogins reads, tests, and changes the Docker registry logins of a server.
package registrylogins

import (
	"encoding/base64"
	"regexp"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
)

const (
	DockerHub = "docker.io"
	Pattern   = `^(?:[a-z0-9]([a-z0-9.-]*[a-z0-9])?|\[[0-9a-f:.]+\])(:[0-9]{1,5})?$`
	Hint      = "Enter a registry host, for example ghcr.io or registry.example.com:5000."
	phpTrim   = " \t\n\r\x00\v"
)

var (
	valid     = regexp.MustCompile(Pattern)
	urlScheme = regexp.MustCompile(`^[a-z][a-z0-9+.-]*://`)
)

// Normalize turns a config key such as "https://index.docker.io/v1/" into a registry host.
func Normalize(key string) string {
	host := urlScheme.ReplaceAllString(lower(strings.Trim(key, phpTrim)), "")
	host, _, _ = strings.Cut(host, "/")
	switch host {
	case "index.docker.io", "registry-1.docker.io", "registry.hub.docker.com":
		return DockerHub
	}
	return host
}

// Valid tells whether a normalized name is a registry host.
func Valid(registry string) bool { return valid.MatchString(registry) }

// lower is strtolower(), which changes only ASCII letters.
func lower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// fromImage follows the rule of Docker: the first path part is a registry
// only if it has a dot or a port, or is "localhost".
func fromImage(image string) string {
	first, _, found := strings.Cut(strings.Trim(image, phpTrim), "/")
	if found && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return Normalize(first)
	}
	return DockerHub
}

type Login struct{ Source, Username any }

// saved is DockerRegistryLogins::parseConfig(). Only names and usernames leave it, because the file holds credentials.
func saved(config string) map[string]Login {
	logins := map[string]Login{}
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
			registry := Normalize(key)
			if _, known := logins[registry]; known || !valid.MatchString(registry) {
				continue
			}
			login := Login{Source: source}
			if entry, ok := entries.Get(key).(*apiwrite.Map); ok && source == "auths" {
				login.Username = savedUsername(entry)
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
