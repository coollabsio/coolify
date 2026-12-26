package deployments

import (
	"net/http"
	"slices"
	"strings"

	"app/handlers/web/support"
	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/postquantum"
	"app/internal/scansettings"
	"app/internal/webauth"
	"app/internal/webresource"
)

func init() {
	webresource.AddSection(webresource.Section{Routes: []string{"project.application.vulnerabilities", "project.database.vulnerabilities", "project.service.vulnerabilities"},
		Component: "Vulnerabilities", Props: vulnerabilitiesProps})
	webresource.AddAction(support.OnlyApplication, "vulnerabilities.post-quantum", webresource.Action("view", CheckPostQuantum))
}

func vulnerabilitiesProps(p *webresource.Page) (inertia.Props, error) {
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

func postQuantumProps(p *webresource.Page) (inertia.Props, error) {
	server, err := support.Of(p).Server(p.Unit)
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
		exchange, update = "X25519", p.Path("server.proxy", "server_uuid", server.UUID())
	}
	return inertia.P("proxy", label, "proxyKeyExchange", postquantum.Algorithm(exchange, postquantum.KeyExchange), "proxyUpdateUrl", update,
		"browserBadges", inertia.P("postQuantum", postquantum.Algorithm("X25519MLKEM768", postquantum.KeyExchange), "classical", postquantum.Algorithm("X25519", postquantum.KeyExchange)),
		"checkUrl", p.Link("vulnerabilities.post-quantum")), nil
}

// publicURLs are the URLs of Application::maintenanceDomains().
func publicURLs(app *apiwrite.Record) []string {
	if app.Text("build_pack") != "dockercompose" {
		return support.SplitDomains(support.TextPointer(app, "fqdn"))
	}
	var urls []string
	for _, entry := range support.DecodedDomains(app).Values() {
		if service, ok := entry.(*php.Array); ok {
			urls = append(urls, support.SplitDomains(new(php.String(service.Get("domain"))))...)
		}
	}
	return urls
}

// CheckPostQuantum checks the TLS connections of the first 10 domains.
func CheckPostQuantum(p *webresource.Page) (*webauth.Response, error) {
	server, err := support.Of(p).Server(p.Unit)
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
		address = strings.TrimSpace(apiwrite.ServerIP(server))
	}
	if err := p.Unit.Commit(); err != nil {
		return nil, err
	}
	checked, err := postquantum.Check(p.Context, secure, address)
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
