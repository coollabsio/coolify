package migrations

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
)

func rewriteWebsocketSchemesOfDomains(ctx context.Context) error {
	return rewriteWebsocketDomains(newRun(ctx))
}

var websocketScheme = regexp.MustCompile(`(?i)(^|,)([\s\v]*)ws(s?)://`)

func rewriteWebsocketDomains(r *run) error {
	rewrite := func(domains string) string {
		return websocketScheme.ReplaceAllStringFunc(domains, func(match string) string {
			parts := websocketScheme.FindStringSubmatch(match)
			if parts[3] == "" {
				return parts[1] + parts[2] + "http://"
			}
			return parts[1] + parts[2] + "https://"
		})
	}
	var walk func(list *php.Array) (changed bool)
	walk = func(list *php.Array) (changed bool) {
		for _, key := range slices.Clone(list.Keys()) {
			switch value := list.Get(key).(type) {
			case string:
				if rewritten := rewrite(value); rewritten != value {
					list.Set(key, rewritten)
					changed = true
				}
			case *php.Array:
				changed = walk(value) || changed
			}
		}
		return changed
	}
	for table, columns := range map[string][]string{
		"applications": {"fqdn", "docker_compose_domains"}, "application_previews": {"fqdn", "docker_compose_domains"}, "service_applications": {"fqdn"},
	} {
		var conditions []string
		for _, column := range columns {
			conditions = append(conditions, fmt.Sprintf(`%s ~* 'wss?:'`, column))
		}
		err := r.change(table, strings.Join(columns, " "), strings.Join(conditions, " OR "), func(item row) changes {
			c := changes{}
			if text := rewrite(item.text("fqdn")); text != item.text("fqdn") {
				c["fqdn"] = text
			}
			if domains, ok := php.DecodeJSON(item.text("docker_compose_domains")).(*php.Array); ok && walk(domains) {
				c["docker_compose_domains"] = php.EncodeJSON(domains)
			}
			return c
		})
		if err != nil {
			return err
		}
	}
	return nil
}
