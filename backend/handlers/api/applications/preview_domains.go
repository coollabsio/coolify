package applications

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/dns"
	"app/internal/domains"
	"app/internal/phpvalue"
	"app/models"
)

var redirects = []any{"www", "non-www", "both"}

// serviceDomain is an entry of docker_compose_domains.
type serviceDomain struct {
	name, domain string
	redirect     any // nil or one of redirects.
}

func UpdatePreview(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	app, err := routedApplication(c, "update")
	if err != nil {
		return nil, err
	}
	preview, err := preview(c, app)
	if err != nil {
		return nil, err
	}
	isCompose, field := app.Text("build_pack") == "dockercompose", "domains"
	rules := []apiwrite.FieldRules{apiwrite.F("force_domain_override", "boolean")}
	domainRules := apiwrite.RulesOf("applicationDomainRules()")
	if isCompose {
		field = "docker_compose_domains"
		rules = append(rules, apiwrite.F("domains", "missing"), apiwrite.F(field, "present|array"), apiwrite.F(field+".*", "array:name,domain,redirect"),
			apiwrite.F(field+".*.name", "required|string|distinct"), apiwrite.F(field+".*.domain", domainRules...), apiwrite.F(field+".*.redirect", "nullable|string|in:www,non-www,both"))
	} else {
		rules = append(rules, apiwrite.F("domains", append([]any{"present"}, domainRules...)...), apiwrite.F("docker_compose_domains", "missing"))
	}
	if errs := in.Validate(nil, rules...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}

	var services []serviceDomain
	var wanted *string
	if isCompose {
		if services, err = requestedServices(app, preview, in); err != nil {
			return nil, err
		}
		var all []string
		for _, service := range services {
			if apiwrite.Bool(service.domain) {
				all = append(all, service.domain)
			}
		}
		if text := strings.Join(all, ","); apiwrite.Bool(text) {
			wanted = &text
		}
	} else {
		wanted = compose.NormalizeDomains(in.Text("domains"))
	}
	submitted := withoutPorts(wanted)
	for i, url := range submitted {
		if slices.Contains(submitted[:i], url) {
			return nil, apiwrite.InvalidField(field, "The same domain cannot be configured more than once.")
		}
	}
	fqdn, ports := compose.NormalizeDomainPorts(wanted, nil)
	urls := compose.DomainList(fqdn)
	conflicts, err := domains.Conflicts(c, urls, "")
	if err != nil {
		return nil, err
	}
	if len(conflicts) == 0 && !in.Boolean("force_domain_override", false) {
		if conflicts, err = previewConflicts(c, preview, urls); err != nil {
			return nil, err
		}
	}
	if len(conflicts) > 0 && !in.Boolean("force_domain_override", false) {
		return nil, apiwrite.Fail(409, apiwrite.M("message", "Domain conflicts detected. Use force_domain_override=true to proceed.", "conflicts", conflicts,
			"warning", "Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior."))
	}

	record, err := models.Record(c.Ctx, preview)
	if err != nil {
		return nil, err
	}
	previous := dns.HostnamesOf(record)
	var overrides, domain any
	if ports != nil {
		if overrides, err = apiwrite.Decode([]byte(php.EncodeJSON(ports))); err != nil {
			return nil, err
		}
	}
	if fqdn != nil {
		domain = *fqdn
	}
	values := apiwrite.M("domain_port_overrides", overrides, "fqdn", domain)
	var shown any
	if isCompose {
		stored, list := php.NewArray(), []any{}
		for _, service := range services {
			domain := strings.Join(withoutPorts(&service.domain), ",")
			entry, item := php.Map("domain", domain), apiwrite.M("name", service.name, "domain", domain)
			if service.redirect != nil {
				entry.Set("redirect", service.redirect)
				item.Set("redirect", service.redirect)
			}
			stored.Set(service.name, entry)
			list = append(list, item)
		}
		values.Set("docker_compose_domains", php.EncodeJSON(stored))
		shown = list
	}
	if err := record.Fill(values); err != nil {
		return nil, err
	}
	if err := c.Save(record); err != nil {
		return nil, err
	}
	if err := dns.New(c.Unit).QueueReleaseOfRemoved(record, previous, c.P.TeamID); err != nil {
		return nil, err
	}
	if err := c.Audit("api.application.preview_updated", apiwrite.M("team_id", c.P.TeamID, "application_uuid", app.UUID(),
		"pull_request_id", preview.PullRequestID, "changed_fields", []any{field})); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("uuid", preview.UUID, "pull_request_id", preview.PullRequestID, "domains", preview.FQDN,
		"docker_compose_domains", shown, "domain_port_overrides", preview.DomainPortOverrides.Decode()))
}

func withoutPorts(domains *string) []string {
	urls := compose.DomainList(domains)
	for i, url := range urls {
		urls[i] = compose.DomainWithoutPort(url)
	}
	return urls
}

// requestedServices gives every service without a database image, with the
// domains of the request. A redirect stays when the request does not name one.
func requestedServices(app *apiwrite.Resource, preview *models.ApplicationPreview, in apiwrite.Input) ([]serviceDomain, error) {
	const field = "docker_compose_domains"
	names, found, err := compose.PublicServiceNames(app.Text("docker_compose_raw"))
	if err != nil {
		return nil, apiwrite.InvalidField(field, "The Docker Compose configuration could not be parsed.")
	}
	if !found {
		return nil, apiwrite.InvalidField(field, "The Docker Compose configuration must define at least one service.")
	}
	existing, _ := php.DecodeJSON(phpvalue.OrEmpty(preview.DockerComposeDomains)).(*php.Array)
	redirect := func(name string, item *apiwrite.Map) any {
		var value any
		if item != nil && item.Has("redirect") {
			value = item.Get("redirect")
		} else if entry := existing; entry != nil && entry.Array(name) != nil {
			value = entry.Array(name).Get("redirect")
		}
		if !slices.Contains(redirects, value) {
			return nil
		}
		return value
	}
	services := make([]serviceDomain, len(names))
	for i, name := range names {
		services[i] = serviceDomain{name: name, redirect: redirect(name, nil)}
	}
	var items []any
	switch list := in.Get(field).(type) {
	case []any:
		items = list
	case *apiwrite.Map:
		for _, key := range list.Keys() {
			items = append(items, list.Get(key))
		}
	}
	for _, value := range items {
		item := value.(*apiwrite.Map)
		name := apiwrite.String(item.Get("name"))
		i := slices.Index(names, name)
		if i < 0 {
			return nil, apiwrite.InvalidField(field, "One or more Docker Compose services are invalid.")
		}
		services[i] = serviceDomain{name: name, redirect: redirect(name, item)}
		if domain := compose.NormalizeDomains(apiwrite.String(item.Get("domain"))); domain != nil {
			services[i].domain = *domain
		}
	}
	return services, nil
}

// previewConflicts finds the first other preview of the team that uses one of
// the domains. A limited token sees only the previews of its applications.
func previewConflicts(c *apiwrite.Call, preview *models.ApplicationPreview, urls []string) ([]any, error) {
	if len(urls) == 0 {
		return nil, nil
	}
	rows, err := c.Tx.QueryContext(c.Ctx, `SELECT v.uuid,v.pull_request_id,v.fqdn,p.uuid,e.uuid,a.uuid FROM application_previews v
 JOIN applications a ON a.id=v.application_id JOIN environments e ON e.id=a.environment_id JOIN projects p ON p.id=e.project_id
 WHERE p.team_id=$1 AND a.deleted_at IS NULL AND v.deleted_at IS NULL AND v.id<>$2 AND v.fqdn IS NOT NULL ORDER BY v.id`, c.P.TeamID, preview.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var uuid, pullRequest, fqdn, project, environment, application string
		if err := rows.Scan(&uuid, &pullRequest, &fqdn, &project, &environment, &application); err != nil {
			return nil, err
		}
		if !c.P.CanReadResource(project, environment, application) {
			continue
		}
		used := withoutPorts(&fqdn)
		if i := slices.IndexFunc(used, func(url string) bool { return slices.Contains(urls, url) }); i >= 0 {
			return []any{apiwrite.M("domain", used[i], "resource_name", "Preview deployment #"+pullRequest, "resource_uuid", uuid,
				"resource_type", "application", "message", "Domain is already in use by another preview deployment.")}, nil
		}
	}
	return nil, rows.Err()
}
