// Package defaultredirect builds the catch-all proxy file of a server, and finds servers with an older one. It ports
// Server::defaultRedirectConfiguration() and Server::claimOutdatedDefaultRedirectRefresh().
package defaultredirect

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/phpvalue"
	"app/internal/serverstate"
)

const errorPageContainer = "coolify-proxy-error-pages"

// ClaimRefresh returns the hash of the current file when the server has another one. It claims the refresh for 10
// minutes. Otherwise it returns "".
func ClaimRefresh(ctx context.Context, env *serverstate.Env, server *serverstate.Server) (string, error) {
	kind := server.ProxyType()
	if server.Proxy.Get("unknown_host_status") == nil || kind != "TRAEFIK" && kind != "CADDY" {
		return "", nil
	}
	if claimed, err := env.Cache.Add(ctx, "default-redirect-check:"+server.UUID, "1", time.Minute); err != nil || !claimed {
		return "", err
	}
	contents := ""
	if server.Proxy.Get("redirect_enabled") != false {
		var err error
		if contents, _, err = Configuration(ctx, env, server); err != nil {
			return "", err
		}
	}
	sum := md5.Sum([]byte(contents))
	hash := hex.EncodeToString(sum[:])
	if server.Proxy.Get("default_redirect_hash") == hash {
		return "", nil
	}
	claimed, err := env.Cache.Add(ctx, "default-redirect-refresh:"+server.UUID+":"+hash, "1", 10*time.Minute)
	if err != nil || !claimed {
		return "", err
	}
	return hash, nil
}

// Configuration is the catch-all file without the banner. found is false when the server needs no file.
func Configuration(ctx context.Context, env *serverstate.Env, server *serverstate.Server) (contents string, found bool, err error) {
	redirect := server.Proxy.Get("redirect_url")
	hasRedirect := !apiwrite.Blank(redirect)
	status := 503
	if apiwrite.Int(server.Proxy.Get("unknown_host_status")) == 404 {
		status = 404
	}
	errorPage := !server.IsSwarm() && server.Proxy.Get("redirect_enabled") != false && !hasRedirect
	var hosts []string
	if !hasRedirect && status != 503 && !server.IsSwarm() {
		if hosts, err = resourceHosts(ctx, env, server.ID); err != nil {
			return "", false, err
		}
	}
	if server.ProxyType() == "CADDY" {
		return caddy(apiwrite.String(redirect), hasRedirect, errorPage, status, hosts), true, nil
	}
	var version, resolver string
	err = env.DB.QueryRowContext(ctx, `SELECT coalesce(s.detected_traefik_version, ''), coalesce(t.traefik_certificate_resolver, '') FROM servers s JOIN server_settings t ON t.server_id = s.id
		WHERE s.id = $1 ORDER BY t.id LIMIT 1`, server.ID).Scan(&version, &resolver)
	if err != nil {
		return "", false, err
	}
	contents, found = traefik(apiwrite.String(redirect), hasRedirect, errorPage, server.IsSwarm(), status, hosts, strings.TrimLeft(version, "v"), resolver)
	return contents, found, nil
}

func caddy(redirect string, hasRedirect, errorPage bool, status int, hosts []string) string {
	if hasRedirect {
		return ":80, :443 {\n   redir " + redirect + "\n}"
	}
	respond := func(status int) string {
		if errorPage {
			return fmt.Sprintf("reverse_proxy %s:80 {\n            method GET\n            rewrite /cgi-bin/%d\n        }", errorPageContainer, status)
		}
		return fmt.Sprintf("respond %d", status)
	}
	resources := ""
	if len(hosts) > 0 {
		resources = "    @resources host " + strings.Join(hosts, " ") + "\n    handle @resources {\n        " + respond(503) + "\n    }\n"
	}
	return ":80, :443 {\n" + resources + "    handle {\n        " + respond(status) + "\n    }\n}"
}

func traefik(redirect string, hasRedirect, errorPage, swarm bool, status int, hosts []string, version, resolver string) (string, bool) {
	routers, middlewares, services := php.NewArray(), php.NewArray(), php.NewArray()
	router := func(rule, service string, tls *php.Array, priority int, middleware ...string) *php.Array {
		config := php.Map("entryPoints", php.Strings("http", "https"), "service", service, "rule", rule, "tls", tls, "priority", priority)
		if len(middleware) > 0 {
			config.Set("middlewares", php.Strings(middleware...))
		}
		return config
	}
	balancer := func(urls ...string) *php.Array {
		servers := php.NewArray()
		for _, url := range urls {
			servers.Append(php.Map("url", url))
		}
		return php.Map("loadBalancer", php.Map("servers", servers))
	}
	certificate := php.NewArray()
	if !apiwrite.Blank(resolver) && resolver != "none" {
		certificate.Set("certResolver", resolver)
	}
	if hasRedirect {
		routers.Set("catchall", router("PathPrefix(`/`)", "noop", certificate, -1000, "redirect-regexp"))
		middlewares.Set("redirect-regexp", php.Map("redirectRegex", php.Map("regex", "(.*)", "replacement", redirect, "permanent", false)))
		services.Set("noop", balancer(""))
	} else {
		add := func(name, rule string, priority, status int, tls *php.Array) {
			page := fmt.Sprintf("error-page-%d", status)
			pages := balancer("http://" + errorPageContainer + ":80")
			switch {
			case errorPage && (status == 503 || phpvalue.CompareVersions(version, "3.4") >= 0):
				routers.Set(name, router(rule, "noop", tls, priority, page))
				errors := php.Map("status", php.Strings("503"), "service", "error-pages", "query", fmt.Sprintf("/%d.html", status))
				if status != 503 {
					errors.Set("statusRewrites", php.Map("500-599", status))
				}
				middlewares.Set(page, php.Map("errors", errors))
				services.Set("noop", balancer())
				services.Set("error-pages", pages)
			case errorPage:
				routers.Set(name, router(rule, "error-pages", tls, priority, page))
				middlewares.Set(page, php.Map("replacePath", php.Map("path", fmt.Sprintf("/cgi-bin/%d", status))))
				services.Set("error-pages", pages)
			case status == 503:
				routers.Set(name, router(rule, "noop", tls, priority))
				services.Set("noop", balancer())
			}
		}
		add("catchall", "PathPrefix(`/`)", -1000, status, certificate)
		if len(hosts) > 0 {
			pattern := "^(?:" + strings.ReplaceAll(strings.Join(hosts, "|"), ".", `\.`) + ")$"
			rule := "HostRegexp(`" + pattern + "`)"
			if strings.HasPrefix(version, "2.") {
				rule = "HostRegexp(`{host:" + pattern + "}`)"
			}
			add("catchall-resources", rule, -999, 503, php.NewArray())
		}
	}
	if routers.Len() == 0 {
		return "", false
	}
	if !swarm {
		// A router with tls matches only HTTPS, so plain HTTP has its own router.
		for _, name := range routers.StringKeys() {
			secure := routers.Array(name)
			plain := secure.Clone()
			plain.Delete("tls")
			plain.Set("entryPoints", php.Strings("http"))
			secure.Set("entryPoints", php.Strings("https"))
			routers.Set(name+"-http", plain)
		}
	}
	sections := php.NewArray()
	for _, section := range []struct {
		name  string
		items *php.Array
	}{{"routers", routers}, {"middlewares", middlewares}, {"services", services}} {
		if section.items.Len() > 0 {
			sections.Set(section.name, section.items)
		}
	}
	return yaml.Dump(php.Map("http", sections), yaml.Options{Inline: 12, Indent: 2}), true
}

var safeHost = regexp.MustCompile(`(?i)^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)

// resourceHosts are the hosts of the applications and services on the server.
func resourceHosts(ctx context.Context, env *serverstate.Env, server int64) ([]string, error) {
	const on = `((a.destination_type = 'App\Models\StandaloneDocker' AND a.destination_id IN (SELECT id FROM standalone_dockers WHERE server_id = $1))
		OR (a.destination_type = 'App\Models\SwarmDocker' AND a.destination_id IN (SELECT id FROM swarm_dockers WHERE server_id = $1))
		OR a.id IN (SELECT application_id FROM additional_destinations WHERE server_id = $1))`
	rows, err := env.DB.QueryContext(ctx, `SELECT a.build_pack = 'dockercompose', CASE WHEN a.build_pack = 'dockercompose' THEN coalesce(a.docker_compose_domains::text, '') ELSE coalesce(a.fqdn, '') END
			FROM applications a WHERE a.deleted_at IS NULL AND `+on+`
		UNION ALL SELECT false, coalesce(p.fqdn, '') FROM service_applications p JOIN services s ON s.id = p.service_id
			WHERE p.deleted_at IS NULL AND s.deleted_at IS NULL AND s.server_id = $1`, server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hosts []string
	for rows.Next() {
		var compose bool
		var domains string
		if err := rows.Scan(&compose, &domains); err != nil {
			return nil, err
		}
		lists := []string{domains}
		if compose {
			lists = nil
			services, _ := php.DecodeJSON(domains).(*php.Array)
			for _, name := range services.Keys() {
				lists = append(lists, php.String(services.Array(name).Get("domain")))
			}
		}
		for _, list := range lists {
			for text := range strings.SplitSeq(list, ",") {
				url, err := php.NewURL(phpvalue.Trim(text))
				if err != nil || url.Scheme != "http" && url.Scheme != "https" || !safeHost.MatchString(url.Host) {
					continue
				}
				if host := php.Lower(url.Host); !slices.Contains(hosts, host) {
					hosts = append(hosts, host)
				}
			}
		}
	}
	slices.SortStableFunc(hosts, phpvalue.Compare)
	return hosts, rows.Err()
}
