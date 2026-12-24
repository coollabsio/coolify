package webdeployments

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/dns"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/previews"
	"app/internal/webresource"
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

func sameService(a, b *string) bool { return a == b || a != nil && b != nil && *a == *b }

// previewEditor is PreviewDomainEditor: it reads and changes the domains of a preview.
type previewEditor struct {
	u            *apiwrite.Unit
	app, preview *apiwrite.Record
	settings     *apiwrite.Record
	team         int64
	manyServers  bool
}

func newPreviewEditor(p *webresource.Page, preview *apiwrite.Record) (*previewEditor, error) {
	settings, err := of(p).settings(p.Unit)
	if err != nil {
		return nil, err
	}
	many, err := p.Unit.Exists("additional_destinations d JOIN servers s ON s.id=d.server_id WHERE d.application_id=$1 AND s.deleted_at IS NULL", p.Record.ID())
	return &previewEditor{p.Unit, p.Record, preview, settings, p.TeamID, many}, err
}

func (e *previewEditor) isCompose() bool { return e.app.Text("build_pack") == "dockercompose" }

// splitDomains is PreviewDomainEditor::splitDomains().
func splitDomains(domains *string) (list []string) {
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

func decodedDomains(rec *apiwrite.Record) *php.Array {
	if domains, ok := php.DecodeJSON(rec.Text("docker_compose_domains")).(*php.Array); ok {
		return domains
	}
	return php.NewArray()
}

func textPointer(rec *apiwrite.Record, field string) *string {
	if rec.Raw(field) == nil {
		return nil
	}
	return new(rec.Text(field))
}

func (e *previewEditor) rows() ([]domainRow, error) {
	if err := e.u.Refresh(e.preview); err != nil {
		return nil, err
	}
	statuses, _ := e.preview.Get("domain_dns_statuses").(*apiwrite.Map)
	rows := []domainRow{}
	if !e.isCompose() {
		for _, url := range splitDomains(textPointer(e.preview, "fqdn")) {
			rows = append(rows, e.row(url, nil, statuses))
		}
		return rows, nil
	}
	domains := decodedDomains(e.preview)
	for _, service := range domains.StringKeys() {
		for _, url := range splitDomains(compose.DomainText(domains.Get(service))) {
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
		from := e.preview
		if apiwrite.Int(e.app.Raw("compose_parsing_version")) < 3 {
			from = e.app
		}
		if entry := decodedDomains(from).Array(*service); entry != nil {
			if redirect, ok := entry.Get("redirect").(string); ok && slices.Contains([]string{"www", "non-www"}, redirect) {
				r.redirect = redirect
			}
		}
	}
	return r
}

// internalPort is effectiveDomainInternalPort().
func (e *previewEditor) internalPort(url string, service *string) (port *int, overridden bool) {
	overrides := composestore.PortOverrides(e.preview)
	if canonical := compose.DomainWithoutPort(url); overrides != nil && overrides.Has(canonical) {
		return new(php.Int(overrides.Get(canonical))), true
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
	if apiwrite.Bool(e.settings.Raw("is_static")) {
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
	number := int(apiwrite.Int(e.preview.Raw("pull_request_id")))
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
	return nil, oldParser(err)
}

func oldParser(err error) error {
	if errors.Is(err, composestore.ErrOldParser) {
		return webresource.Unported(composestore.ErrOldParser.Error())
	}
	return err
}

// persist saves the domains of the rows. saved is nil when the Compose file cannot be read; nothing changed then.
func (e *previewEditor) persist(rows []domainRow) (saved []domainRow, err error) {
	previous := dns.HostnamesOf(e.preview)
	var urls []string
	var domains *php.Array
	if e.isCompose() {
		services, err := e.composeServices()
		if _, refused := errors.AsType[*compose.Error](err); refused {
			return nil, nil
		}
		if err != nil {
			return nil, oldParser(err)
		}
		existing := decodedDomains(e.preview)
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
	fqdn, ports := compose.NormalizeDomainPorts(new(strings.Join(urls, ",")), composestore.PortOverrides(e.preview))
	if err := e.set("fqdn", pointed(fqdn)); err != nil {
		return nil, err
	}
	if err := e.setPorts(ports); err != nil {
		return nil, err
	}
	if domains != nil {
		if err := e.set("docker_compose_domains", php.EncodeJSON(domains)); err != nil {
			return nil, err
		}
	}
	saved = append([]domainRow{}, rows...)
	for i := range saved {
		saved[i].url = compose.DomainWithoutPort(saved[i].url)
	}
	changed := []any{}
	for _, field := range e.preview.ChangedFields() {
		if slices.Contains([]string{"fqdn", "docker_compose_domains", "domain_port_overrides"}, field) {
			changed = append(changed, field)
		}
	}
	if err := e.u.Save(e.preview); err != nil {
		return nil, err
	}
	if len(changed) > 0 {
		if err := auditPreview(e.u, e.app, e.team, "ui.application.preview_updated", e.preview.Get("pull_request_id"), "changed_fields", changed); err != nil {
			return nil, err
		}
	}
	if err := dns.New(e.u).QueueReleaseOfRemoved(e.preview, previous, e.team); err != nil {
		return nil, err
	}
	return saved, e.persistStatuses(saved)
}

func (e *previewEditor) set(field string, value any) error { return e.preview.Set(field, value) }

func (e *previewEditor) setPorts(ports *php.Array) error {
	if ports == nil || ports.Len() == 0 {
		return e.set("domain_port_overrides", nil)
	}
	value, err := apiwrite.Decode([]byte(php.EncodeJSON(ports)))
	if err != nil {
		return err
	}
	return e.set("domain_port_overrides", value)
}

func pointed(text *string) any {
	if text == nil {
		return nil
	}
	return *text
}

// persistStatuses is persistDnsStatuses(). The result of a newer check wins over the row, except for the keys of starting.
func (e *previewEditor) persistStatuses(rows []domainRow, starting ...string) error {
	current, err := e.u.Load("application_preview", "id=$1", e.preview.ID()) // Locks the row.
	if err != nil {
		return err
	}
	if current == nil {
		return errors.New("the preview is gone")
	}
	stored, _ := current.Get("domain_dns_statuses").(*apiwrite.Map)
	statuses := apiwrite.M()
	for _, r := range rows {
		statuses.Set(r.key(), apiwrite.M("status", r.status, "message", r.message, "check_id", pointed(r.checkID)))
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
	if err := current.Set("domain_dns_statuses", value); err != nil {
		return err
	}
	if err := e.u.Save(current); err != nil {
		return err
	}
	return e.u.Refresh(e.preview)
}

// queueCheck starts CheckDomainDnsJob for a domain.
func (e *previewEditor) queueCheck(p *webresource.Page, r domainRow) error {
	server, err := of(p).server(p.Unit)
	if err != nil {
		return err
	}
	var on, address any
	if server != nil {
		known, err := dns.ServerAddresses(p.Unit.Ctx, p.Unit.Tx, server.ID())
		if err != nil {
			return err
		}
		if on, address = handoff.Model("Server", server.ID()), known.Target; known.Target == "" {
			address = apiwrite.ServerIP(server)
		}
	}
	p.Unit.Dispatch(handoff.Job{Class: `App\Jobs\CheckDomainDnsJob`, Args: handoff.Args{
		"resource": handoff.Model("ApplicationPreview", e.preview.ID()), "statusKey": r.key(), "url": r.url, "server": on, "expectedIp": address,
		"checkId": pointed(r.checkID), "skipForMultipleServers": e.manyServers}})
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

func positivePort(text string) *int {
	text = php.TrimSpace(text)
	if text == "" || strings.Trim(text, "0123456789") != "" || php.Int(text) <= 0 {
		return nil
	}
	return new(php.Int(text))
}

func (e *previewEditor) currentPort(url string) *int {
	if overrides := composestore.PortOverrides(e.preview); overrides != nil {
		if port := overrides.Get(compose.DomainWithoutPort(url)); !php.Blank(port) && php.Int(port) > 0 {
			return new(php.Int(port))
		}
	}
	return positivePort(compose.SplitDomain(url).Port)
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
	return !slices.Contains(internalPorts(e.app, e.settings, name), *port)
}

// internalPorts is $application->availableInternalPorts().
func internalPorts(app, settings *apiwrite.Record, service string) (ports []int) {
	if app.Text("build_pack") == "dockercompose" {
		return compose.ServicePorts(app.Text("docker_compose_raw"), service)
	}
	add := func(value any) {
		if port := php.Int(value); php.IsNumeric(value) && port > 0 && !slices.Contains(ports, port) {
			ports = append(ports, port)
		}
	}
	if apiwrite.Bool(settings.Raw("is_static")) {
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
	for _, url := range splitDomains(textPointer(app, "fqdn")) {
		add(compose.SplitDomain(url).Port)
	}
	slices.Sort(ports)
	return ports
}

// generatedDomains is generateComposeDomains(): it also records the port of each new domain.
func (e *previewEditor) generatedDomains(service string) (list []string, err error) {
	source := compose.ServiceDomainText(textPointer(e.app, "docker_compose_domains"), service)
	if source == nil || !apiwrite.Bool(*source) {
		url, err := previews.GenerateURL(e.u, e.app, php.Slug(service)+"-"+e.app.UUID())
		if err != nil {
			return nil, err
		}
		source = &url
	}
	overrides := composestore.PortOverrides(e.preview)
	if overrides == nil {
		overrides = php.NewArray()
	}
	for _, domain := range splitDomains(source) {
		url, port, err := previews.DomainOf(e.app, e.preview, domain)
		if err != nil {
			return nil, err
		}
		if port != nil {
			overrides.Set(url, *port)
			if err := e.setPorts(overrides); err != nil {
				return nil, err
			}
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
		"hasPortOverride", r.overridden, "dnsStatus", r.status, "dnsMessage", r.message, "editParts", partsProp(parts))
}

func partsProp(parts compose.DomainParts) inertia.Props {
	return inertia.P("scheme", parts.Scheme, "host", parts.Host, "port", parts.Port, "path", parts.Path)
}
