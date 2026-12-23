package deployment

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type imageRoute struct {
	scheme, host, port, path string
}

var imageDomain = regexp.MustCompile(`^(https?)://([a-z0-9.-]+)(?::([0-9]+))?(/[a-zA-Z0-9_./-]*)?$`)

func imageRoutes(domains string) []imageRoute {
	var routes []imageRoute
	for _, domain := range strings.Split(domains, ",") {
		fields := imageDomain.FindStringSubmatch(domain)
		if fields == nil {
			return nil
		}
		if fields[3] != "" {
			port, err := strconv.ParseUint(fields[3], 10, 16)
			if err != nil || port == 0 {
				return nil
			}
		}
		routes = append(routes, imageRoute{fields[1], fields[2], fields[3], fields[4]})
	}
	return routes
}

func validImageDomains(domains string) bool { return domains == "" || len(imageRoutes(domains)) != 0 }

// Ports override the proxy upstream. The application sees public URLs.
func imageDomains(domains string) (string, string) {
	var urls, hosts []string
	for _, r := range imageRoutes(domains) {
		urls = append(urls, r.scheme+"://"+r.host+r.path)
		hosts = append(hosts, r.host)
	}
	return strings.Join(urls, ","), strings.Join(hosts, ",")
}

func (f helperInput) proxyLabels() []string {
	a, s := f.Application, f.Server
	routes := imageRoutes(a.Domains)
	if len(routes) == 0 {
		return nil
	}
	id := a.UUID
	preview := f.Deployment.PR != 0
	if preview {
		id += "-pr-" + strconv.Itoa(f.Deployment.PR)
	}
	for i := range routes {
		r := &routes[i]
		if preview {
			r.host = strconv.Itoa(f.Deployment.PR) + "." + r.host
		}
		if r.port == "" {
			r.port = a.Port
		}
		if r.path == "" {
			r.path = "/"
		}
	}
	var labels []string
	if !s.Settings.Exact || s.Proxy == "TRAEFIK" {
		labels = append(labels, traefikLabels(routes, id, a.Redirect, preview)...)
	}
	if !s.Settings.Exact || s.Proxy == "CADDY" {
		labels = append(labels, caddyLabels(routes, a.Redirect, preview)...)
	}
	return labels
}

func traefikLabels(routes []imageRoute, id, redirect string, preview bool) []string {
	labels := []string{
		"traefik.enable=true",
		"traefik.http.middlewares.gzip-no-media.compress.excludedcontenttypes=" + skipGzip,
		"traefik.http.middlewares.redirect-to-https.redirectscheme.scheme=https",
	}
	if !preview {
		labels = append(labels, "traefik.http.middlewares.retry-"+id+".retry.attempts=5")
	}
	for i, r := range routes {
		key := strconv.Itoa(i) + "-" + id
		var middlewares []string
		if r.path != "/" {
			strip := r.scheme + "-" + key + "-stripprefix"
			labels = append(labels, "traefik.http.middlewares."+strip+".stripprefix.prefixes="+r.path)
			middlewares = append(middlewares, strip)
		}
		middlewares = append(middlewares, "gzip-no-media")
		if redirect == "www" && !strings.HasPrefix(r.host, "www.") {
			name := key + "-to-www"
			prefix := "traefik.http.middlewares." + name + ".redirectregex."
			labels = append(labels, prefix+"permanent=false", prefix+`regex=^(http|https)://(?:www\.)?(.+)`, prefix+"replacement=$${1}://www.$${2}")
			middlewares = append(middlewares, name)
		}
		redirectHTTPS := "redirect-to-https"
		if preview {
			noindex := key + "-noindex"
			labels = append(labels, "traefik.http.middlewares."+noindex+".headers.customresponseheaders.X-Robots-Tag=noindex, nofollow")
			middlewares = append(middlewares, noindex)
			redirectHTTPS = noindex + "," + redirectHTTPS
		} else {
			middlewares = append(middlewares, "retry-"+id)
		}
		router := func(scheme, middleware string) {
			name := scheme + "-" + key
			prefix := "traefik.http.routers." + name + "."
			labels = append(labels, prefix+"entryPoints="+scheme, prefix+"middlewares="+middleware, prefix+"rule=Host(`"+r.host+"`) && PathPrefix(`"+r.path+"`)", prefix+"service="+name,
				"traefik.http.services."+name+".loadbalancer.server.port="+r.port)
			if scheme == "https" {
				labels = append(labels, prefix+"tls.certresolver=letsencrypt", prefix+"tls=true")
			}
		}
		router(r.scheme, strings.Join(middlewares, ","))
		if r.scheme == "https" {
			router("http", redirectHTTPS)
		}
	}
	slices.Sort(labels)
	return labels
}

func caddyLabels(routes []imageRoute, redirect string, preview bool) []string {
	labels := []string{"caddy_ingress_network=coolify"}
	for i, r := range routes {
		key := fmt.Sprintf("caddy_%d", i)
		reverse := fmt.Sprintf("%s.handle_path.%d_reverse_proxy", key, i)
		labels = append(labels, key+"="+r.scheme+"://"+r.host,
			key+".encode=zstd gzip", key+".handle_path="+r.path+"*",
			key+".try_files={path} /index.html /index.php",
			reverse+".stream_close_delay=24h", reverse+"={{upstreams "+r.port+"}}")
		if preview {
			labels = append(labels, key+".header.0_-Server=", key+`.header.1_X-Robots-Tag="noindex, nofollow"`)
		} else {
			labels = append(labels, key+".header=-Server", reverse+".lb_try_duration=5s")
		}
		if redirect == "www" && !strings.HasPrefix(r.host, "www.") {
			labels = append(labels, key+".redir="+r.scheme+"://www."+r.host+"{uri}")
		}
	}
	slices.Sort(labels)
	return labels
}
