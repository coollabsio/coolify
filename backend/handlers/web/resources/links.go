package resources

import (
	"regexp"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/config"
	"app/internal/dns"
	"app/internal/envvars"
	"app/internal/gitsource"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webplace"
	"app/models"
)

// publicURLs is Application::publicUrls().
func (p *Page) publicURLs() ([]string, error) {
	settings, err := p.Settings()
	if err != nil {
		return nil, err
	}
	if labels := p.Record.Text("custom_labels"); p.Record.Text("build_pack") != "dockercompose" && settings != nil && !settings.IsContainerLabelReadonlyEnabled && phpvalue.Filled(labels) {
		if urls := dns.LabelURLs(labels); len(urls) > 0 {
			return urls, nil
		}
	}
	var urls []string
	for _, url := range strings.Split(p.Record.Text("fqdn"), ",") {
		if url = phpvalue.Trim(url); apiwrite.Bool(url) {
			urls = append(urls, url)
		}
	}
	return urls, nil
}

// composeDomains are the domains in the column docker_compose_domains, one entry for each Compose service.
func composeDomains(stored string) (domains []string) {
	services, _ := php.DecodeJSON(stored).(*php.Array)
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
	previews, err := models.List[models.ApplicationPreview](p.Unit.Ctx, "pull_request_id DESC", "application_id=$1", p.Record.ID())
	if err != nil {
		return nil, err
	}
	settings, err := p.Settings()
	if err != nil {
		return nil, err
	}
	domains, isCompose := composeDomains(p.Record.Text("docker_compose_domains")), p.Record.Text("build_pack") == "dockercompose"
	mappings := p.portMappings()
	if settings != nil && settings.IsRawComposeDeploymentEnabled || len(production)+len(domains)+len(previews)+len(mappings) == 0 {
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
		app, err := models.Of[models.Application](p.Record)
		if err != nil {
			return nil, err
		}
		if branch := gitsource.BranchURL(app, source); branch != "" {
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
		mark := badge("preview", "PR #"+strconv.FormatInt(preview.PullRequestID, 10))
		if isCompose {
			for _, domain := range composeDomains(phpvalue.OrEmpty(preview.DockerComposeDomains)) {
				add(domain, mark)
			}
		} else if fqdn := phpvalue.OrEmpty(preview.FQDN); apiwrite.Bool(fqdn) {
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
	parts, err := models.List[models.ServiceApplication](p.Unit.Ctx, "ctid", "service_id=$1", p.Record.ID())
	if err != nil || len(parts) == 0 {
		return links, err
	}
	service, err := composestore.LoadService(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	for _, part := range parts {
		for _, state := range service.State.Parts {
			if state.IsDatabase || int64(state.ID) != part.ID {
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
			if domains := phpvalue.OrEmpty(part.FQDN); apiwrite.Bool(domains) {
				for _, domain := range strings.Split(domains, ",") {
					links = append(links, compose.URLWithoutPort(domain))
				}
			}
			if ports := phpvalue.OrEmpty(part.Ports); apiwrite.Bool(ports) {
				base, err := p.baseURL()
				if err != nil {
					return nil, err
				}
				for _, port := range strings.Split(ports, ",") {
					host, err := p.publishedPort(port)
					if err != nil {
						return nil, err
					}
					if host != "" {
						links = append(links, base+":"+host)
					}
				}
			}
		}
	}
	return links, nil
}

var portVariable = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(:?-)(\d*))?\}:`)

func (p *Page) publishedPort(mapping string) (string, error) {
	if !strings.HasPrefix(mapping, "${") {
		port, _, _ := strings.Cut(mapping, ":")
		return port, nil
	}
	match := portVariable.FindStringSubmatch(mapping)
	if match == nil {
		return "", nil
	}
	owner, err := envvars.OwnerOf(p.Unit, p.Record)
	if err != nil {
		return "", err
	}
	variable, err := owner.Find(match[1], false)
	if err != nil {
		return "", err
	}
	port := match[3]
	if variable != nil {
		allowed, err := p.Can("viewSensitive")
		if err != nil || !allowed || variable.IsShownOnce {
			return "", err
		}
		value, err := owner.RealValue(variable, owner.ReadableBy(p.Unit.Principal()))
		if err != nil {
			return "", err
		}
		if match[2] != ":-" || !apiwrite.Blank(phpvalue.OrEmpty(value)) {
			port = phpvalue.OrEmpty(value)
		}
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return "", nil
	}
	return port, nil
}

// baseURL is base_url(withPort: false).
func (p *Page) baseURL() (string, error) {
	settings, err := models.FirstOrFail[models.InstanceSettings](p.Unit.Ctx, "", "id=0")
	if err != nil {
		return "", err
	}
	fqdn, ipv4, ipv6 := phpvalue.OrEmpty(settings.FQDN), phpvalue.OrEmpty(settings.PublicIPv4), phpvalue.OrEmpty(settings.PublicIPv6)
	switch {
	case apiwrite.Bool(fqdn):
		return fqdn, nil
	case apiwrite.Bool(ipv4) && p.App.Env == "local":
		return "http://localhost", nil
	case apiwrite.Bool(ipv4):
		return "http://" + ipv4, nil
	case apiwrite.Bool(ipv6):
		return "http://[" + ipv6 + "]", nil
	}
	return config.Get().App.URL, nil
}
