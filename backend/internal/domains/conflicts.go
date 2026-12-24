// Package domains finds the resources that already use a domain. It ports
// bootstrap/helpers/domains.php for applications and services.
package domains

import (
	"database/sql"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/dns"
)

var (
	scheme        = regexp.MustCompile(`(?i)^https?://`)
	containerPort = regexp.MustCompile(`^([^/:\[]+|\[[^\]]+\]):\d+`)
)

// withoutSlash is beforeLast('/') for a domain that ends with a slash.
func withoutSlash(domain string) string { return strings.TrimSuffix(domain, "/") }

// conflictKey is domainConflictKey(). The port is the container port, so it is
// not part of the public address.
func conflictKey(domain string) string {
	return containerPort.ReplaceAllString(scheme.ReplaceAllString(withoutSlash(domain), ""), "$1")
}

// Conflicts is checkIfDomainIsAlreadyUsedViaAPI(): the resources of the token
// team and the instance itself that use one of the domains. except is the UUID
// of the application or service application that gets the domains. A resource
// that the caller cannot see has no name in the result.
func Conflicts(c *apiwrite.Call, wanted []string, except string) ([]any, error) {
	keys := map[string]bool{}
	for _, domain := range wanted {
		keys[conflictKey(withoutSlash(domain))] = true
	}
	conflicts := []any{}
	applications, err := c.List("application", "name,id", "environment_id IN (SELECT e.id FROM environments e JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1) AND uuid<>$2", c.P.TeamID, except)
	if err != nil {
		return nil, err
	}
	for _, app := range applications {
		entries, err := applicationEntries(c, app)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !keys[conflictKey(entry.domain)] {
				continue
			}
			shown, err := visible(c, app)
			if err != nil {
				return nil, err
			}
			if !shown {
				conflicts = append(conflicts, hidden(entry.domain, "application"))
				continue
			}
			message := "Domain " + entry.domain + " is already in use by application '" + app.Text("name") + "'"
			if php.Truthy(entry.service) {
				message += " (service: " + entry.service + ")"
			}
			conflict := apiwrite.M("domain", entry.domain, "resource_name", app.Get("name"), "resource_uuid", app.UUID(), "resource_type", "application", "message", message)
			if php.Truthy(entry.service) {
				conflict.Set("service_name", entry.service)
			}
			conflicts = append(conflicts, conflict)
		}
	}
	parts, err := c.List("service_application", "name,id", `service_id IN (SELECT s.id FROM services s JOIN environments e ON e.id=s.environment_id
 JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1 AND s.deleted_at IS NULL) AND uuid<>$2 AND fqdn<>''`, c.P.TeamID, except)
	if err != nil {
		return nil, err
	}
	for _, part := range parts {
		for domain := range strings.SplitSeq(part.Text("fqdn"), ",") {
			if domain = withoutSlash(domain); domain == "" || !keys[conflictKey(domain)] {
				continue
			}
			services, err := c.List("service", "id", "id=$1", part.Raw("service_id"))
			if err != nil || len(services) == 0 {
				return nil, err
			}
			shown, err := visible(c, services[0])
			if err != nil {
				return nil, err
			}
			if !shown {
				conflicts = append(conflicts, hidden(domain, "service"))
				continue
			}
			conflicts = append(conflicts, apiwrite.M("domain", domain, "resource_name", services[0].Get("name"), "resource_uuid", part.UUID(), "resource_type", "service",
				"message", "Domain "+domain+" is already in use by service '"+services[0].Text("name")+"'"))
		}
	}
	var instance sql.NullString
	if err := c.Tx.QueryRowContext(c.Ctx, "SELECT fqdn FROM instance_settings WHERE id=0").Scan(&instance); err != nil {
		return nil, err
	}
	if domain := withoutSlash(instance.String); php.Truthy(instance.String) && keys[conflictKey(domain)] {
		conflicts = append(conflicts, apiwrite.M("domain", domain, "resource_name", "Coolify Instance", "resource_uuid", nil, "resource_type", "instance",
			"message", "Domain "+domain+" is already in use by this Coolify instance"))
	}
	return conflicts, nil
}

func hidden(domain, kind string) *apiwrite.Map {
	return apiwrite.M("domain", domain, "resource_name", "another resource", "resource_link", nil, "resource_uuid", nil, "resource_type", kind,
		"message", "Domain "+domain+" is already in use by another resource in this team")
}

// visible is the gate "view" for a resource of the team.
func visible(c *apiwrite.Call, rec *apiwrite.Record) (bool, error) {
	if c.R == nil {
		return true, nil // A job has no user, so nothing is hidden.
	}
	var project, environment string
	err := c.Tx.QueryRowContext(c.Ctx, "SELECT p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", rec.Raw("environment_id")).Scan(&project, &environment)
	return c.P.Allows("read", project, environment, rec.UUID()), err
}

type entry struct{ domain, service string }

// applicationEntries is applicationDomainEntries().
func applicationEntries(c *apiwrite.Call, app *apiwrite.Record) ([]entry, error) {
	var urls []string
	if app.Text("build_pack") != "dockercompose" && !apiwrite.Blank(app.Raw("custom_labels")) {
		settings, err := c.List("application_setting", "id", "application_id=$1", app.ID())
		if err != nil {
			return nil, err
		}
		if len(settings) > 0 && settings[0].Raw("is_container_label_readonly_enabled") == false {
			urls = dns.LabelURLs(app.Text("custom_labels"))
		}
	}
	if len(urls) == 0 {
		for url := range strings.SplitSeq(app.Text("fqdn"), ",") {
			if url = php.StrTrim(url); php.Truthy(url) {
				urls = append(urls, url)
			}
		}
	}
	var entries []entry
	for _, url := range urls {
		entries = append(entries, entry{domain: trimSlashes(url)})
	}
	if app.Text("build_pack") != "dockercompose" {
		return entries, nil
	}
	services, _ := php.DecodeJSON(app.Text("docker_compose_domains")).(*php.Array)
	if services == nil {
		return entries, nil
	}
	for _, key := range services.Keys() {
		value := services.Get(key)
		if options, ok := value.(*php.Array); ok {
			value = options.Get("domain")
		}
		domains, _ := value.(string)
		for domain := range strings.SplitSeq(domains, ",") {
			if domain != "" {
				entries = append(entries, entry{trimSlashes(domain), php.String(key)})
			}
		}
	}
	return entries, nil
}

// trimSlashes is finish('/')->beforeLast('/').
func trimSlashes(url string) string { return strings.TrimRight(url, "/") }

// RequestErrors checks all URLs of one request, which can name several containers.
func RequestErrors(urls []string, force bool) []string {
	errs := compose.DomainErrors(strings.Join(urls, ","))
	var normalized, duplicates []string
	if text := compose.NormalizeDomains(strings.Join(urls, ",")); text != nil {
		normalized = compose.DomainList(text)
	}
	for i, url := range normalized {
		if slices.Contains(normalized[:i], url) && !slices.Contains(duplicates, url) {
			duplicates = append(duplicates, url)
		}
	}
	if len(duplicates) > 0 && !force {
		errs = append(errs, "The current request contains conflicting URLs across containers: "+strings.Join(duplicates, ", ")+". Use force_domain_override=true to proceed.")
	}
	return errs
}
