package clusterapps

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/nodenetwork"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

// cluster is the cluster of the application with its servers. The cluster is nil when no server runs the application.
func (p *page) cluster() (*models.NodeCluster, []*models.Node, error) {
	cluster, err := models.First[models.NodeCluster](p.unit.Ctx, "id",
		"id IN (SELECT n.node_cluster_id FROM node_workload_nodes w JOIN nodes n ON n.id=w.node_id WHERE w.node_workload_id=$1)", p.workload.ID)
	if err != nil || cluster == nil {
		return nil, nil, err
	}
	members, err := models.List[models.Node](p.unit.Ctx, "name", "node_cluster_id=$1", cluster.ID)
	return cluster, members, err
}

func (p *page) generated(cluster *models.NodeCluster, members []*models.Node) (scheme, host string) {
	if cluster == nil {
		return "", ""
	}
	if scheme, host = nodenetwork.GeneratedDomain(cluster, members); host == "" {
		return "", ""
	}
	return scheme, p.workload.UUID + "." + host
}

func (p *page) domains() (inertia.Props, error) {
	if p.isDatabase() {
		return nil, webauth.Missing("NodeWorkload")
	}
	update, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	cluster, members, err := p.cluster()
	if err != nil {
		return nil, err
	}
	https, certificates := cluster != nil && cluster.IngressTLSIssuerNodeID != nil, nodenetwork.Certificates(members)
	now := p.unit.Now()

	var poll, suggested, internal, nodesURL, options any
	routes := []inertia.Props{}
	for _, route := range nodenetwork.Routes(p.workload) {
		certificate, secure := certificates[route.Host], route.Scheme == "https"
		serves := certificate.NotAfter > now.Unix()
		opened, badge := route, any(nil)
		if opened.Scheme = "http"; secure && serves {
			opened.Scheme = "https"
		}
		if secure && https {
			badge = httpsBadge(certificate, now)
			// The next attempt after a failure can be hours away.
			if !serves && certificate.Status != "failed" && certificate.Status != "dns_mismatch" {
				poll = 10000
			}
		}
		routes = append(routes, inertia.P("scheme", route.Scheme, "host", route.Host, "port", strconv.FormatInt(route.Port, 10), "path", route.Path,
			"noindex", route.NoIndex, "displayUrl", route.URL(), "openUrl", opened.URL(), "redirectsToHttps", secure && p.workload.ForceHTTPS, "badge", badge))
	}

	addresses := []string{}
	for _, node := range members {
		if node.IsIngress && node.IP != "" {
			addresses = append(addresses, node.IP)
		}
	}
	if _, host := p.generated(cluster, members); update && host != "" {
		suggested = host
	}
	if name := phpvalue.OrEmpty(p.workload.InternalDNSName); name != "" {
		internal = inertia.P("kind", "application", "name", name, "suffix", workload.DNSSuffix, "stackAddress", p.stackAddress())
	}
	if cluster != nil && p.App.Serves("node-cluster.nodes") {
		nodesURL = p.Path("node-cluster.nodes", "cluster_uuid", cluster.UUID)
	}
	if len(routes) > 0 {
		form, err := p.optionsForm()
		if err != nil {
			return nil, err
		}
		options = inertia.P("form", form, "supported", true)
	}
	// The hosts that only redirect need DNS records too.
	hosts := append([]string{}, nodenetwork.Hosts(p.workload)...)
	for _, host := range nodenetwork.Hosts(p.workload) {
		for from, to := range nodenetwork.WWWRedirects(p.workload) {
			if to == host {
				hosts = append(hosts, from)
			}
		}
	}
	action := func(name string) string { return p.link("project.cluster-application.domains." + name) }
	return inertia.P("pollInterval", poll, "canUpdate", update, "routes", routes,
		"wwwRedirect", p.workload.WwwRedirect, "forceHttps", p.workload.ForceHTTPS, "permanentRedirect", p.workload.PermanentRedirect,
		"suggestedDomain", suggested, "internalDns", internal,
		"ingress", inertia.P("addresses", addresses, "nodesUrl", nodesURL, "tls", https, "routesV2", true),
		"dnsHosts", hosts,
		// Coolify does not manage the DNS records of these domains yet. Without rows the page hides the card.
		"dnsRecords", inertia.P("addresses", []any{}, "rows", []any{}),
		"options", options,
		"urls", inertia.P("add", action("add"), "update", action("update"), "remove", action("remove"), "generate", action("generate"),
			"redirects", action("redirects"), "internalDns", action("internal-dns-name"), "dnsRecords", "",
			"options", action("options"), "password", action("options.password"))), nil
}

func httpsBadge(certificate nodenetwork.Certificate, now time.Time) inertia.Props {
	badge := func(kind, label, tooltip string) inertia.Props {
		return inertia.P("type", kind, "label", label, "tooltip", strings.TrimSpace(tooltip))
	}
	retry := ""
	if certificate.NextAttemptAt > now.Unix() {
		retry = " Coolify tries again " + phptime.Ago(time.Unix(certificate.NextAttemptAt, 0), now) + "."
	}
	switch {
	case certificate.NotAfter > now.Unix():
		return badge("active", "HTTPS", "Let's Encrypt certificate valid until "+time.Unix(certificate.NotAfter, 0).UTC().Format("Mon, Jan 2, 2006 3:04 PM")+".")
	case certificate.Status == "dns_mismatch":
		return badge("dns", "DNS", certificate.Error+" Point the A record to an ingress server to get a certificate."+retry)
	case certificate.Status == "failed":
		return badge("failed", "HTTPS failed", certificate.Error+retry)
	}
	return badge("pending", "HTTPS pending", "The ingress gets a certificate within a few minutes. Until then, the domain is served over HTTP.")
}

// changing is the handler of a change of the domains page.
func changing(fn func(*page, apiwrite.Input) (*webauth.Response, error)) webauth.Handler {
	run := opened(func(p *page) (*webauth.Response, error) {
		if err := p.need(clusternode.Write); err != nil {
			return nil, err
		}
		if p.isDatabase() {
			return nil, webauth.Missing("NodeWorkload")
		}
		return fn(p, p.Form())
	})
	return func(c *webauth.Context) (*webauth.Response, error) {
		response, err := run(c)
		if refusal, ok := errors.AsType[*workload.Refusal](err); ok {
			return resources.Error(c, phpvalue.EscapeHTML(refusal.Message))
		}
		return response, err
	}
}

// saveIngress shows the first error at the field.
func (p *page) saveIngress(field, text string, change workload.SettingsChange) (*webauth.Response, error) {
	change.Sees = resourcepage.ConflictViewer{Context: p.Context}.Sees
	err := workload.SaveIngress(p.unit, p.workload.ID, change)
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		return nil, webauth.Fail(field, invalid.Errors.First())
	}
	if err != nil {
		return nil, err
	}
	return resources.Success(p.Context, text)
}

var domainFields = []apiwrite.FieldRules{apiwrite.F("scheme", "nullable|string"), apiwrite.F("host", "nullable|string"), apiwrite.F("path", "nullable|string")}

func domainOf(in apiwrite.Input, noindex bool) workload.Domain {
	return workload.ParseDomain(workload.Domain{Scheme: in.Text("scheme"), Host: in.Text("host"), Port: in.Text("port"), Path: in.Text("path"), NoIndex: noindex})
}

// AddDomain adds one domain.
var AddDomain = changing(func(p *page, in apiwrite.Input) (*webauth.Response, error) {
	if errs := in.Validate(nil, domainFields...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	return p.saveIngress("host", "Domain added. Ingress servers apply it without a redeploy.", workload.SettingsChange{
		Domains: func(list []workload.Domain) []workload.Domain { return append(list, domainOf(in, false)) },
	})
})

// UpdateDomain replaces one domain. The www redirect is a setting of all domains.
var UpdateDomain = changing(func(p *page, in apiwrite.Input) (*webauth.Response, error) {
	if errs := in.Validate(nil, append([]apiwrite.FieldRules{apiwrite.F("routeHost", "required|string"), apiwrite.F("routePath", "nullable|string"),
		apiwrite.F("noindex", "required|boolean"), apiwrite.F("wwwRedirect", "required|string")}, domainFields...)...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	www := in.Text("wwwRedirect")
	return p.saveIngress("host", "Domain saved. Ingress servers apply it without a redeploy.", workload.SettingsChange{
		Redirects: workload.Redirects{WWW: &www},
		Domains: func(list []workload.Domain) []workload.Domain {
			for i, domain := range list {
				if isRoute(in, domain) {
					list[i] = domainOf(in, in.Boolean("noindex", false))
				}
			}
			return list
		},
	})
})

// RemoveDomain removes one domain.
var RemoveDomain = changing(func(p *page, in apiwrite.Input) (*webauth.Response, error) {
	if errs := in.Validate(nil, apiwrite.F("routeHost", "required|string"), apiwrite.F("routePath", "nullable|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	return p.saveIngress("host", "Domain removed.", workload.SettingsChange{
		Domains: func(list []workload.Domain) (kept []workload.Domain) {
			for _, domain := range list {
				if !isRoute(in, domain) {
					kept = append(kept, domain)
				}
			}
			return kept
		},
	})
})

func isRoute(in apiwrite.Input, domain workload.Domain) bool {
	return domain.Host == in.Text("routeHost") && domain.Path == in.Text("routePath")
}

// GenerateDomain suggests a domain that works without a DNS record. It saves nothing.
var GenerateDomain = changing(func(p *page, _ apiwrite.Input) (*webauth.Response, error) {
	cluster, members, err := p.cluster()
	if err != nil {
		return nil, err
	}
	scheme, host := p.generated(cluster, members)
	if host == "" {
		return nil, webauth.Fail("host", "Turn on ingress for a server of the cluster to generate a domain.")
	}
	return resources.Toasts(p.Context, inertia.P("domain", inertia.P("scheme", scheme, "host", host)))
})

// SaveRedirects saves the redirect to HTTPS or the kind of the redirects.
var SaveRedirects = changing(func(p *page, in apiwrite.Input) (*webauth.Response, error) {
	if errs := in.Validate(nil, apiwrite.F("forceHttps", "required_without:permanentRedirect|boolean"),
		apiwrite.F("permanentRedirect", "required_without:forceHttps|boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	field, change := "permanentRedirect", workload.SettingsChange{}
	if in.Has("forceHttps") {
		field = "forceHttps"
		change.Redirects.HTTPS = new(in.Boolean(field, false))
	} else {
		change.Redirects.Permanent = new(in.Boolean(field, false))
	}
	return p.saveIngress(field, "Redirect saved. Ingress servers apply it without a redeploy.", change)
})

// SaveInternalDNSName renames the application in the network of the cluster.
var SaveInternalDNSName = changing(func(p *page, in apiwrite.Input) (*webauth.Response, error) {
	renamed, err := workload.RenameDNS(p.unit, p.workload.ID, in.Text("internalDnsName"))
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		return nil, webauth.Fail("internalDnsName", invalid.Errors.First())
	}
	if err != nil {
		return nil, err
	}
	if !renamed {
		return resources.Success(p.Context, "The internal DNS name did not change.")
	}
	return resources.Success(p.Context, "Internal DNS name updated. Update the applications that use the old name.")
})

// formOptions are the text fields of the options with their names in the REST API.
var formOptions = map[string]string{
	"http_basic_auth_username": "basicAuthUsername", "http_basic_auth_password": "basicAuthPassword", "ingress_allowed_ips": "allowedIps",
	"ingress_request_headers": "requestHeaders", "ingress_response_headers": "responseHeaders",
}

func (p *page) optionsForm() (inertia.Props, error) {
	// Header values and the password can be secrets, so only a user who can change them sees them.
	write, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	password, requestHeaders := "", ""
	if write {
		requestHeaders = headerLines(p.workload.IngressRequestHeaders)
		if p.workload.HTTPBasicAuthPassword != nil {
			password = p.workload.HTTPBasicAuthPassword.Text(p.unit.Crypt)
		}
	}
	ranges := []string{}
	stored, _ := p.workload.IngressAllowedIPs.Decode().([]any)
	for _, value := range stored {
		ranges = append(ranges, apiwrite.String(value))
	}
	return inertia.P("basicAuthEnabled", p.workload.IsHTTPBasicAuthEnabled, "basicAuthUsername", phpvalue.OrEmpty(p.workload.HTTPBasicAuthUsername),
		"basicAuthPassword", password, "allowedIps", strings.Join(ranges, "\n"), "requestHeaders", requestHeaders,
		"responseHeaders", headerLines(p.workload.IngressResponseHeaders), "gzipEnabled", p.workload.IsGzipEnabled, "stripPrefixEnabled", p.workload.IsStripprefixEnabled), nil
}

func headerLines(stored *models.JSON) string {
	list, _ := stored.Decode().([]any)
	lines := []string{}
	for _, item := range list {
		if header, ok := item.(*apiwrite.Map); ok && header != nil {
			lines = append(lines, apiwrite.String(header.Get("name"))+": "+apiwrite.String(header.Get("value")))
		}
	}
	return strings.Join(lines, "\n")
}

// parseHeaders reads "Name: Value" lines.
func parseHeaders(text string) (list []any, message string) {
	list = []any{}
	for i, line := range strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, value, found := strings.Cut(line, ":")
		if !found {
			return nil, "Line " + strconv.Itoa(i+1) + ` has no ":". Write each header as Name: Value.`
		}
		list = append(list, apiwrite.M("name", strings.TrimSpace(name), "value", strings.TrimSpace(value)))
	}
	return list, ""
}

// SaveOptions saves the proxy options of the form.
var SaveOptions = changing(func(p *page, in apiwrite.Input) (*webauth.Response, error) {
	errs := in.Validate(nil, apiwrite.F("basicAuthEnabled", "required|boolean"), apiwrite.F("gzipEnabled", "required|boolean"), apiwrite.F("stripPrefixEnabled", "required|boolean"),
		apiwrite.F("basicAuthUsername", "nullable|string"), apiwrite.F("basicAuthPassword", "nullable|string"), apiwrite.F("allowedIps", "nullable|string"),
		apiwrite.F("requestHeaders", "nullable|string"), apiwrite.F("responseHeaders", "nullable|string"))
	request, message := parseHeaders(in.Text("requestHeaders"))
	if message != "" {
		errs.Add("requestHeaders", message)
	}
	response, message := parseHeaders(in.Text("responseHeaders"))
	if message != "" {
		errs.Add("responseHeaders", message)
	}
	if errs.Any() {
		return nil, webauth.Errors(errs)
	}
	options := apiwrite.Input{Map: apiwrite.M("is_http_basic_auth_enabled", in.Get("basicAuthEnabled"), "http_basic_auth_username", in.Text("basicAuthUsername"),
		"http_basic_auth_password", phpvalue.OrNil(in.Text("basicAuthPassword")), "ingress_allowed_ips", workload.SplitRanges(in.Text("allowedIps")),
		"ingress_request_headers", request, "ingress_response_headers", response, "is_gzip_enabled", in.Get("gzipEnabled"), "is_stripprefix_enabled", in.Get("stripPrefixEnabled"))}
	err := workload.SaveIngress(p.unit, p.workload.ID, workload.SettingsChange{Options: &options})
	if invalid, ok := errors.AsType[*workload.Invalid](err); ok {
		shown := apiwrite.NewErrors()
		invalid.Errors.All(func(attribute, message string) {
			field, _, _ := strings.Cut(attribute, ".")
			if field = formOptions[field]; field == "" {
				field = "proxyOptions"
			}
			if !shown.Has(field) {
				shown.Add(field, message)
			}
		})
		return nil, webauth.Errors(shown)
	}
	if err != nil {
		return nil, err
	}
	if err := models.Refresh(p.unit.Ctx, p.workload); err != nil {
		return nil, err
	}
	values, err := p.optionsForm()
	if err != nil {
		return nil, err
	}
	return resources.Toasts(p.Context, inertia.P("saved", true, "values", values),
		resources.Toast{Type: "success", Title: "Success", Text: "Ingress options saved. Ingress servers apply them without a redeploy."})
})

// GenerateBasicAuthPassword suggests a password. It saves nothing.
var GenerateBasicAuthPassword = changing(func(p *page, _ apiwrite.Input) (*webauth.Response, error) {
	return resources.Toasts(p.Context, inertia.P("password", workload.GeneratePassword()))
})
