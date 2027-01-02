package deployments

import (
	"net/http"
	"slices"
	"strings"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/postquantum"
	"app/internal/scansettings"
	"app/internal/webauth"
	"app/models"
)

// Vulnerabilities is the section with the image scans of a resource.
var Vulnerabilities = resources.Section{Component: "Vulnerabilities", Props: vulnerabilitiesProps}

func vulnerabilitiesProps(p *resources.Page) (inertia.Props, error) {
	settings, err := scansettings.PropsIn(p.Context, p.Unit, p.Type, p.Record.UUID(), false)
	if err != nil {
		return nil, err
	}
	var readiness any
	if p.Type == "application" {
		if readiness, err = postQuantumProps(p); err != nil {
			return nil, err
		}
	}
	return inertia.P("resourceType", p.Type, "resourceUuid", p.Record.UUID(), "scanSettings", settings, "postQuantum", readiness), nil
}

func postQuantumProps(p *resources.Page) (inertia.Props, error) {
	server, err := resourcepage.Of(p).Server(p.Unit)
	if err != nil {
		return nil, err
	}
	proxy := postquantum.ProxyOf(server)
	var label, update any
	exchange := ""
	if proxy.Label != "" {
		label = proxy.Label
	}
	if proxy.Known && proxy.Supported {
		exchange = "X25519MLKEM768"
	} else if proxy.Known {
		exchange, update = "X25519", p.Path("server.proxy", "server_uuid", server.UUID)
	}
	return inertia.P("proxy", label, "proxyKeyExchange", postquantum.Algorithm(exchange, postquantum.KeyExchange), "proxyUpdateUrl", update,
		"browserBadges", inertia.P("postQuantum", postquantum.Algorithm("X25519MLKEM768", postquantum.KeyExchange), "classical", postquantum.Algorithm("X25519", postquantum.KeyExchange)),
		"checkUrl", p.Link("vulnerabilities.post-quantum")), nil
}

// publicURLs are the URLs of Application::maintenanceDomains().
func publicURLs(app *apiwrite.Record) []string {
	if app.Text("build_pack") != "dockercompose" {
		return resourcepage.SplitDomains(resourcepage.TextPointer(app, "fqdn"))
	}
	var urls []string
	for _, entry := range resourcepage.DecodedDomains(app).Values() {
		if service, ok := entry.(*php.Array); ok {
			urls = append(urls, resourcepage.SplitDomains(new(php.String(service.Get("domain"))))...)
		}
	}
	return urls
}

// CheckPostQuantum checks the TLS connections of the first 10 domains.
func CheckPostQuantum(p *resources.Page) (*webauth.Response, error) {
	server, err := resourcepage.Of(p).Server(p.Unit)
	if err != nil {
		return nil, err
	}
	var hosts, secure []string
	for _, url := range publicURLs(p.Record) {
		parts, _ := phpvalue.ParseURL(url)
		if !apiwrite.Bool(parts.Host) {
			continue
		}
		if !slices.Contains(hosts, parts.Host) {
			hosts = append(hosts, parts.Host)
		}
		if parts.Scheme == "https" && !slices.Contains(secure, parts.Host) {
			secure = append(secure, parts.Host)
		}
	}
	hosts = hosts[:min(len(hosts), 10)]
	secure = slices.DeleteFunc(slices.Clone(hosts), func(host string) bool { return !slices.Contains(secure, host) })
	address := ""
	if server != nil {
		ip, err := models.ServerIP(p.Unit.Ctx, server)
		if err != nil {
			return nil, err
		}
		address = strings.TrimSpace(ip)
	}
	if err := p.Unit.Commit(); err != nil {
		return nil, err
	}
	checked, err := postquantum.Check(p.Context, p.Unit.HTTP, secure, address)
	if err != nil {
		return nil, err
	}
	domains := []inertia.Props{}
	for _, host := range hosts {
		var hops any
		if found, ok := checked[host]; ok {
			list := []inertia.Props{}
			for _, hop := range found {
				list = append(list, hop.Props())
			}
			hops = list
		}
		domains = append(domains, inertia.P("domain", host, "hops", hops))
	}
	return p.JSON(http.StatusOK, inertia.P("domains", domains))
}
