package previews

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/dns"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/previews"
	"app/models"
)

// domainRow is one domain of a preview in PreviewDomainEditor. service is nil without Docker Compose.
type domainRow struct {
	url, redirect   string
	service         *string
	port            *int
	overridden      bool
	status, message string
	checkID         *string
}

func (r domainRow) key() string { return statusKey(r.url, r.service) }

func statusKey(url string, service *string) string {
	name := ""
	if service != nil {
		name = *service
	}
	sum := sha256.Sum256([]byte(url + "|" + name))
	return hex.EncodeToString(sum[:])
}

// previewEditor is PreviewDomainEditor: it reads and changes the domains of a preview.
type previewEditor struct {
	u           *apiwrite.Unit
	app         *apiwrite.Record
	preview     *models.ApplicationPreview
	ports       *php.Array // The port overrides with the changes that persist() saves, nil without one.
	settings    *models.ApplicationSetting
	team        int64
	manyServers bool
}

func newPreviewEditor(p *resources.Page, preview *models.ApplicationPreview) (*previewEditor, error) {
	settings, err := resourcepage.Of(p).Settings(p.Unit)
	if err != nil {
		return nil, err
	}
	many, err := p.Unit.Exists("additional_destinations d JOIN servers s ON s.id=d.server_id WHERE d.application_id=$1 AND s.deleted_at IS NULL", p.Record.ID())
	return &previewEditor{p.Unit, p.Record, preview, previews.PortOverrides(preview), settings, p.TeamID, many}, err
}

func (e *previewEditor) refresh() error {
	if err := models.Refresh(e.u.Ctx, e.preview); err != nil {
		return err
	}
	e.ports = previews.PortOverrides(e.preview)
	return nil
}

func (e *previewEditor) isCompose() bool { return e.app.Text("build_pack") == "dockercompose" }

func (e *previewEditor) rows() ([]domainRow, error) {
	if err := e.refresh(); err != nil {
		return nil, err
	}
	statuses, _ := e.preview.DomainDNSStatuses.Decode().(*apiwrite.Map)
	rows := []domainRow{}
	if !e.isCompose() {
		for _, url := range resourcepage.SplitDomains(e.preview.FQDN) {
			rows = append(rows, e.row(url, nil, statuses))
		}
		return rows, nil
	}
	domains := resourcepage.ComposeDomains(phpvalue.OrEmpty(e.preview.DockerComposeDomains))
	for _, service := range domains.StringKeys() {
		for _, url := range resourcepage.SplitDomains(compose.DomainText(domains.Get(service))) {
			rows = append(rows, e.row(url, &service, statuses))
		}
	}
	return rows, nil
}

func (e *previewEditor) row(url string, service *string, statuses *apiwrite.Map) domainRow {
	r := domainRow{url: url, service: service, redirect: "both", status: "pending", message: "DNS has not been checked yet."}
	if saved, _ := statuses.Get(r.key()).(*apiwrite.Map); saved != nil {
		if value := saved.Get("status"); value != nil {
			r.status = apiwrite.String(value)
		}
		if value := saved.Get("message"); value != nil {
			r.message = apiwrite.String(value)
		}
		if value := saved.Get("check_id"); value != nil {
			r.checkID = new(apiwrite.String(value))
		}
	}
	r.port, r.overridden = e.internalPort(url, service)
	if e.isCompose() && service != nil {
		domains := phpvalue.OrEmpty(e.preview.DockerComposeDomains)
		if apiwrite.Int(e.app.Raw("compose_parsing_version")) < 3 {
			domains = e.app.Text("docker_compose_domains")
		}
		if entry := resourcepage.ComposeDomains(domains).Array(*service); entry != nil {
			if redirect, ok := entry.Get("redirect").(string); ok && slices.Contains([]string{"www", "non-www"}, redirect) {
				r.redirect = redirect
			}
		}
	}
	return r
}

// internalPort is effectiveDomainInternalPort().
func (e *previewEditor) internalPort(url string, service *string) (port *int, overridden bool) {
	if canonical := compose.DomainWithoutPort(url); e.ports != nil && e.ports.Has(canonical) {
		return new(php.Int(e.ports.Get(canonical))), true
	}
	if legacy := compose.SplitDomain(url).Port; legacy != "" {
		return new(php.Int(legacy)), true
	}
	if service != nil {
		if ports := compose.ServicePorts(e.app.Text("docker_compose_raw"), *service); len(ports) > 0 {
			return &ports[0], false
		}
		if e.isCompose() {
			return nil, false
		}
	}
	if e.settings.IsStatic {
		return new(80), false
	}
	if first, _, _ := strings.Cut(e.app.Text("ports_exposes"), ","); php.IsNumeric(first) && php.Int(first) > 0 {
		return new(php.Int(first)), false
	}
	return nil, false
}

// parse is $application->parse() for the pull request.
func (e *previewEditor) composeServices() ([]string, error) {
	loaded, err := composestore.LoadApplication(e.u, e.app)
	if err != nil {
		return nil, err
	}
	number := int(e.preview.PullRequestID)
	document, err := loaded.Parse(compose.ApplicationParse{PullRequest: number})
	if err != nil {
		return nil, err
	}
	return compose.RoutableServices(loaded.State, document, number)
}

// shownServices is composeServices() without failOnError: an unreadable Compose file has no services.
func (e *previewEditor) shownServices() ([]string, error) {
	names, err := e.composeServices()
	if _, refused := errors.AsType[*compose.Error](err); refused || err == nil {
		return append([]string{}, names...), nil
	}
	return nil, err
}

// persist saves the domains of the rows. saved is nil when the Compose file cannot be read; nothing changed then.
func (e *previewEditor) persist(rows []domainRow) (saved []domainRow, err error) {
	preview, err := models.Record(e.u.Ctx, e.preview)
	if err != nil {
		return nil, err
	}
	previous := dns.HostnamesOf(preview)
	var urls []string
	var domains *php.Array
	if e.isCompose() {
		services, err := e.composeServices()
		if _, refused := errors.AsType[*compose.Error](err); refused {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		existing := resourcepage.DecodedDomains(preview)
		domains = php.NewArray()
		for _, service := range services {
			entry := existing.Array(service)
			if entry == nil {
				entry = php.NewArray()
			}
			entry.Set("domain", "")
			domains.Set(service, entry)
		}
		byService := map[string][]string{}
		for _, r := range rows {
			if r.service != nil && slices.Contains(services, *r.service) {
				urls = append(urls, r.url)
				byService[*r.service] = append(byService[*r.service], compose.DomainWithoutPort(r.url))
			}
		}
		for service, list := range byService {
			domains.Array(service).Set("domain", strings.Join(list, ","))
		}
	} else {
		for _, r := range rows {
			urls = append(urls, r.url)
		}
	}
	fqdn, ports := compose.NormalizeDomainPorts(new(strings.Join(urls, ",")), e.ports)
	attributes := apiwrite.M("fqdn", resourcepage.Pointed(fqdn), "domain_port_overrides", nil)
	if ports != nil && ports.Len() > 0 {
		value, err := apiwrite.Decode([]byte(php.EncodeJSON(ports)))
		if err != nil {
			return nil, err
		}
		attributes.Set("domain_port_overrides", value)
	}
	if domains != nil {
		attributes.Set("docker_compose_domains", php.EncodeJSON(domains))
	}
	if err := preview.Fill(attributes); err != nil {
		return nil, err
	}
	saved = append([]domainRow{}, rows...)
	for i := range saved {
		saved[i].url = compose.DomainWithoutPort(saved[i].url)
	}
	changed := []any{}
	for _, field := range preview.ChangedFields() {
		if slices.Contains([]string{"fqdn", "docker_compose_domains", "domain_port_overrides"}, field) {
			changed = append(changed, field)
		}
	}
	if err := e.u.Save(preview); err != nil {
		return nil, err
	}
	if len(changed) > 0 {
		if err := auditPreview(e.u, e.app, e.team, "ui.application.preview_updated", e.preview.PullRequestID, "changed_fields", changed); err != nil {
			return nil, err
		}
	}
	if err := dns.New(e.u).QueueReleaseOfRemoved(preview, previous, e.team); err != nil {
		return nil, err
	}
	return saved, e.persistStatuses(saved)
}

// persistStatuses is persistDnsStatuses(). The result of a newer check wins over the row, except for the keys of starting.
func (e *previewEditor) persistStatuses(rows []domainRow, starting ...string) error {
	current, err := models.Load[models.ApplicationPreview](e.u.Ctx, "id=$1", e.preview.ID) // Locks the row.
	if err != nil {
		return err
	}
	if current == nil {
		return errors.New("the preview is gone")
	}
	stored, _ := current.DomainDNSStatuses.Decode().(*apiwrite.Map)
	statuses := apiwrite.M()
	for _, r := range rows {
		statuses.Set(r.key(), apiwrite.M("status", r.status, "message", r.message, "check_id", resourcepage.Pointed(r.checkID)))
	}
	for _, key := range statuses.Keys() {
		saved, ok := stored.Get(key).(*apiwrite.Map)
		if !ok || slices.Contains(starting, key) {
			continue
		}
		own := statuses.Get(key).(*apiwrite.Map)
		if id := saved.Get("check_id"); id != nil && id != own.Get("check_id") || own.Get("status") == "checking" && saved.Get("status") != "checking" {
			statuses.Set(key, saved)
		}
	}
	var value any
	if len(statuses.Keys()) > 0 {
		value = statuses
	}
	if err := models.Update(e.u.Ctx, current, apiwrite.M("domain_dns_statuses", value)); err != nil {
		return err
	}
	return e.refresh()
}

// queueCheck starts CheckDomainDnsJob for a domain.
func (e *previewEditor) queueCheck(p *resources.Page, r domainRow) error {
	server, err := resourcepage.Of(p).Server(p.Unit)
	if err != nil {
		return err
	}
	var on, address any
	if server != nil {
		known, err := dns.ServerAddresses(p.Unit.Ctx, p.Unit.Tx, server.ID)
		if err != nil {
			return err
		}
		if on, address = handoff.Model("Server", server.ID), known.Target; known.Target == "" {
			if address, err = models.ServerIP(p.Unit.Ctx, server); err != nil {
				return err
			}
		}
	}
	p.Unit.Dispatch(handoff.Job{Class: `App\Jobs\CheckDomainDnsJob`, Args: handoff.Args{
		"resource": handoff.Model("ApplicationPreview", e.preview.ID), "statusKey": r.key(), "url": r.url, "server": on, "expectedIp": address,
		"checkId": resourcepage.Pointed(r.checkID), "skipForMultipleServers": e.manyServers}})
	return nil
}

// startCheck marks a row for a new check.
func (r *domainRow) startCheck() error {
	id, err := apiwrite.NewPublicID()
	r.status, r.message, r.checkID = "checking", "Checking DNS...", &id
	return err
}

// validDomain gives the normalized domain of the parts, or the message of the first rule that refuses it.
func validDomain(parts compose.DomainParts) (domain, refused string) {
	domain = parts.String()
	in := apiwrite.Input{Map: apiwrite.M("domain", domain)}
	if errs := in.Validate(nil, apiwrite.F("domain", apiwrite.RulesOf("applicationDomainRules()")...)); errs.Any() {
		return "", errs.First()
	}
	if normalized := compose.NormalizeDomains(domain); normalized != nil {
		return *normalized, ""
	}
	return "", ""
}

func (e *previewEditor) currentPort(url string) *int {
	if e.ports != nil {
		if port := e.ports.Get(compose.DomainWithoutPort(url)); !php.Blank(port) && php.Int(port) > 0 {
			return new(php.Int(port))
		}
	}
	return resourcepage.PositivePort(compose.SplitDomain(url).Port)
}

// needsConfirmation tells whether the application does not expose the port and the domain does not use it yet.
func (e *previewEditor) needsConfirmation(port, current *int, service *string) bool {
	if port == nil || current != nil && *port == *current {
		return false
	}
	name := ""
	if service != nil {
		name = *service
	}
	return !slices.Contains(resourcepage.InternalPorts(e.app, e.settings, name), *port)
}

// generatedDomains is generateComposeDomains(): it also records the port of each new domain.
func (e *previewEditor) generatedDomains(service string) (list []string, err error) {
	app, err := models.Of[models.Application](e.app)
	if err != nil {
		return nil, err
	}
	source := compose.ServiceDomainText(app.DockerComposeDomains, service)
	if source == nil || !apiwrite.Bool(*source) {
		url, err := previews.GenerateURL(e.u, app, php.Slug(service)+"-"+app.UUID)
		if err != nil {
			return nil, err
		}
		source = &url
	}
	for _, domain := range resourcepage.SplitDomains(source) {
		url, port, err := previews.DomainOf(app, e.preview, domain)
		if err != nil {
			return nil, err
		}
		if port != nil {
			if e.ports == nil {
				e.ports = php.NewArray()
			}
			e.ports.Set(url, *port)
		}
		list = append(list, url)
	}
	return list, nil
}

func (r domainRow) props() inertia.Props {
	parts := compose.SplitDomain(r.url)
	if r.overridden && r.port != nil {
		parts.Port = strconv.Itoa(*r.port)
	}
	return inertia.P("key", r.key(), "url", r.url, "display", compose.PublicDomain(r.url), "service", r.service, "redirect", r.redirect, "internalPort", r.port,
		"hasPortOverride", r.overridden, "dnsStatus", r.status, "dnsMessage", r.message, "editParts", resourcepage.PartsProp(parts))
}
