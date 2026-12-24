package webresource

import (
	"encoding/base64"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// Recommendations of ApplicationRecommendation, in its order.
const (
	useBuildSecrets = "use-build-secrets"
	useRailpack     = "use-railpack"
	useProxyRetry   = "use-proxy-retry"
)

// recommendations are ApplicationRecommendation::openFor() and dismissedFor().
func (p *Page) recommendations() (open, dismissed []string, err error) {
	settings, err := p.Settings()
	if err != nil || settings == nil {
		return nil, nil, err
	}
	hidden, _ := settings.Get("dismissed_recommendations").([]any)
	for _, name := range []string{useBuildSecrets, useRailpack, useProxyRetry} {
		wanted, err := p.recommends(name)
		switch {
		case err != nil:
			return nil, nil, err
		case !wanted:
		case slices.Contains(hidden, any(name)):
			dismissed = append(dismissed, name)
		default:
			open = append(open, name)
		}
	}
	return open, dismissed, nil
}

func (p *Page) recommends(name string) (bool, error) {
	pack, settings := p.Record.Text("build_pack"), p.settings
	switch name {
	case useBuildSecrets:
		if !slices.Contains([]string{"dockerfile", "nixpacks", "dockercompose"}, pack) || apiwrite.Bool(settings.Raw("use_build_secrets")) ||
			pack == "dockercompose" && apiwrite.Bool(settings.Raw("is_raw_compose_deployment_enabled")) {
			return false, nil
		}
		return p.Unit.Exists(`environment_variables WHERE resourceable_type=$1 AND resourceable_id=$2 AND is_buildtime
 AND key NOT LIKE 'NIXPACKS_%' AND key NOT LIKE 'RAILPACK_%'`, p.Record.Model.Class, p.Record.ID())
	case useRailpack:
		return pack == "nixpacks", nil
	}
	labels := p.Record.Text("custom_labels")
	if pack == "dockercompose" || !phpvalue.Filled(p.Record.Text("fqdn")) || !phpvalue.Filled(labels) || !apiwrite.Bool(settings.Raw("is_container_label_readonly_enabled")) {
		return false, nil
	}
	host, err := p.Host()
	if err != nil || host == nil || host.Proxy != "TRAEFIK" && host.Proxy != "CADDY" {
		return false, err
	}
	labels = decodeBase64(labels)
	return !strings.Contains(labels, "traefik.http.middlewares.retry-"+p.Record.UUID()+".retry.attempts=") &&
		!strings.Contains(labels, "_reverse_proxy.lb_try_duration="), nil
}

// decodeBase64 is base64_decode(): it skips every character outside the alphabet.
func decodeBase64(text string) string {
	kept := strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '+' || r == '/' {
			return r
		}
		return -1
	}, text)
	if len(kept)%4 == 1 {
		kept = kept[:len(kept)-1]
	}
	out, _ := base64.RawStdEncoding.DecodeString(kept)
	return string(out)
}
