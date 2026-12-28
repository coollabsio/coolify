package migrations

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/phpvalue"

	"go.laravel.com/schema"
)

func addTraefikCertificateResolverToServerSettingsTable(ctx context.Context) error {
	if err := addMissing(ctx, "server_settings", "traefik_certificate_resolver", func(table *schema.Blueprint) {
		table.String("traefik_certificate_resolver").Nullable().Default("letsencrypt")
	}); err != nil {
		return err
	}
	return findCertificateResolvers(newRun(ctx))
}

var spaces = regexp.MustCompile(`[\s\v]+`)

// findCertificateResolvers clears the resolver of the servers whose Traefik does not have "letsencrypt".
func findCertificateResolvers(r *run) error {
	return r.each("servers", "proxy", "", func(list []row) error {
		for _, server := range list {
			missing, err := hasNoLetsEncrypt(server.text("proxy"))
			if err != nil {
				r.Log("Could not check the Traefik certificate resolver of server %s.", server.text("id"))
			}
			if !missing {
				continue
			}
			if err := r.exec("UPDATE server_settings SET traefik_certificate_resolver = NULL WHERE server_id = $1::bigint AND traefik_certificate_resolver = 'letsencrypt'", server.text("id")); err != nil {
				return err
			}
		}
		return nil
	})
}

func hasNoLetsEncrypt(settings string) (bool, error) {
	server, _ := php.DecodeJSON(settings).(*php.Array)
	if strings.ToUpper(php.String(server.Get("type"))) != "TRAEFIK" || php.Blank(server.Get("last_saved_proxy_configuration")) {
		return false, nil
	}
	document, err := yaml.ParseWith(php.String(server.Get("last_saved_proxy_configuration")), yaml.ParseOptions{})
	if err != nil {
		return false, err
	}
	root, _ := document.(*php.Array)
	for _, value := range root.Array("services").Values() {
		service, _ := value.(*php.Array)
		if service == nil || !strings.Contains(php.String(service.Get("image")), "traefik") {
			continue
		}
		options := []any{}
		if list, ok := service.Get("command").(*php.Array); ok {
			options = list.Values()
		} else {
			for _, option := range spaces.Split(php.String(service.Get("command")), -1) {
				options = append(options, option)
			}
		}
		return !slices.ContainsFunc(options, func(option any) bool {
			text, _ := option.(string)
			return strings.HasPrefix(phpvalue.ASCIILower(strings.Trim(text, " \t'\"")), "--certificatesresolvers.letsencrypt.")
		}), nil
	}
	return false, nil
}
