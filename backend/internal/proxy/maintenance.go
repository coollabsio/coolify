package proxy

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/dns"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/serverstate"
)

const maintenanceHeaders = "coolify-maintenance-headers"

var (
	maintenanceHost   = regexp.MustCompile(`(?i)^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)
	maintenancePath   = regexp.MustCompile(`^/[A-Za-z0-9/._~%-]*$`)
	labelBreak        = regexp.MustCompile(`\r\n|\n|\r`)
	labelRouter       = regexp.MustCompile(`^traefik\.http\.routers\.([A-Za-z0-9_-]+)\.(.+)$`)
	labelSite         = regexp.MustCompile(`^caddy(_\d+)?$`)
	labelCaddyAddress = regexp.MustCompile(`^[A-Za-z0-9.*:/_\[\], -]+$`)
	labelCaddyPath    = regexp.MustCompile(`^/[A-Za-z0-9/._~%*-]*$`)
	pagesPath         = Path("") + "/error-pages"
)

// maintainedResource is an application or a service in maintenance mode.
type maintainedResource struct {
	uuid    string
	page    string // Custom HTML, or blank for the default page.
	domains []maintainedDomain
	labels  *phpvalue.Map // The proxy labels that the user edits. Nil when the labels come from the domains.
}

type maintainedDomain struct {
	url        string
	forceHTTPS bool
}

type maintainedRoute struct {
	scheme, host, path string
	forceHTTPS         bool
}

type caddySiteRoute struct{ address, path string }

func (r maintainedResource) file() string { return "maintenance-" + r.uuid + ".html" }

// SyncApplicationMaintenance is Application::syncMaintenancePage(). It applies the maintenance state of the
// application on every server that runs it.
func SyncApplicationMaintenance(ctx context.Context, env *serverstate.Env, application int64) error {
	ids, err := queryIDs(ctx, env.DB, `SELECT server_id FROM (
 SELECT d.server_id, 0 AS place, 0::bigint AS position FROM applications a JOIN standalone_dockers d ON a.destination_type='App\Models\StandaloneDocker' AND d.id=a.destination_id WHERE a.id=$1
 UNION ALL SELECT d.server_id, 0, 0 FROM applications a JOIN swarm_dockers d ON a.destination_type='App\Models\SwarmDocker' AND d.id=a.destination_id WHERE a.id=$1
 UNION ALL SELECT server_id, 1, id FROM additional_destinations WHERE application_id=$1) used
 JOIN servers s ON s.id=used.server_id AND s.deleted_at IS NULL ORDER BY place, position`, application)
	if err != nil {
		return err
	}
	seen := map[int64]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		server, err := serverstate.Load(ctx, env.DB, id)
		if errors.Is(err, remote.ErrServerNotFound) {
			continue
		}
		if err == nil {
			err = SyncMaintenance(ctx, env, server)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// SyncMaintenance is syncMaintenancePage() with the servers.
func SyncMaintenance(ctx context.Context, env *serverstate.Env, servers ...*serverstate.Server) error {
	for _, server := range servers {
		if env.Functional(server) {
			if err := (Files{Env: env, Server: server}).SetupMaintenancePages(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

func queryIDs(ctx context.Context, db *sql.DB, query string, args ...any) ([]int64, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// SetupMaintenancePages is setupMaintenancePages(): it writes the maintenance pages and the proxy configuration that
// shows them instead of the applications and services in maintenance mode.
func (f Files) SetupMaintenancePages(ctx context.Context) error {
	if f.Server.IsSwarm() || !f.managed() {
		return nil
	}
	resources, err := maintainedResources(ctx, f.Env.DB, f.Server.ID)
	if err != nil {
		return err
	}
	keep := ""
	for _, r := range resources {
		keep += "! -name '" + r.file() + "' "
	}
	if err := f.run(ctx, "mkdir -p "+pagesPath, "find "+pagesPath+" -maxdepth 1 -name 'maintenance-*.html' "+keep+"-delete"); err != nil {
		return err
	}
	if err := f.setupPages(ctx); err != nil {
		return err
	}
	standard, err := defaultPages.ReadFile("pages/maintenance.html")
	if err != nil {
		return err
	}
	for _, r := range resources {
		page := standard
		if !apiwrite.Blank(r.page) {
			page = []byte(r.page)
		}
		if err := f.upload(ctx, pagesPath+"/"+r.file(), page, "644"); err != nil {
			return err
		}
	}
	path := f.dynamicPath()
	if err := f.run(ctx, "mkdir -p "+path); err != nil {
		return err
	}
	if f.Server.ProxyType() == Caddy {
		// caddy-docker-proxy reads the base Caddyfile again on its next poll.
		return f.upload(ctx, path+"/Caddyfile", []byte(caddyMaintenance(resources)), "644")
	}
	file, configuration := path+"/coolify-maintenance.yaml", traefikMaintenance(resources)
	if configuration == "" {
		return f.run(ctx, "rm -f "+file)
	}
	return f.upload(ctx, file, []byte(configuration), "644")
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// maintainedResources is maintenanceResources().
func maintainedResources(ctx context.Context, db querier, server int64) ([]maintainedResource, error) {
	rows, err := db.QueryContext(ctx, `SELECT a.uuid, coalesce(a.maintenance_page, ''), a.build_pack='dockercompose', coalesce(a.fqdn, ''), coalesce(a.docker_compose_domains, ''),
 coalesce(a.custom_labels, ''), coalesce(t.is_container_label_readonly_enabled, true), coalesce(t.is_force_https_enabled, false)
 FROM applications a LEFT JOIN application_settings t ON t.application_id=a.id
 WHERE a.is_maintenance_enabled AND a.deleted_at IS NULL AND (`+onServer+` OR `+additional+`)
 ORDER BY NOT `+onServer+`, a.id`, server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var resources []maintainedResource
	for rows.Next() {
		var r maintainedResource
		var compose, managed, forceHTTPS bool
		var domains, composeDomains, labels string
		if err := rows.Scan(&r.uuid, &r.page, &compose, &domains, &composeDomains, &labels, &managed, &forceHTTPS); err != nil {
			return nil, err
		}
		if compose {
			r.addComposeDomains(composeDomains, forceHTTPS)
		} else {
			r.addDomains(domains, forceHTTPS)
			if !managed && !apiwrite.Blank(labels) {
				if decoded, ok := dns.DecodeLabels(labels); ok {
					labels = decoded
				}
				r.labels = labelValues(labels)
			}
		}
		resources = append(resources, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	services, err := db.QueryContext(ctx, `SELECT s.uuid, coalesce(s.maintenance_page, ''), coalesce(p.fqdn, ''), coalesce(p.is_force_https_enabled, true)
 FROM services s LEFT JOIN service_applications p ON p.service_id=s.id AND p.deleted_at IS NULL
 WHERE s.is_maintenance_enabled AND s.deleted_at IS NULL AND s.server_id=$1 ORDER BY s.id, p.id`, server)
	if err != nil {
		return nil, err
	}
	defer services.Close()
	last := ""
	for services.Next() {
		var uuid, page, domains string
		var forceHTTPS bool
		if err := services.Scan(&uuid, &page, &domains, &forceHTTPS); err != nil {
			return nil, err
		}
		if uuid != last {
			resources = append(resources, maintainedResource{uuid: uuid, page: page})
			last = uuid
		}
		resources[len(resources)-1].addDomains(domains, forceHTTPS)
	}
	return resources, services.Err()
}

func (r *maintainedResource) addDomains(list string, forceHTTPS bool) {
	for domain := range strings.SplitSeq(list, ",") {
		if domain = phpvalue.Trim(domain); php.Truthy(domain) {
			r.domains = append(r.domains, maintainedDomain{domain, forceHTTPS})
		}
	}
}

func (r *maintainedResource) addComposeDomains(stored string, forceHTTPS bool) {
	services, _ := php.DecodeJSON(stored).(*php.Array)
	if services == nil {
		return
	}
	for _, value := range services.Values() {
		if service, ok := value.(*php.Array); ok {
			r.addDomains(php.String(service.Get("domain")), forceHTTPS)
		}
	}
}

// labelValues is maintenanceLabelValues().
func labelValues(labels string) *phpvalue.Map {
	values := phpvalue.New()
	for _, label := range labelBreak.Split(labels, -1) {
		label = phpvalue.Trim(label)
		if key, value, found := strings.Cut(label, "="); found && !strings.HasPrefix(label, "#") {
			values.Set(phpvalue.Trim(key), value)
		}
	}
	return values
}

// routes is maintenanceRoutes(). Domains go into the configuration as plain text, so one with an unexpected host or
// path is skipped.
func (r maintainedResource) routes() (routes []maintainedRoute) {
	seen := map[string]bool{}
	for _, domain := range r.domains {
		url, err := php.NewURL(domain.url)
		if err != nil || url.Scheme != "http" && url.Scheme != "https" || !maintenanceHost.MatchString(url.Host) {
			continue
		}
		path := url.Path
		if !php.Truthy(path) {
			path = "/"
		}
		key := url.Scheme + "://" + url.Host + path
		if maintenancePath.MatchString(path) && !seen[key] {
			seen[key] = true
			routes = append(routes, maintainedRoute{url.Scheme, url.Host, path, domain.forceHTTPS})
		}
	}
	return routes
}

// addTraefikRouters adds maintenanceTraefikRouters() to routers and tells if there is one.
func (r maintainedResource) addTraefikRouters(routers *php.Array) bool {
	before := routers.Len()
	add := func(name, rule string, entryPoints, tls any, priority int) {
		router := php.NewArray()
		if entryPoints != nil {
			router.Set("entryPoints", entryPoints)
		}
		router.Set("rule", rule)
		router.Set("service", "coolify-maintenance-noop")
		router.Set("middlewares", php.Strings(maintenanceHeaders, "coolify-maintenance-"+r.uuid))
		router.Set("priority", priority+1)
		if tls != nil {
			router.Set("tls", tls)
		}
		routers.Set("coolify-maintenance-"+r.uuid+"-"+name, router)
	}
	if r.labels == nil {
		for i, route := range r.routes() {
			rule := "Host(`" + route.host + "`) && PathPrefix(`" + route.path + "`)"
			add(fmt.Sprintf("%d-http", i), rule, php.Strings("http"), nil, len(rule))
			if route.scheme == "https" {
				add(fmt.Sprintf("%d-https", i), rule, php.Strings("https"), php.Map("certResolver", "letsencrypt"), len(rule))
			}
		}
		return routers.Len() > before
	}
	if enabled, _ := r.labels.Get("traefik.enable").(string); php.Lower(enabled) == "false" {
		return false
	}
	labelled := map[string]*phpvalue.Map{}
	var names []string
	for _, key := range r.labels.Keys() {
		if match := labelRouter.FindStringSubmatch(key); match != nil {
			if labelled[match[1]] == nil {
				labelled[match[1]] = phpvalue.New()
				names = append(names, match[1])
			}
			labelled[match[1]].Set(match[2], r.labels.Get(key))
		}
	}
	for _, name := range names {
		rule, _ := labelled[name].Get("rule").(string)
		if apiwrite.Blank(rule) {
			continue
		}
		options, secure := map[string]string{}, false
		for _, option := range labelled[name].Keys() {
			key := php.Lower(option)
			options[key] = labelled[name].Get(option).(string)
			secure = secure || strings.HasPrefix(key, "tls.")
		}
		var tls, entryPoints any
		if secure || php.Lower(options["tls"]) == "true" {
			set, found := options["tls.options"]
			if !found {
				set = "default"
			}
			tls = php.Map("options", set)
			if resolver := options["tls.certresolver"]; !apiwrite.Blank(resolver) {
				tls = php.Map("certResolver", resolver)
			}
		}
		if list := options["entrypoints"]; !apiwrite.Blank(list) {
			points := strings.Split(list, ",")
			for i := range points {
				points[i] = phpvalue.Trim(points[i])
			}
			entryPoints = php.Strings(slices.DeleteFunc(points, func(point string) bool { return !php.Truthy(point) })...)
		}
		priority := len(rule)
		if own := options["priority"]; php.IsNumeric(own) {
			priority = int(apiwrite.Int(own))
		}
		add(name, rule, entryPoints, tls, priority)
	}
	return routers.Len() > before
}

// traefikMaintenance is maintenanceTraefikConfiguration(), "" without a router. Each router has the rule of a router of
// the resource and a priority one higher. Traefik uses the length of the rule as the default priority, so a resource
// on a longer path of the same host keeps its own router.
func traefikMaintenance(resources []maintainedResource) string {
	routers, middlewares := php.NewArray(), php.NewArray()
	for _, r := range resources {
		if r.addTraefikRouters(routers) {
			middlewares.Set("coolify-maintenance-"+r.uuid, php.Map("errors", php.Map(
				"status", php.Strings("503"), "service", "coolify-maintenance-pages", "query", "/"+r.file())))
		}
	}
	if routers.Len() == 0 {
		return ""
	}
	middlewares.Set(maintenanceHeaders, php.Map("headers", php.Map("customResponseHeaders", php.Map("Retry-After", "300"))))
	balancer := func(servers ...any) *php.Array {
		return php.Map("loadBalancer", php.Map("servers", php.List(servers...)))
	}
	return "# This file is generated by Coolify, do not edit it manually.\n\n" + yaml.Dump(php.Map("http", php.Map(
		"routers", routers,
		"middlewares", middlewares,
		"services", php.Map(
			// Without servers, Traefik answers 503 and the errors middleware adds the page.
			"coolify-maintenance-noop", balancer(),
			"coolify-maintenance-pages", balancer(php.Map("url", "http://"+pageContainer+":80")),
		),
	)), yaml.Options{Inline: 12, Indent: 2})
}

// caddySites is maintenanceCaddySites(). An address must be the same as in the labels of the resource, so that
// caddy-docker-proxy merges both into one site block.
func (r maintainedResource) caddySites() (sites []caddySiteRoute) {
	if r.labels == nil {
		for _, route := range r.routes() {
			address := route.scheme + "://" + route.host
			if route.scheme == "https" && !route.forceHTTPS {
				address = "http://" + route.host + ", https://" + route.host
			}
			sites = append(sites, caddySiteRoute{address, route.path + "*"})
		}
		return sites
	}
	for _, key := range r.labels.Keys() {
		if !labelSite.MatchString(key) {
			continue
		}
		path, found := r.labels.Get(key + ".handle_path").(string)
		if !found {
			path, _ = r.labels.Get(key + ".handle").(string)
		}
		if path = phpvalue.Trim(path); !php.Truthy(path) {
			path = "/*"
		}
		// The values go into the Caddyfile as plain text.
		address := phpvalue.Trim(r.labels.Get(key).(string))
		if labelCaddyAddress.MatchString(address) && labelCaddyPath.MatchString(path) {
			sites = append(sites, caddySiteRoute{address, path})
		}
	}
	return sites
}

// caddyMaintenance is caddyBaseCaddyfile(). A named matcher has the same path as the handle of the resource, so Caddy
// runs it first.
func caddyMaintenance(resources []maintainedResource) string {
	blocks := map[string][]string{}
	var addresses []string
	for _, r := range resources {
		for i, site := range r.caddySites() {
			if blocks[site.address] == nil {
				addresses = append(addresses, site.address)
			}
			matcher := fmt.Sprintf("@coolify-maintenance-%s-%d", r.uuid, i)
			blocks[site.address] = append(blocks[site.address], "\t"+matcher+" path "+site.path+"\n\thandle "+matcher+" {\n\t\treverse_proxy "+pageContainer+":80 {\n\t\t\trewrite /"+
				r.file()+"\n\t\t\theader_down Retry-After 300\n\t\t\thandle_response {\n\t\t\t\tcopy_response 503\n\t\t\t}\n\t\t}\n\t}")
		}
	}
	caddyfile := "import /dynamic/*.caddy"
	for _, address := range addresses {
		caddyfile += "\n\n" + address + " {\n" + strings.Join(blocks[address], "\n") + "\n}"
	}
	return caddyfile + "\n"
}
