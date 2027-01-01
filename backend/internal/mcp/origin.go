package mcp

import (
	"net/url"
	"strings"
)

// allowedOrigin accepts this machine and the address of the instance.
func allowedOrigin(origin, appURL string) bool {
	origin, host := normalizeOrigin(origin)
	switch host {
	case "":
		return false
	case "localhost", "127.0.0.1", "[::1]":
		return true
	}
	app, _ := normalizeOrigin(appURL)
	return origin == app
}

func normalizeOrigin(text string) (origin, host string) {
	parts, err := url.Parse(strings.ToLower(strings.TrimSpace(text)))
	if err != nil || parts.Scheme != "http" && parts.Scheme != "https" || parts.Hostname() == "" {
		return "", ""
	}
	host = parts.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := parts.Port()
	if port == "" || port == "80" && parts.Scheme == "http" || port == "443" && parts.Scheme == "https" {
		return parts.Scheme + "://" + host, host
	}
	return parts.Scheme + "://" + host + ":" + port, host
}
