package webresource

import (
	"cmp"
	"os"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/dns"
	"app/internal/gitsource"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webplace"
)

// publicURLs is Application::publicUrls().
func (p *Page) publicURLs() ([]string, error) {
	readonly, err := p.setting("is_container_label_readonly_enabled")
	if err != nil {
		return nil, err
	}
	if labels := p.Record.Text("custom_labels"); p.Record.Text("build_pack") != "dockercompose" && readonly == false && phpvalue.Filled(labels) {
		if urls := dns.LabelURLs(labels); len(urls) > 0 {
			return urls, nil
		}
	}
	var urls []string
	for _, url := range strings.Split(p.Record.Text("fqdn"), ",") {
		if url = phpvalue.Trim(url); filled(url) {
			urls = append(urls, url)
		}
	}
	return urls, nil
}

// composeDomains are the domains in docker_compose_domains, one entry for each Compose service.
func composeDomains(rec *apiwrite.Record) (domains []string) {
	services, _ := php.DecodeJSON(apiwrite.String(rec.Raw("docker_compose_domains"))).(*php.Array)
	if services == nil {
		return nil
	}
	for _, service := range services.Values() {
		entry, _ := service.(*php.Array)
		if entry == nil || !php.Truthy(entry.Get("domain")) {
			continue
		}
		domains = append(domains, strings.Split(php.String(entry.Get("domain")), ",")...)
	}
	return domains
}

func badge(class, text string) inertia.Props {
	return inertia.P("class", "deployment-badge-"+class, "text", text)
}

// applicationLinks are the entries of the Links menu, or nil for "No links available".
func (p *Page) applicationLinks() (any, error) {
	production, err := p.publicURLs()
	if err != nil {
		return nil, err
	}
	previews, err := p.Unit.List("application_preview", "pull_request_id DESC", "application_id=$1", p.Record.ID())
	if err != nil {
		return nil, err
	}
	raw, err := p.setting("is_raw_compose_deployment_enabled")
	if err != nil {
		return nil, err
	}
	domains, isCompose := composeDomains(p.Record), p.Record.Text("build_pack") == "dockercompose"
	mappings := p.portMappings()
	if raw == true || len(production)+len(domains)+len(previews)+len(mappings) == 0 {
		return nil, nil
	}
	links := []inertia.Props{}
	add := func(url string, badge any) {
		url = compose.URLWithoutPort(url)
		links = append(links, inertia.P("href", url, "label", url, "badge", badge, "git", nil))
	}
	if p.gitBased() {
		var source *apiwrite.Record
		class := ""
		for _, kind := range []string{"github_app", "gitlab_app", "gitea_app"} {
			if model := apiwrite.ModelOf(kind); p.Record.Raw("source_type") == model.Class {
				if source, err = webplace.First(p.Unit, kind, "id", "id=$1", p.Record.Raw("source_id")); err != nil {
					return nil, err
				}
				if source != nil {
					class = model.Class
				}
			}
		}
		if branch := gitsource.BranchURL(p.Record, source); branch != "" {
			links = append(links, inertia.P("href", branch, "label", "Git Repository", "badge", nil, "git", class))
		}
	}
	if isCompose {
		for _, domain := range domains {
			add(domain, badge("production", "Production"))
		}
	}
	for _, url := range production {
		add(url, badge("production", "Production"))
	}
	for _, preview := range previews {
		mark := badge("preview", "PR #"+preview.Text("pull_request_id"))
		if isCompose {
			for _, domain := range composeDomains(preview) {
				add(domain, mark)
			}
		} else if fqdn := preview.Text("fqdn"); filled(fqdn) {
			add(fqdn, mark)
		}
	}
	return p.portLinks(links, mappings)
}

func (p *Page) portMappings() []string {
	if p.Record.Raw("ports_mappings") == nil {
		return nil
	}
	return strings.Split(p.Record.Text("ports_mappings"), ",")
}

func (p *Page) portLinks(links []inertia.Props, mappings []string) (any, error) {
	if len(mappings) == 0 {
		return links, nil
	}
	host, err := p.Host()
	if err != nil || host == nil {
		return links, err
	}
	extra, err := p.extraHosts()
	if err != nil {
		return nil, err
	}
	for _, mapping := range mappings {
		port, _, _ := strings.Cut(mapping, ":")
		if host.ID == 0 {
			links = append(links, inertia.P("href", "http://localhost:"+port, "label", "Port "+mapping, "badge", nil, "git", nil))
			continue
		}
		add := func(ip string) {
			address := apiwrite.HostForURL(ip) + ":" + port
			links = append(links, inertia.P("href", "http://"+address, "label", address, "badge", nil, "git", nil))
		}
		add(host.IP)
		for _, h := range extra {
			add(h.IP)
		}
	}
	return links, nil
}

// serviceLinks is View\Components\Services\Links.
func (p *Page) serviceLinks() ([]string, error) {
	links := []string{}
	parts, err := p.Unit.List("service_application", "ctid", "service_id=$1", p.Record.ID())
	if err != nil || len(parts) == 0 {
		return links, err
	}
	service, err := composestore.LoadService(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	for _, part := range parts {
		for _, state := range service.State.Parts {
			if state.IsDatabase || int64(state.ID) != part.ID() {
				continue
			}
			urls, special, err := service.State.EndpointLinks(state, apiwrite.Int(p.Record.Raw("compose_parsing_version")))
			if err != nil {
				return nil, err
			}
			if len(service.State.Changes) > 0 {
				if err := service.Save(); err != nil {
					return nil, err
				}
			}
			if special {
				for _, url := range urls {
					links = append(links, compose.URLWithoutPort(url))
				}
				continue
			}
			if domains := part.Text("fqdn"); filled(domains) {
				for _, domain := range strings.Split(domains, ",") {
					links = append(links, compose.URLWithoutPort(domain))
				}
			}
			if ports := part.Text("ports"); filled(ports) {
				base, err := p.baseURL()
				if err != nil {
					return nil, err
				}
				for _, port := range strings.Split(ports, ",") {
					port, _, _ = strings.Cut(port, ":")
					links = append(links, base+":"+port)
				}
			}
		}
	}
	return links, nil
}

// baseURL is base_url(withPort: false).
func (p *Page) baseURL() (string, error) {
	var fqdn, ipv4, ipv6 string
	err := p.Unit.Tx.QueryRowContext(p.Unit.Ctx, "SELECT COALESCE(fqdn,''),COALESCE(public_ipv4,''),COALESCE(public_ipv6,'') FROM instance_settings WHERE id=0").Scan(&fqdn, &ipv4, &ipv6)
	switch {
	case err != nil || filled(fqdn):
		return fqdn, err
	case filled(ipv4) && p.App.Env == "local":
		return "http://localhost", nil
	case filled(ipv4):
		return "http://" + ipv4, nil
	case filled(ipv6):
		return "http://[" + ipv6 + "]", nil
	}
	return cmp.Or(os.Getenv("APP_URL"), "http://localhost"), nil
}
