package webserverops

import (
	"regexp"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/proxy"
	"app/internal/sentinelreport"
	"app/internal/webauth"
	"app/internal/webservers"
)

const recommendedCaddyImage = "lucaslorentz/caddy-docker-proxy:2.13-alpine"

var (
	traefikImage     = regexp.MustCompile(`(?mi)^\s*image:\s*['"]?traefik:(v?\d+\.\d+(?:\.\d+)?|latest)['"]?\s*$`)
	configuredBranch = regexp.MustCompile(`(?mi)^\s*image:\s*['"]?traefik:v?(\d+\.\d+)(?:\.\d+)?['"]?\s*$`)
	branchOfVersion  = regexp.MustCompile(`^(\d+\.\d+)`)
	traefikRelease   = regexp.MustCompile(`^v?(\d+\.\d+)(?:\.(\d+))?\n?$`)
	caddyImage       = regexp.MustCompile(`(?:^|/)caddy-docker-proxy:(\d+)\.(\d+)`)
)

func savedProxyFile(s *webservers.Server) string {
	return apiwrite.String(s.Proxy.Get("last_saved_proxy_configuration"))
}

// traefikVersion is $server->traefikVersion(). It is empty when it is not known.
func traefikVersion(s *webservers.Server) string {
	if detected := s.Text("detected_traefik_version"); detected != "" && detected != "0" {
		return detected
	}
	if s.Proxy.Get("status") != "running" || s.PendingProxyConfiguration() {
		return ""
	}
	if match := traefikImage.FindStringSubmatch(savedProxyFile(s)); match != nil {
		return match[1]
	}
	return ""
}

// traefikPostQuantum is Server::traefikSupportsPostQuantumTls().
func traefikPostQuantum(version string) (supported, known bool) {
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

// configuredCaddyImage is $server->configuredCaddyProxyImage(). It is empty without an image.
func configuredCaddyImage(s *webservers.Server) string {
	if s.ProxyType() != proxy.Caddy {
		return ""
	}
	document, err := yaml.Parse(savedProxyFile(s), yaml.DefaultMaxAliases)
	if err != nil {
		return ""
	}
	for _, key := range []string{"services", "caddy", "image"} {
		array, _ := document.(*php.Array)
		if array == nil {
			return ""
		}
		document = array.Get(key)
	}
	image, _ := document.(string)
	return image
}

// caddyBelow tells whether the caddy-docker-proxy image is older than a version. known is false for another image.
func caddyBelow(image string, major, minor int) (below, known bool) {
	match := caddyImage.FindStringSubmatch(image)
	if match == nil {
		return false, false
	}
	a, _ := strconv.Atoi(match[1])
	b, _ := strconv.Atoi(match[2])
	return a < major || a == major && b < minor, true
}

// proxyPostQuantum is $server->proxySupportsPostQuantumTls().
func proxyPostQuantum(s *webservers.Server) (supported, known bool) {
	switch s.ProxyType() {
	case proxy.Traefik:
		return traefikPostQuantum(traefikVersion(s))
	case proxy.Caddy:
		below, known := caddyBelow(configuredCaddyImage(s), 2, 10)
		return !below && known, known
	}
	return false, false
}

func withV(version string) string {
	if version == "" || strings.HasPrefix(version, "v") {
		return version
	}
	return "v" + version
}

func orNil(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func latestTraefik(versions *apiwrite.Map, current string) string {
	if match := branchOfVersion.FindString(strings.TrimLeft(current, "v")); match != "" && versions.Get("v"+match) != nil {
		return withV(apiwrite.String(versions.Get("v" + match)))
	}
	newest := ""
	for _, branch := range versions.Keys() {
		if version := strings.TrimLeft(apiwrite.String(versions.Get(branch)), "v"); newest == "" || phpvalue.CompareVersions(version, newest) >= 0 {
			newest = version
		}
	}
	return withV(newest)
}

// usedTraefikBranch is GetProxyVersionWarnings::configuredTraefikBranch(): the release line in the file of a running proxy.
func usedTraefikBranch(s *webservers.Server, file *string) string {
	if file == nil || s.Proxy.Get("status") != "running" || s.PendingProxyConfiguration() {
		return ""
	}
	if match := configuredBranch.FindStringSubmatch(*file); match != nil {
		return match[1]
	}
	return ""
}

func outdatedInfo(s *webservers.Server) *apiwrite.Map {
	info, _ := s.Row.Get("traefik_outdated_info").(*apiwrite.Map)
	return info
}

func newerTraefikBranch(s *webservers.Server, versions *apiwrite.Map, current string, file *string) string {
	if s.ProxyType() != proxy.Traefik || current == "" || current == "latest" {
		return ""
	}
	used, info := usedTraefikBranch(s, file), outdatedInfo(s)
	running := strings.TrimLeft(current, "v")
	if strings.TrimLeft(apiwrite.String(info.Get("current")), "v") == running && info.Get("type") == "minor_upgrade" && info.Get("upgrade_target") != nil {
		target := withV(apiwrite.String(info.Get("upgrade_target")))
		if used != "" && phpvalue.CompareVersions(used, strings.TrimLeft(target, "v")) >= 0 {
			return ""
		}
		return target
	}
	branch := branchOfVersion.FindString(running)
	if branch == "" {
		return ""
	}
	newest := ""
	for _, name := range versions.Keys() {
		if name = strings.TrimLeft(name, "v"); phpvalue.CompareVersions(name, branch) > 0 && (newest == "" || phpvalue.CompareVersions(name, newest) > 0) {
			newest = name
		}
	}
	if newest == "" || used != "" && phpvalue.CompareVersions(used, newest) >= 0 {
		return ""
	}
	return "v" + newest
}

// proxyWarnings is ServerProxyController::warnings(). file is the loaded Compose file, or nil.
func proxyWarnings(c *webauth.Context, s *webservers.Server, file *string) (inertia.Props, error) {
	env, err := webservers.Environment(c)
	if err != nil {
		return nil, err
	}
	versions, err := sentinelreport.TraefikVersions(c, env)
	if err != nil {
		return nil, err
	}
	current := traefikVersion(s)
	latest := latestTraefik(versions, current)
	outdated := s.ProxyType() == proxy.Traefik && current != "" && current != "latest" && latest != "" &&
		phpvalue.CompareVersions(strings.TrimLeft(current, "v"), strings.TrimLeft(latest, "v")) < 0
	branch := newerTraefikBranch(s, versions, current, file)
	newer := ""
	if version := strings.TrimLeft(apiwrite.String(versions.Get(branch)), "v"); branch != "" && version != "" {
		newer = "v" + version
	}
	image := configuredCaddyImage(s)
	old := ""
	if below, _ := caddyBelow(image, 2, 9); below {
		old = image
	}

	supported, known := traefikPostQuantum(current)
	needs := known && !supported
	adds := func(version string) bool { supported, _ := traefikPostQuantum(version); return needs && supported }
	patch, minor := "", ""
	if outdated && adds(latest) {
		patch = latest
	} else if adds(newer) {
		minor = newer
	}
	if supported, known := proxyPostQuantum(s); !known || supported {
		image = ""
	}
	below, _ := caddyBelow(image, 2, 9)
	return inertia.P("traefikVersionForWarning", orNil(current), "latestTraefikVersion", orNil(latest), "isTraefikOutdated", outdated,
		"newerTraefikBranchAvailable", orNil(branch), "latestNewerTraefikVersion", orNil(newer), "outdatedCaddyImage", orNil(old),
		"patchPostQuantumVersion", orNil(patch), "minorPostQuantumVersion", orNil(minor), "caddyPostQuantumImage", orNil(image),
		"caddyImageBelowCurrent", below), nil
}

// clearAppliedBranch is clearAppliedTraefikBranchWarning(): the loaded file already uses the newer release line.
func clearAppliedBranch(u *apiwrite.Unit, s *webservers.Server, file string) error {
	info := outdatedInfo(s)
	used, target := usedTraefikBranch(s, &file), strings.TrimLeft(apiwrite.String(info.Get("upgrade_target")), "v")
	if info.Get("type") != "minor_upgrade" || used == "" || target == "" || phpvalue.CompareVersions(used, target) < 0 {
		return nil
	}
	_, err := u.Tx.ExecContext(u.Ctx, `UPDATE servers SET traefik_outdated_info=NULL, updated_at=$2 WHERE id=$1 AND deleted_at IS NULL
 AND traefik_outdated_info::jsonb->>'type'='minor_upgrade' AND traefik_outdated_info::jsonb->>'current'=$3 AND traefik_outdated_info::jsonb->>'upgrade_target'=$4`,
		s.ID, u.Now().UTC().Format("2006-01-02 15:04:05"), apiwrite.String(info.Get("current")), apiwrite.String(info.Get("upgrade_target")))
	return err
}
