package compose

import (
	"crypto/md5"
	"encoding/hex"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/compose/php"
)

const (
	gzipMiddleware   = "gzip-no-media"
	gzipExcluded     = "text/event-stream,video/mp4,video/webm,video/ogg,video/quicktime,video/x-matroska,video/x-msvideo,video/mpeg,video/mp2t,video/3gpp,video/x-m4v,video/x-flv,audio/mpeg,audio/mp4,audio/aac,audio/ogg,audio/opus,audio/webm,audio/wav,audio/x-wav,audio/flac,audio/x-m4a,image/jpeg,image/png,image/gif,image/webp,image/avif,application/pdf,application/octet-stream,application/zip,application/gzip,application/x-gzip,application/zstd,application/x-7z-compressed,application/x-rar-compressed,application/x-bzip2,application/x-xz,application/x-tar"
	caddyStreamDelay = "24h"
)

// proxyRoute holds what the proxy labels of one Compose service depend on.
type proxyRoute struct {
	uuid                string
	service             string
	image               string
	domains             []string
	noindex             []string
	portOverrides       *php.Array
	port                *int
	forceHTTPS          bool
	permanentRedirect   bool
	gzip                bool
	stripPrefix         bool
	redirect            string // "www", "non-www" or "both"
	certificateResolver string
	analytics           bool
	logAppend           bool
	access              proxyAccess
	application         *applicationRoute      // nil for a Compose service
	routerID            func(index int) string // replaces uuid in the Traefik labels of each domain; nil keeps it
}

// addProxyLabels adds the labels for the proxies of the server.
func (p *parser) addProxyLabels(labels *php.Array, route proxyRoute, usesNetworkMode bool, network string) *php.Array {
	exact := p.Server.ExactLabels
	if !usesNetworkMode && (!exact || p.Server.ProxyType == "TRAEFIK") {
		hasNetwork := slices.ContainsFunc(labels.Values(), func(label any) bool {
			name, ok := label.(string)
			return ok && before(name, "=") == "traefik.docker.network"
		})
		if !hasNetwork {
			labels.Append("traefik.docker.network=" + network)
		}
	}
	return p.mergeProxyLabels(labels, route, route)
}

// mergeProxyLabels adds the labels of the routes for the proxies of the server.
func (p *parser) mergeProxyLabels(labels *php.Array, traefik, caddy proxyRoute) *php.Array {
	exact := p.Server.ExactLabels
	if !exact || p.Server.ProxyType == "TRAEFIK" {
		labels = labels.Merge(traefik.traefikLabels(labels))
	}
	if !exact || p.Server.ProxyType == "CADDY" {
		labels = labels.Merge(caddy.caddyLabels())
	}
	return labels
}

func (r *proxyRoute) isNoindex(domain string) bool {
	domain = normalizeNoindex(domain)
	return slices.ContainsFunc(r.noindex, func(other string) bool { return normalizeNoindex(other) == domain })
}

// routePort is the port in the domain, its override, or the port of the service. "" is no port.
func (r *proxyRoute) routePort(domain string, url *php.URL) string {
	var port any
	if url.Port != nil {
		port = *url.Port
	} else {
		port = overridePort(r.portOverrides, withoutPort(domain))
	}
	if port == nil && r.port != nil {
		port = *r.port
	}
	if !php.Truthy(port) {
		return ""
	}
	return php.String(port)
}

var (
	unsafeName       = regexp.MustCompile(`[^a-zA-Z0-9-]+`)
	repeatedHyphens  = regexp.MustCompile(`-+`)
	middlewareLabel  = regexp.MustCompile(`traefik\.http\.middlewares\.(.*?)(?:\.|\n?$)`)
	middlewaresLabel = regexp.MustCompile(`coolify\.traefik\.middlewares=(.*)`)
)

// routerName is traefikSafeServiceNameSegment(). The hash keeps "a.b" and "a-b" apart.
func routerName(service string) string {
	name := strings.Trim(repeatedHyphens.ReplaceAllString(unsafeName.ReplaceAllString(service, "-"), "-"), "-")
	if name == "" {
		name = "service"
	}
	hash := md5.Sum([]byte(service))
	return name + "-" + hex.EncodeToString(hash[:])[:4]
}

// customMiddlewares returns the Traefik middlewares in the labels of the user.
func customMiddlewares(labels *php.Array) []string {
	var names []string
	for _, label := range labels.Values() {
		if pair, ok := label.(*php.Array); ok && pair.Len() > 0 {
			label = php.String(pair.Keys()[0]) + "=" + text(pair.Values()[0])
		}
		item, ok := label.(string)
		if !ok {
			continue
		}
		if match := middlewareLabel.FindStringSubmatch(item); match != nil {
			names = append(names, match[1])
		} else if match := middlewaresLabel.FindStringSubmatch(item); match != nil {
			names = append(names, strings.Split(match[1], ",")...)
		}
	}
	return unique(slices.DeleteFunc(names, func(name string) bool { return !php.Truthy(name) }))
}

func (r *proxyRoute) traefikLabels(serviceLabels *php.Array) *php.Array {
	labels := php.List("traefik.enable=true")
	if r.gzip {
		labels.Append("traefik.http.middlewares." + gzipMiddleware + ".compress.excludedcontenttypes=" + gzipExcluded)
	}
	labels.Append("traefik.http.middlewares.redirect-to-https.redirectscheme.scheme=https")
	redirectToHTTPS := "redirect-to-https"
	if r.permanentRedirect {
		redirectToHTTPS = "redirect-to-https-permanent"
		labels.Append("traefik.http.middlewares.redirect-to-https-permanent.redirectscheme.scheme=https")
		labels.Append("traefik.http.middlewares.redirect-to-https-permanent.redirectscheme.permanent=true")
	}
	custom := customMiddlewares(serviceLabels)
	r.declareAccess(labels)
	if r.application != nil {
		custom = append(custom, r.application.traefikMiddlewares(labels, r.uuid)...)
	}
	for i, domain := range r.domains {
		route := *r
		if r.routerID != nil {
			route.uuid = r.routerID(i)
		}
		if url, err := php.NewURL(domain); err == nil {
			for _, label := range route.traefikDomain(strconv.Itoa(i), domain, url, redirectToHTTPS, custom) {
				labels.Append(label)
			}
		}
	}
	return labels.SortValues()
}

func (r *proxyRoute) traefikDomain(index, domain string, url *php.URL, redirectToHTTPS string, custom []string) []string {
	var labels []string
	add := func(parts ...string) { labels = append(labels, strings.Join(parts, "")) }
	const middlewares, routers, services = "traefik.http.middlewares.", "traefik.http.routers.", "traefik.http.services."

	suffix := index + "-" + r.uuid
	if r.service != "" && r.service != "0" {
		suffix += "-" + routerName(r.service)
	}
	httpRouter, httpsRouter := "http-"+suffix, "https-"+suffix
	port := r.routePort(domain, url)
	isGhost := strings.Contains(r.image, "ghost")
	ghost := "redir-ghost-" + r.uuid
	if isGhost {
		add(middlewares, ghost, ".redirectregex.regex=^", url.Path, "/(.*)")
		add(middlewares, ghost, ".redirectregex.replacement=/$1")
		handler := "caddy_" + index + ".handle_path." + index + "_" + ghost
		add(handler, ".handler=rewrite")
		add(handler, ".rewrite.regexp=^", url.Path, "/(.*)")
		add(handler, ".rewrite.replacement=/$1")
	}
	noindex := index + "-" + r.uuid + "-noindex"
	isNoindex := r.isNoindex(domain)
	if isNoindex {
		add(middlewares, noindex, ".headers.customresponseheaders.X-Robots-Tag=noindex, nofollow")
	}

	router := httpRouter
	if url.Scheme == "https" {
		router = httpsRouter
	}
	route := func(router, entryPoint string) {
		add(routers, router, ".rule=Host(`", strings.Trim(url.Host, "[]"), "`) && PathPrefix(`", url.Path, "`)")
		add(routers, router, ".entryPoints=", entryPoint)
		if port != "" {
			add(services, router, ".loadbalancer.server.port=", port)
			add(routers, router, ".service=", router)
			if r.application != nil {
				labels = append(labels, r.application.traefikLoadBalancer(router)...)
			}
		}
	}
	use := func(router string, names []string) {
		if len(names) > 0 {
			add(routers, router, ".middlewares=", strings.Join(names, ","))
		}
	}

	allowlist := r.allowlistMiddleware()
	names := slices.Clone(allowlist)
	if url.Path != "/" && r.stripPrefix && !isGhost {
		add(middlewares, router, "-stripprefix.stripprefix.prefixes=", url.Path)
		names = append(names, router+"-stripprefix")
	}
	if r.gzip {
		names = append(names, gzipMiddleware)
	}
	if isGhost {
		names = append(names, ghost)
	}
	redirect := func(name, pattern, replacement string) {
		if r.application != nil {
			replacement = strings.ReplaceAll(replacement, "$$", "$")
		}
		add(middlewares, name, ".redirectregex.regex=", pattern)
		add(middlewares, name, ".redirectregex.replacement=", replacement)
		add(middlewares, name, ".redirectregex.permanent=", strconv.FormatBool(r.permanentRedirect))
		names = append(names, name)
	}
	switch hasWWW := strings.HasPrefix(url.Host, "www."); {
	case r.redirect == "non-www" && hasWWW:
		redirect(index+"-"+r.uuid+"-to-non-www", `^(http|https)://www\.(.+)`, "$${1}://$${2}")
	case r.redirect == "www" && !hasWWW:
		redirect(index+"-"+r.uuid+"-to-www", `^(http|https)://(?:www\.)?(.+)`, "$${1}://www.$${2}")
	}
	if r.access.basicAuth != nil {
		names = append(names, "http-basic-auth-"+r.accessID())
	}
	if isNoindex {
		names = append(names, noindex)
	}
	names = append(names, custom...)

	if url.Scheme != "https" {
		route(httpRouter, "http")
		use(httpRouter, names)
		return labels
	}
	route(httpsRouter, "https")
	use(httpsRouter, names)
	add(routers, httpsRouter, ".tls=true")
	if !blank(&r.certificateResolver) {
		add(routers, httpsRouter, ".tls.certresolver=", r.certificateResolver)
	}
	route(httpRouter, "http")
	if r.forceHTTPS {
		names = slices.Clone(allowlist)
		if isNoindex {
			names = append(names, noindex)
		}
		names = append(names, redirectToHTTPS)
	}
	use(httpRouter, names)
	return labels
}

func (r *proxyRoute) caddyLabels() *php.Array {
	network := r.uuid
	if r.application != nil {
		network = r.application.network
	}
	labels := php.List("caddy_ingress_network=" + network)
	add := func(parts ...string) { labels.Append(strings.Join(parts, "")) }
	for i, domain := range r.domains {
		url := parseURL(domain)
		index := strconv.Itoa(i)
		site := "caddy_" + index
		address := url.Scheme + "://" + url.Host
		if url.Scheme == "https" && !r.forceHTTPS {
			address = "http://" + url.Host + ", https://" + url.Host
		}
		add(site, "=", address)
		if r.isNoindex(domain) {
			add(site, ".header.0_-Server=")
			add(site, `.header.1_X-Robots-Tag="noindex, nofollow"`)
		} else {
			add(site, ".header=-Server")
		}
		add(site, ".try_files={path} /index.html /index.php")
		handle := site + ".handle"
		if r.stripPrefix {
			handle += "_path"
		}
		upstream := "{{upstreams}}"
		if port := r.routePort(domain, url); port != "" {
			upstream = "{{upstreams " + port + "}}"
		}
		add(handle, ".", index, "_reverse_proxy=", upstream)
		add(handle, ".", index, "_reverse_proxy.stream_close_delay=", caddyStreamDelay)
		if r.application != nil {
			r.application.caddyUpstream(add, handle, index)
		}
		add(handle, "=", url.Path, "*")
		if r.gzip {
			add(site, ".encode=zstd gzip")
		}
		scheme, code := "{scheme}", ""
		if r.forceHTTPS {
			scheme = url.Scheme
		}
		if r.permanentRedirect {
			code = " permanent"
		}
		hasWWW := strings.HasPrefix(url.Host, "www.")
		if r.redirect == "www" && !hasWWW {
			add(site, ".redir=", scheme, "://www.", url.Host, "{uri}", code)
		}
		if r.redirect == "non-www" && hasWWW {
			add(site, ".redir=", scheme, "://", strings.ReplaceAll(url.Host, "www.", ""), "{uri}", code)
		}
		r.access.caddyLabels(add, site, handle, index)
		if r.analytics {
			add(site, ".log.output=file /traffic/access.log")
			add(site, ".log.output.roll_size=20MiB")
			add(site, ".log.output.roll_keep=5")
			add(site, ".log.output.roll_keep_for=168h")
			add(site, ".log.format=json")
			if r.logAppend {
				add(site, ".log_append=coolify_app_id ", r.trafficKey())
			}
		}
	}
	return labels.SortValues()
}

// trafficKey is caddyTrafficAppKey(): the name of the service in the access log.
func (r *proxyRoute) trafficKey() string {
	key := r.uuid
	if r.service != "" && r.service != "0" {
		key += "-" + routerName(r.service)
	}
	return unsafeName.ReplaceAllString(key, "-")
}

// managedLabels is defaultLabels(). service holds the labels of a part of a service, or nil.
func (p *parser) managedLabels(name, serviceName string, part *Part) *php.Array {
	kind := "application"
	if part != nil {
		kind = "service"
	}
	labels := php.List(
		"coolify.managed=true",
		"coolify.version="+p.Version,
		"coolify."+kind+"Uuid="+p.UUID,
		"coolify.type="+kind,
		"coolify.name="+php.Slug(name),
		"coolify.resourceName="+php.Slug(p.Name),
		"coolify.projectName="+php.Slug(p.Project),
		"coolify.serviceName="+php.Slug(serviceName),
		"coolify.environmentName="+php.Slug(p.Environment),
		"coolify.pullRequestId="+strconv.Itoa(p.pullRequest),
	)
	if part != nil {
		subType := "application"
		if part.IsDatabase {
			subType = "database"
		}
		labels.Append("coolify.service.subUuid=" + part.UUID)
		labels.Append("coolify.service.subType=" + subType)
		if php.Truthy(serviceName) {
			labels.Append("coolify.service.subName=" + php.Slug(serviceName))
		}
	}
	return labels
}
