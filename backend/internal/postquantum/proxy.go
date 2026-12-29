package postquantum

import (
	"regexp"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/phpvalue"
	"app/models"
)

var (
	traefikImage   = regexp.MustCompile(`(?mi)^\s*image:\s*['"]?traefik:(v?\d+\.\d+(?:\.\d+)?|latest)['"]?\s*$`)
	traefikRelease = regexp.MustCompile(`^v?(\d+\.\d+)(?:\.(\d+))?\n?$`)
	caddyImage     = regexp.MustCompile(`(?:^|/)caddy-docker-proxy:(\d+)\.(\d+)`)
)

// Proxy is the proxy of a server.
type Proxy struct {
	// Label is PostQuantum::proxyLabel(). It is empty without a proxy.
	Label string
	// Supported tells whether the proxy has a post quantum key exchange, when Known.
	Supported, Known bool
}

// ProxyOf reads the version of the proxy of a server. server can be nil.
func ProxyOf(server *models.Server) Proxy {
	if server == nil {
		return Proxy{}
	}
	saved, _ := server.Proxy.Decode().(*apiwrite.Map)
	switch apiwrite.String(saved.Get("type")) {
	case "TRAEFIK":
		version := traefikVersion(server, saved)
		p := Proxy{Label: "Traefik"}
		p.Supported, p.Known = TraefikSupports(version)
		if version = strings.TrimLeft(version, "v"); version == "latest" {
			p.Label = "Traefik latest"
		} else if version != "" {
			p.Label = "Traefik v" + version
		}
		return p
	case "CADDY":
		p := Proxy{Label: savedCaddyImage(saved)}
		if match := caddyImage.FindStringSubmatch(p.Label); match != nil {
			major, _ := strconv.Atoi(match[1])
			minor, _ := strconv.Atoi(match[2])
			p.Known, p.Supported = true, major > 2 || major == 2 && minor >= 10
		}
		if p.Label == "" {
			p.Label = "Caddy"
		}
		return p
	}
	return Proxy{}
}

// traefikVersion is Server::traefikVersion(). It is empty when the version is not known.
func traefikVersion(server *models.Server, saved *apiwrite.Map) string {
	if detected := phpvalue.OrEmpty(server.DetectedTraefikVersion); detected != "" && detected != "0" {
		return detected
	}
	if saved.Get("status") != "running" || pending(saved) {
		return ""
	}
	text, _ := saved.Get("last_saved_proxy_configuration").(string)
	return first(traefikImage, text)
}

// pending is the rest of Server::hasPendingProxyConfiguration() for a running proxy.
func pending(saved *apiwrite.Map) bool {
	want, applied := saved.Get("last_saved_settings"), saved.Get("last_applied_settings")
	return apiwrite.Bool(saved.Get("certificates_restart_required")) ||
		!apiwrite.Blank(want) && !apiwrite.Blank(applied) && apiwrite.String(want) != apiwrite.String(applied)
}

// TraefikSupports is Server::traefikSupportsPostQuantumTls().
func TraefikSupports(version string) (supported, known bool) {
	match := traefikRelease.FindStringSubmatch(version)
	if match == nil {
		return false, false
	}
	minimum := map[string]string{"2.11": "2.11.26", "3.4": "3.4.2"}[match[1]]
	if minimum == "" {
		return phpvalue.CompareVersions(match[1], "3.4") > 0, true
	}
	return match[2] == "" || phpvalue.CompareVersions(match[1]+"."+match[2], minimum) >= 0, true
}

func savedCaddyImage(saved *apiwrite.Map) string {
	document, err := compose.ParseDocument(apiwrite.String(saved.Get("last_saved_proxy_configuration")))
	if err != nil {
		return ""
	}
	for _, key := range []string{"services", "caddy", "image"} {
		values, _ := document.(*php.Array)
		if values == nil {
			return ""
		}
		document = values.Get(key)
	}
	image, _ := document.(string)
	return image
}
