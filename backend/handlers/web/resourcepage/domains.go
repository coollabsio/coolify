package resourcepage

import (
	"regexp"
	"slices"
	"strings"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/domains"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
)

// SslipWarned is sslipDomainWarning().
func SslipWarned(domains string) bool {
	return slices.ContainsFunc(strings.Split(domains, ","), func(domain string) bool {
		return strings.Contains(domain, "https") && strings.Contains(domain, "sslip")
	})
}

// DomainParts reads the parts of a domain that the form sent.
func DomainParts(in apiwrite.Input) compose.DomainParts {
	parts, _ := in.Get("parts").(*apiwrite.Map)
	text := func(name string) string { return apiwrite.String(parts.Get(name)) }
	scheme := "https"
	if php.Lower(php.TrimSpace(text("scheme"))) == "http" {
		scheme = "http"
	}
	return compose.DomainParts{Scheme: scheme, Host: text("host"), Port: text("port"), Path: text("path")}
}

var LeadingWWW = regexp.MustCompile(`(?i)^www\.`)

// HostOf is parse_url($url, PHP_URL_HOST).
func HostOf(url string) string {
	parts, _ := phpvalue.ParseURL(url)
	return parts.Host
}

func ShownHost(url string) string {
	if host := HostOf(url); host != "" {
		return host
	}
	return url
}

// CheckedToast tells the result of a DNS check. The host is HTML.
func CheckedToast(status, host string) resources.Toast {
	switch status {
	case "ok":
		return Success("DNS is configured correctly for " + host + ".")
	case "failed":
		return Failure("DNS is not configured for " + host + ". Review the required DNS record. If you changed it recently, DNS propagation can take some time, so please try again later.")
	}
	return resources.Toast{Type: "info", Title: "Info", Text: "DNS check skipped for " + host + "."}
}

func SameService(a, b *string) bool { return a == b || a != nil && b != nil && *a == *b }

// SplitDomains is PreviewDomainEditor::splitDomains().
func SplitDomains(domains *string) (list []string) {
	if domains == nil {
		return nil
	}
	for domain := range strings.SplitSeq(*domains, ",") {
		if domain = php.TrimSpace(domain); apiwrite.Bool(domain) {
			list = append(list, domain)
		}
	}
	return list
}

func DecodedDomains(rec *apiwrite.Record) *php.Array {
	return ComposeDomains(rec.Text("docker_compose_domains"))
}

// ComposeDomains decodes the column docker_compose_domains.
func ComposeDomains(text string) *php.Array {
	if domains, ok := php.DecodeJSON(text).(*php.Array); ok {
		return domains
	}
	return php.NewArray()
}

func TextPointer(rec *apiwrite.Record, field string) *string {
	if rec.Raw(field) == nil {
		return nil
	}
	return new(rec.Text(field))
}

func Pointed(text *string) any {
	if text == nil {
		return nil
	}
	return *text
}

func PositivePort(text string) *int {
	text = php.TrimSpace(text)
	if text == "" || strings.Trim(text, "0123456789") != "" || php.Int(text) <= 0 {
		return nil
	}
	return new(php.Int(text))
}

// InternalPorts is $application->availableInternalPorts().
func InternalPorts(app *apiwrite.Record, settings *models.ApplicationSetting, service string) (ports []int) {
	if app.Text("build_pack") == "dockercompose" {
		return compose.ServicePorts(app.Text("docker_compose_raw"), service)
	}
	add := func(value any) {
		if port := php.Int(value); php.IsNumeric(value) && port > 0 && !slices.Contains(ports, port) {
			ports = append(ports, port)
		}
	}
	if settings.IsStatic {
		add(80)
	} else if app.Raw("ports_exposes") != nil {
		for port := range strings.SplitSeq(app.Text("ports_exposes"), ",") {
			add(port)
		}
	}
	if overrides := composestore.PortOverrides(app); overrides != nil {
		for _, port := range overrides.Values() {
			add(port)
		}
	}
	for _, url := range SplitDomains(TextPointer(app, "fqdn")) {
		add(compose.SplitDomain(url).Port)
	}
	slices.Sort(ports)
	return ports
}

func PartsProp(parts compose.DomainParts) inertia.Props {
	return inertia.P("scheme", parts.Scheme, "host", parts.Host, "port", parts.Port, "path", parts.Path)
}

const ManyDomains = "Some services do not support multiple domains, which can lead to problems and is NOT RECOMMENDED.<br><br>Only use multiple domains if you know what you are doing."

const SslipWarning = "Your configuration is saved, but sslip domain with https is <span class='dark:text-red-500 text-red-500 font-bold'>NOT</span> recommended, because Let's Encrypt servers with this public domain are rate limited (SSL certificate validation will fail). <br><br>Use your own domain instead."

// ConflictViewer finds what the user may see in the domain conflicts.
type ConflictViewer struct{ Context *webauth.Context }

func (v ConflictViewer) Sees(place domains.Place) (bool, error) {
	allowed, err := v.Context.AccessTo(place.Team)
	return err == nil && allowed.Allows("read", place.Project, place.Environment, place.Resource), err
}

func (v ConflictViewer) Link(kind string, place domains.Place) string {
	return v.Context.RouteURL("project."+kind+".configuration", "project_uuid", place.Project, "environment_uuid", place.Environment, kind+"_uuid", place.Resource)
}
