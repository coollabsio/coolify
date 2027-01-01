// Package domains serves the domains of an application or a service, and their records at a DNS provider.
package domains

import (
	"encoding/base64"
	"errors"
	"slices"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/dns"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

// ApplicationDomains is the section with the domains of an application.
var ApplicationDomains = resources.Section{Component: "Domains", Props: domainsProps}

// ServiceDomains is the section with the domains of a service.
var ServiceDomains = resources.Section{Component: "ServiceDomains", Props: domainsProps}

// Poll is DomainsSection::poll(): the rows while a DNS check runs. It does not switch the team of the session.
var Poll = resourcepage.InUnit(func(c *webauth.Context, u *apiwrite.Unit) (*webauth.Response, error) {
	in, err := resourcepage.Validate(c, apiwrite.F("checking", "nullable|array|max:500"), apiwrite.F("checking.*", "string|max:64"))
	if err != nil {
		return nil, err
	}
	kind := c.Params["type"]
	if !slices.Contains(domainTypes, kind) {
		return nil, webauth.NotFound
	}
	resource, err := resourcepage.ByUUID(c, u, kind, c.Params["uuid"])
	if err != nil {
		return nil, err
	}
	if err := resource.AuthorizeAll("view"); err != nil {
		return nil, err
	}
	s, err := openDomains(resource.Page)
	if err != nil {
		return nil, err
	}
	checking, toasts := phpvalue.Items(in.Get("checking")), []resources.Toast{}
	for _, r := range s.rows {
		if slices.Contains(checking, any(r.key())) && r.status != "checking" {
			toasts = append(toasts, resourcepage.CheckedToast(r.status, resourcepage.ShownHost(r.url)))
		}
	}
	return resourcepage.Answer(c, inertia.P("rows", s.rowProps()), toasts...)
})

func domainsProps(p *resources.Page) (inertia.Props, error) {
	s, err := openDomains(p)
	if err != nil {
		return nil, err
	}
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	view, props := inertia.P("canUpdate", update), inertia.Props{}
	if s.isService() {
		apps := []inertia.Props{}
		for _, part := range s.parts {
			endpoints := []inertia.Props{}
			for _, one := range part.endpoints {
				endpoints = append(endpoints, inertia.P("value", one.Key, "label", one.Label+" (port "+php.String(one.Port)+")"))
			}
			apps = append(apps, inertia.P("id", part.ID(), "name", part.label(), "label", apiwrite.Headline(part.label()), "image", part.Get("image"), "requiredPort", part.port,
				"endpoints", endpoints, "forceHttps", apiwrite.Bool(part.Raw("is_force_https_enabled")), "permanentRedirect", apiwrite.Bool(part.Raw("is_permanent_redirect_enabled")),
				"direction", direction(part.Raw("redirect"))))
		}
		view = append(view, inertia.P("serviceApps", apps)...)
	} else {
		view = append(view, inertia.P("isCompose", s.isCompose(), "labelsAreWritable", s.labelsAreWritable(), "composeServices", s.services,
			"isForceHttpsEnabled", s.settings.IsForceHTTPSEnabled, "isPermanentRedirectEnabled", s.settings.IsPermanentRedirectEnabled)...)
		props = inertia.P("labelsUrl", p.Link("configuration")+"#container-labels-section")
	}
	records, err := s.dnsProps()
	if err != nil {
		return nil, err
	}
	var ingress any
	if !s.isService() && len(s.rows) > 0 {
		if ingress, err = resources.IngressProps(p); err != nil {
			return nil, err
		}
	}
	view = append(append(view, inertia.P("rows", s.rowProps())...), records...)
	if !s.isService() {
		props = append(inertia.P("ingress", ingress), props...)
	}
	urls := inertia.Props{}
	for _, pair := range [][2]string{{"add", "add"}, {"generate", "generate"}, {"update", "update"}, {"regenerate", "regenerate"}, {"remove", "remove"}, {"checkDns", "check-dns"},
		{"setting", "setting"}, {"dnsProposals", "dns.proposals"}, {"dnsCreate", "dns.create"}, {"dnsReplace", "dns.replace"}, {"dnsFinished", "dns.finished"},
		{"cloudflareOpen", "cloudflare.open"}, {"cloudflareApply", "cloudflare.apply"}} {
		urls = append(urls, inertia.P(pair[0], p.Link("domains."+pair[1]))...)
	}
	urls = append(urls, inertia.P("poll", p.Path("resource.domains.poll", "type", p.Type, "uuid", p.Record.UUID()))...)
	return append(append(inertia.P("view", view), props...), inertia.P("urls", urls)...), nil
}

// labelsAreWritable tells that the user edits the labels of the application, so its domains cannot change here.
func (s *domainSet) labelsAreWritable() bool {
	return s.settings != nil && !s.settings.IsContainerLabelReadonlyEnabled
}

var typedDomain = []apiwrite.FieldRules{
	apiwrite.F("parts", "nullable|array"), apiwrite.F("parts.scheme", "nullable|string|max:16"), apiwrite.F("parts.host", "nullable|string|max:2048"),
	apiwrite.F("parts.port", "nullable|string|max:16"), apiwrite.F("parts.path", "nullable|string|max:2048"), apiwrite.F("partsChanged", "boolean"),
	apiwrite.F("force", "boolean"), apiwrite.F("forcePort", "boolean"),
}

// openForm validates the form, then opens the domains.
func openForm(p *resources.Page, rules ...apiwrite.FieldRules) (*domainSet, apiwrite.Input, error) {
	in, err := resourcepage.Validate(p.Context, rules...)
	if err != nil {
		return nil, in, err
	}
	s, err := changeable(p)
	if err != nil {
		return nil, in, err
	}
	s.force, s.forcePort = in.Boolean("force", false), in.Boolean("forcePort", false)
	return s, in, nil
}

// valid is DomainUrls::validate(). A refused value is an error toast.
func (r *domainResult) valid(field string, value any, rules ...any) bool {
	errs := apiwrite.Input{Map: apiwrite.M(field, value)}.Validate(apiwrite.MessagesOf("combinedMessages()"), apiwrite.F(field, rules...))
	if errs.Any() {
		r.toast("error", errs.Summary())
	}
	return !errs.Any()
}

// part is findServiceApp().
func (s *domainSet) part(id any) *servicePart {
	for _, part := range s.parts {
		if apiwrite.Int(id) == part.ID() {
			return part
		}
	}
	return nil
}

func (s *servicePart) selected(key any) *compose.Endpoint {
	for i := range s.endpoints {
		if s.endpoints[i].Key == key {
			return &s.endpoints[i]
		}
	}
	if len(s.endpoints) > 0 {
		return &s.endpoints[0]
	}
	return nil
}

// confirmed is false when the application does not expose the port and the user must confirm it.
func (s *domainSet) confirmed(r *domainResult, port, current *int, service *string) bool {
	if s.forcePort || port == nil || current != nil && *current == *port {
		return true
	}
	name := ""
	if service != nil {
		name = *service
	}
	if slices.Contains(resourcepage.InternalPorts(s.Record, s.settings, name), *port) {
		return true
	}
	r.port = port
	return false
}

// extra are the confirmations in the answer of an add or an update.
func (s *domainSet) extra(r *domainResult) []any {
	if s.isService() {
		return []any{"portRequirement", r.required}
	}
	return []any{"portWarning", r.port}
}

const writableLabels = "Domains cannot be edited while container labels are writable."

func contains(urls []string, url string) bool {
	return slices.ContainsFunc(urls, func(one string) bool { return compose.DomainWithoutPort(one) == compose.DomainWithoutPort(url) })
}

func Add(p *resources.Page) (*webauth.Response, error) {
	rules := append(slices.Clone(typedDomain), apiwrite.F("service", "nullable|string|max:255"))
	if p.Type == "service" {
		rules = append(slices.Clone(typedDomain), apiwrite.F("serviceApplicationId", "nullable|integer"), apiwrite.F("endpoint", "nullable|string|max:64"))
	}
	s, in, err := openForm(p, rules...)
	if err != nil {
		return nil, err
	}
	r := &domainResult{}
	if err := r.handled(s.add(r, in)); err != nil {
		return nil, err
	}
	return domainAnswer(p, r, s.extra(r)...)
}

func (s *domainSet) add(r *domainResult, in apiwrite.Input) error {
	if s.labelsAreWritable() {
		r.toast("error", writableLabels+" Set domains in the Labels section on General.")
		return nil
	}
	parts, typed := resourcepage.DomainParts(in), ""
	if in.Boolean("partsChanged", false) || !s.isService() && !apiwrite.Blank(parts.Host) {
		typed = parts.String()
	}
	if !r.valid("newDomain", typed, apiwrite.RulesOf("applicationDomainRules()")...) {
		return nil
	}
	owner, service, part := s.Record, pointerTo(in.Get("service")), (*servicePart)(nil)
	if s.isService() {
		if part = s.part(in.Get("serviceApplicationId")); part == nil {
			r.toast("error", "Select a service application.")
			return nil
		}
		owner = part.Record
	}
	urls := resourcepage.SplitDomains(compose.NormalizeDomains(typed))
	if len(urls) == 0 {
		r.refuse("newDomain", "Please enter a valid domain URL.")
		return nil
	}
	paired, already := !s.isService(), ""
	if part != nil {
		paired, already = direction(part.Raw("redirect")) != "both", " for this service"
		if endpoint := part.selected(in.Get("endpoint")); endpoint != nil {
			for i, url := range urls {
				if own := compose.SplitDomain(url); !apiwrite.Blank(own.Host) {
					own.Port = php.String(endpoint.Port)
					urls[i] = own.String()
				}
			}
		}
	}
	added := slices.Clone(urls)
	if paired {
		for _, url := range urls {
			if other := counterpart(url, false); other != "" {
				added = append(added, other)
			}
		}
	}
	added = merged(nil, added...)
	current := s.current(owner, service)
	for _, url := range urls {
		if contains(current, url) {
			r.refuse("newDomain", "Domain "+url+" is already configured"+already+".")
			return nil
		}
	}
	if part == nil && !s.confirmed(r, resourcepage.PositivePort(parts.Port), nil, service) {
		return nil
	}
	saved, err := s.save(r, domainChange{part: part, service: service, urls: merged(current, added...)})
	if err != nil || !saved {
		return err
	}
	r.saved = true
	r.event("close-modal")
	if err := s.load(); err != nil {
		return err
	}
	if handled, err := s.configure(r, added); err != nil {
		return err
	} else if handled {
		r.toast("success", "Domain added.")
		return nil
	}
	if part != nil {
		part = s.part(part.ID())
	}
	if err := s.checkNew(added, service, part); err != nil {
		return err
	}
	r.toast("success", "Domain added. DNS check started.")
	return nil
}

func pointerTo(value any) *string {
	if text, ok := value.(string); ok {
		return &text
	}
	return nil
}

// domainChange is a new list of domains for the application, one of its Compose services, or a part of a service.
type domainChange struct {
	part     *servicePart
	service  *string
	urls     []string
	noindex  []string // nil keeps the domains that search engines must not index.
	redirect any      // Of a part. nil keeps it.
	// unchecked skips the search for conflicts, and trusted also the check of the port.
	unchecked, trusted bool
}

func (s *domainSet) save(r *domainResult, change domainChange) (bool, error) {
	text, refused := validList(change.urls)
	if refused != "" {
		r.toast("error", refused)
		return false, nil
	}
	if change.part != nil {
		return s.savePart(r, change, text)
	}
	app := s.Record
	if s.isCompose() {
		if change.service == nil || apiwrite.Blank(*change.service) {
			r.toast("error", "A service is required for compose domains.")
			return false, nil
		}
		if err := s.setComposeDomains(*change.service, text); err != nil {
			return false, err
		}
	} else if err := app.Set("fqdn", phpvalue.Nullable(text)); err != nil {
		return false, err
	}
	if err := setNoindex(app, change.noindex); err != nil {
		return false, err
	}
	if stopped, err := s.conflicting(r, change, app); err != nil || stopped {
		return false, err
	}
	if text != nil && resourcepage.SslipWarned(*text) {
		r.toast("warning", resourcepage.SslipWarning)
	}
	if err := s.Unit.Save(app); err != nil {
		return false, err
	}
	if err := s.writeLabels(r); err != nil {
		return false, err
	}
	r.event("configurationChanged")
	return true, nil
}

// conflicting tells whether other resources use the domains. The change is dropped then.
func (s *domainSet) conflicting(r *domainResult, change domainChange, rec *apiwrite.Record) (bool, error) {
	if change.unchecked || s.force {
		return false, nil
	}
	conflicts, err := s.conflicts(rec)
	if err != nil || len(conflicts) == 0 {
		return false, err
	}
	r.conflicts = conflicts
	return true, s.Unit.Refresh(rec)
}

func setNoindex(rec *apiwrite.Record, urls []string) error {
	if urls == nil {
		return nil
	}
	list := []any{}
	for _, url := range urls {
		list = append(list, url)
	}
	return rec.SetNoindexDomains(list)
}

// setComposeDomains writes the domains of a Compose service and keeps the ports of its other domains.
func (s *domainSet) setComposeDomains(service string, text *string) error {
	app := s.Record
	previous := s.current(app, &service)
	ports := composestore.PortOverrides(app)
	fqdn, own := compose.NormalizeDomainPorts(text, ports)
	if ports == nil {
		ports = php.NewArray()
	}
	kept := map[string]bool{}
	for _, url := range resourcepage.SplitDomains(fqdn) {
		kept[compose.DomainWithoutPort(url)] = true
	}
	for _, url := range previous {
		if url = compose.DomainWithoutPort(url); !kept[url] {
			ports.Delete(url)
		}
	}
	if own != nil {
		for _, url := range own.StringKeys() {
			ports.Set(url, php.Int(own.Get(url)))
		}
	}
	all, entry := resourcepage.DecodedDomains(app), entryOf(app, service)
	entry.Set("domain", phpvalue.Nullable(fqdn))
	all.Set(service, entry)
	if err := app.Set("docker_compose_domains", php.EncodeJSON(all)); err != nil {
		return err
	}
	if err := setOverrides(app, ports); err != nil {
		return err
	}
	return app.Set("fqdn", nil)
}

// writeLabels is resetDefaultLabels(): it generates the container labels when Coolify manages them.
func (s *domainSet) writeLabels(r *domainResult) error {
	if !s.settings.IsContainerLabelReadonlyEnabled {
		return nil
	}
	app, err := application.Open(s.Unit, s.Record)
	if err != nil {
		return err
	}
	labels, err := app.Labels()
	if err != nil {
		return r.handled(err)
	}
	if err := s.Record.Set("custom_labels", base64.StdEncoding.EncodeToString([]byte(labels))); err != nil {
		return err
	}
	r.event("configurationChanged")
	return s.Unit.Save(s.Record)
}

// savePart is saveDomainListForApp().
func (s *domainSet) savePart(r *domainResult, change domainChange, text *string) (bool, error) {
	part := change.part
	if err := part.Set("fqdn", phpvalue.Nullable(text)); err != nil {
		return false, err
	}
	if err := setNoindex(part.Record, change.noindex); err != nil {
		return false, err
	}
	if change.redirect != nil {
		if err := part.Set("redirect", change.redirect); err != nil {
			return false, err
		}
	}
	if stopped, err := s.conflicting(r, change, part.Record); err != nil || stopped {
		return false, err
	}
	if !change.trusted && !s.forcePort && len(part.endpoints) == 0 && part.port != nil {
		overrides := composestore.PortOverrides(part.Record)
		for _, url := range resourcepage.SplitDomains(text) {
			port := php.Int(compose.SplitDomain(url).Port)
			if port == 0 || port == *part.port || overrides != nil && php.Int(overrides.Get(compose.DomainWithoutPort(url))) == port {
				continue
			}
			r.required = inertia.P("required", *part.port, "requested", port)
			return false, s.Unit.Refresh(part.Record)
		}
	}
	if text != nil && resourcepage.SslipWarned(*text) {
		r.toast("warning", resourcepage.SslipWarning)
	}
	changed := part.ChangedFields()
	err := resourcepage.InTransaction(s.Page, func() error {
		if err := s.Unit.Save(part.Record); err != nil {
			return err
		}
		if err := resourcepage.UpdatePartCompose(s.Page, part.Record); err != nil {
			return err
		}
		if err := s.Unit.Refresh(s.Record); err != nil {
			return err
		}
		_, err := composestore.ParseService(s.Unit, s.Record)
		return err
	})
	if err != nil {
		return false, err
	}
	if len(changed) > 0 {
		if err := resourcepage.AuditPart(s.Page, "updated", part.Record, "changed_fields", changed); err != nil {
			return false, err
		}
	}
	if len(resourcepage.SplitDomains(text)) > 1 {
		r.toast("warning", resourcepage.ManyDomains)
	}
	r.event("configurationChanged")
	return true, s.Unit.Refresh(part.Record)
}

// generatedURL is generateUrl() on the server of the resource.
func (s *domainSet) generatedURL(name string) (string, error) {
	if name == "" {
		id, err := apiwrite.NewPublicID()
		if err != nil {
			return "", err
		}
		name = id
	}
	server, err := composestore.LoadServer(s.Unit, s.server.ID)
	if err != nil {
		return "", err
	}
	return server.GenerateURL(name), nil
}

func Generate(p *resources.Page) (*webauth.Response, error) {
	rule := apiwrite.F("service", "nullable|string|max:255")
	if p.Type == "service" {
		rule = apiwrite.F("serviceApplicationId", "nullable|integer")
	}
	s, in, err := openForm(p, rule)
	if err != nil {
		return nil, err
	}
	r := &domainResult{}
	if !s.isService() {
		if err := r.handled(s.generate(r, in)); err != nil {
			return nil, err
		}
		return domainAnswer(p, r)
	}
	part := s.part(in.Get("serviceApplicationId"))
	if part == nil || s.server == nil {
		r.toast("error", "Service application or server not found.")
		return domainAnswer(p, r, "domainParts", nil)
	}
	url, err := s.generatedURL("")
	if err != nil {
		return nil, err
	}
	parts := compose.SplitDomain(url)
	if part.port != nil && parts.Port == "" {
		parts.Port = php.String(*part.port)
	}
	return domainAnswer(p, r, "domainParts", resourcepage.PartsProp(parts))
}

func (s *domainSet) generate(r *domainResult, in apiwrite.Input) error {
	if s.labelsAreWritable() {
		r.toast("error", writableLabels)
		return nil
	}
	if s.server == nil {
		r.toast("error", "No server found for this application.")
		return nil
	}
	name, service := s.Record.UUID(), (*string)(nil)
	if s.isCompose() {
		name, service = "", pointerTo(in.Get("service"))
		if service == nil || !apiwrite.Bool(*service) {
			if len(s.services) == 0 || !apiwrite.Bool(s.services[0]) {
				r.toast("error", "No compose service available for domain generation.")
				return nil
			}
			service = &s.services[0]
		}
	}
	url, err := s.generatedURL(name)
	if err != nil {
		return err
	}
	saved, err := s.save(r, domainChange{service: service, urls: merged(s.current(s.Record, service), url), unchecked: true})
	if err != nil || !saved {
		return err
	}
	added, err := s.pair(r, service)
	if err != nil {
		return err
	}
	r.saved = true
	r.event("close-modal")
	r.toast("success", "Domain generated.")
	if err := s.load(); err != nil {
		return err
	}
	return s.checkNow(merged([]string{url}, added...), service)
}

// pair is syncRedirectDomainPairs(): a www redirect needs both hosts of each domain.
func (s *domainSet) pair(r *domainResult, service *string) ([]string, error) {
	if s.direction(siteRow{service: service}) == "both" {
		return nil, nil
	}
	current := s.current(s.Record, service)
	known, added := hosts(current), []string{}
	for _, url := range current {
		other := counterpart(url, true)
		if other == "" || slices.Contains(known, phpvalue.ASCIILower(resourcepage.HostOf(other))) {
			continue
		}
		known, added = append(known, phpvalue.ASCIILower(resourcepage.HostOf(other))), append(added, other)
	}
	if len(added) == 0 {
		return nil, nil
	}
	if saved, err := s.save(r, domainChange{service: service, urls: merged(current, added...)}); err != nil || !saved {
		return nil, err
	}
	return slices.DeleteFunc(s.current(s.Record, service), func(url string) bool { return slices.Contains(current, url) }), nil
}

func Update(p *resources.Page) (*webauth.Response, error) {
	rules := append(slices.Clone(typedDomain), apiwrite.F("domainKey", "required|string|max:64"), apiwrite.F("indexing", "required|string|max:16"), apiwrite.F("redirect", "required|string|max:16"),
		apiwrite.F("originalRedirect", "required|string|max:16"), apiwrite.F("wasRegenerated", "boolean"), apiwrite.F("generatedHost", "nullable|string|max:255"))
	if p.Type == "service" {
		rules = append(rules, apiwrite.F("endpoint", "nullable|string|max:64"))
	}
	s, in, err := openForm(p, rules...)
	if err != nil {
		return nil, err
	}
	r := &domainResult{}
	if err := r.handled(s.update(r, s.find(in.Text("domainKey")), in)); err != nil {
		return nil, err
	}
	return domainAnswer(p, r, s.extra(r)...)
}

func (s *domainSet) update(r *domainResult, row *siteRow, in apiwrite.Input) error {
	if s.labelsAreWritable() {
		r.toast("error", writableLabels)
		return nil
	}
	if row == nil {
		return nil
	}
	parts, owner, already := resourcepage.DomainParts(in), s.Record, ""
	if row.part != nil {
		owner, already = row.part.Record, " for this service"
		if shown := ""; !row.overridden {
			if row.port != nil {
				shown = php.String(*row.port)
			}
			if parts.Port == shown {
				parts.Port = ""
			}
		}
		if endpoint := row.part.selected(in.Get("endpoint")); endpoint != nil {
			parts.Port = php.String(endpoint.Port)
		}
	}
	typed := row.url
	if in.Boolean("partsChanged", false) || !apiwrite.Blank(parts.Host) {
		typed = parts.String()
	}
	redirect := in.Text("redirect")
	if !r.valid("editingDomain", typed, apiwrite.RulesOf("applicationDomainRules()")...) || !r.valid("editingIndexing", in.Get("indexing"), "string|required|in:index,noindex") ||
		!r.valid("editingRedirect", redirect, "string|required|in:both,www,non-www") {
		return nil
	}
	urls := resourcepage.SplitDomains(compose.NormalizeDomains(typed))
	if len(urls) != 1 {
		r.refuse("editingDomain", "Please enter a single valid domain URL.")
		return nil
	}
	url, before, hostnames := urls[0], s.current(owner, row.service), dns.HostnamesOf(owner)
	currentPort := portOf(owner, row.url)
	if compose.SplitDomain(url).Port == "" {
		if ports := composestore.PortOverrides(owner); ports != nil {
			ports.Delete(compose.DomainWithoutPort(row.url))
			ports.Delete(compose.DomainWithoutPort(url))
			if err := setOverrides(owner, ports); err != nil {
				return err
			}
			currentPort = portOf(owner, row.url)
		}
	}
	if contains(slices.DeleteFunc(slices.Clone(before), func(one string) bool { return one == row.url }), url) {
		r.refuse("editingDomain", "Domain "+url+" is already configured"+already+".")
		return s.Unit.Refresh(owner)
	}
	if row.part == nil && !s.confirmed(r, resourcepage.PositivePort(parts.Port), currentPort, row.service) {
		return s.Unit.Refresh(owner)
	}
	replaced := [][2]string{{row.url, url}}
	if generated := in.Text("generatedHost"); in.Boolean("wasRegenerated", false) && !apiwrite.Blank(generated) && redirect != "both" {
		other := resourcepage.HostOf(counterpart(row.url, true))
		if i := slices.IndexFunc(before, func(one string) bool { return other != "" && resourcepage.HostOf(one) == other }); i >= 0 {
			own := compose.SplitDomain(before[i])
			if port := portOf(owner, before[i]); port != nil {
				own.Port = php.String(*port)
			}
			own.Host = regeneratedHost(own.Host, generated)
			replaced = append(replaced, [2]string{before[i], own.String()})
		}
	}
	after := []string{}
	for _, one := range before {
		for _, pair := range replaced {
			if one == pair[0] {
				one = pair[1]
				break
			}
		}
		after = append(after, one)
	}
	after = merged(nil, after...)
	if redirect != in.Text("originalRedirect") && redirect != "both" {
		for _, one := range slices.Clone(after) {
			other := counterpart(one, true)
			if other != "" && !slices.ContainsFunc(after, func(known string) bool { return resourcepage.HostOf(known) == resourcepage.HostOf(other) }) {
				after = append(after, other)
			}
		}
	}
	moved := []string{}
	for _, one := range after {
		if !slices.ContainsFunc(before, func(old string) bool { return sameSite(old, one) }) {
			moved = merged(moved, compose.DomainWithoutPort(one))
		}
	}
	hidden := noindex(owner)
	for i, pair := range replaced {
		hide := noindexed(owner, pair[0])
		if i == 0 {
			hide = in.Get("indexing") == "noindex"
		}
		hidden = slices.DeleteFunc(hidden, func(one string) bool { return one == pair[0] })
		if hide {
			hidden = append(hidden, pair[1])
		}
	}
	change := domainChange{part: row.part, service: row.service, urls: after, noindex: hidden}
	switch {
	case row.part != nil:
		change.redirect = redirect
	case row.service != nil:
		all, entry := resourcepage.DecodedDomains(owner), entryOf(owner, *row.service)
		entry.Set("redirect", redirect)
		all.Set(*row.service, entry)
		if err := owner.Set("docker_compose_domains", php.EncodeJSON(all)); err != nil {
			return err
		}
	default:
		if err := owner.Set("redirect", redirect); err != nil {
			return err
		}
	}
	if saved, err := s.save(r, change); err != nil || !saved {
		return err
	}
	if err := s.releaseEdited(r, owner, hostnames); err != nil {
		return err
	}
	if row.part == nil {
		if err := s.writeLabels(r); err != nil {
			return err
		}
	}
	r.saved = true
	r.event("edit-domain-saved")
	r.toast("success", "Domain updated.")
	service, part := row.service, row.part
	if err := s.load(); err != nil {
		return err
	}
	if part != nil {
		part = s.part(part.ID())
	}
	moved, err := s.configureEdited(r, moved, hostnames)
	if err != nil {
		return err
	}
	for _, one := range moved {
		if err := s.check(one, service, part); err != nil {
			return err
		}
	}
	return nil
}

// sameSite tells whether two URLs need the same DNS check.
func sameSite(a, b string) bool {
	one, two := compose.SplitDomain(a), compose.SplitDomain(b)
	return one.Scheme == two.Scheme && phpvalue.ASCIILower(one.Host) == phpvalue.ASCIILower(two.Host)
}

// portOf is the own port of a domain.
func portOf(rec *apiwrite.Record, url string) *int {
	if overrides := composestore.PortOverrides(rec); overrides != nil {
		if port := php.Int(overrides.Get(compose.DomainWithoutPort(url))); port > 0 {
			return &port
		}
	}
	return resourcepage.PositivePort(compose.SplitDomain(url).Port)
}

func regeneratedHost(current, generated string) string {
	if resourcepage.LeadingWWW.MatchString(current) {
		return "www." + generated
	}
	return generated
}

func RegenerateHost(p *resources.Page) (*webauth.Response, error) {
	s, in, err := openForm(p, apiwrite.F("domainKey", "required|string|max:64"), apiwrite.F("host", "nullable|string|max:2048"))
	if err != nil {
		return nil, err
	}
	r := &domainResult{}
	if s.find(in.Text("domainKey")) == nil || s.labelsAreWritable() || s.isService() && s.server == nil {
		return domainAnswer(p, r, "generatedHost", nil, "host", nil)
	}
	if s.server == nil {
		r.toast("error", "No server found for this application.")
		return domainAnswer(p, r, "generatedHost", nil, "host", nil)
	}
	url, err := s.generatedURL("")
	if err != nil {
		return nil, err
	}
	host := resourcepage.HostOf(url)
	if host == "" {
		if !s.isService() {
			r.toast("error", "Could not generate a domain.")
		}
		return domainAnswer(p, r, "generatedHost", nil, "host", nil)
	}
	return domainAnswer(p, r, "generatedHost", host, "host", regeneratedHost(in.Text("host"), host))
}

func Remove(p *resources.Page) (*webauth.Response, error) {
	s, in, err := openForm(p, apiwrite.F("domainKey", "required|string|max:64"), apiwrite.F("selectedActions", "nullable|array"), apiwrite.F("selectedActions.*", "string|max:64"))
	if err != nil {
		return nil, err
	}
	r := &domainResult{}
	if row := s.find(in.Text("domainKey")); row != nil {
		if err := r.handled(s.remove(r, *row, slices.Contains(phpvalue.Items(in.Get("selectedActions")), any("deleteManagedDns")))); err != nil {
			return nil, err
		}
	}
	return domainAnswer(p, r)
}

func (s *domainSet) remove(r *domainResult, row siteRow, record bool) error {
	if s.labelsAreWritable() {
		r.toast("error", writableLabels)
		return nil
	}
	owner := s.Record
	if row.part != nil {
		owner = row.part.Record
	}
	kept := slices.DeleteFunc(s.current(owner, row.service), func(url string) bool { return url == row.url })
	if saved, err := s.save(r, domainChange{part: row.part, service: row.service, urls: kept, unchecked: true, trusted: true}); err != nil || !saved {
		return err
	}
	if err := s.release(r, owner, row.url, record); err != nil {
		return err
	}
	r.saved = true
	r.toast("success", "Domain removed.")
	if err := s.load(); err != nil {
		return err
	}
	return s.persist()
}

func CheckDNS(p *resources.Page) (*webauth.Response, error) {
	s, in, err := openForm(p, apiwrite.F("domainKey", "nullable|string|max:64"))
	if err != nil {
		return nil, err
	}
	key := in.Text("domainKey")
	if err := s.checkRows(key, apiwrite.Blank(key)); err != nil {
		return nil, err
	}
	return domainAnswer(p, &domainResult{})
}

func SaveSetting(p *resources.Page) (*webauth.Response, error) {
	names := map[string]string{"isForceHttpsEnabled": "is_force_https_enabled", "isPermanentRedirectEnabled": "is_permanent_redirect_enabled"}
	rules := []apiwrite.FieldRules{apiwrite.F("setting", "required|in:isForceHttpsEnabled,isPermanentRedirectEnabled"), apiwrite.F("enabled", "required|boolean")}
	if p.Type == "service" {
		names = map[string]string{"forceHttpsRedirects": "is_force_https_enabled", "permanentRedirects": "is_permanent_redirect_enabled"}
		rules = []apiwrite.FieldRules{apiwrite.F("setting", "required|in:forceHttpsRedirects,permanentRedirects"), apiwrite.F("serviceApplicationId", "required|integer"), rules[1]}
	}
	s, in, err := openForm(p, rules...)
	if err != nil {
		return nil, err
	}
	r, column, enabled := &domainResult{}, names[in.Text("setting")], in.Boolean("enabled", false)
	if s.isService() {
		part := s.part(in.Get("serviceApplicationId"))
		if part == nil {
			return nil, webauth.NotFound
		}
		if err := part.Set(column, enabled); err != nil {
			return nil, err
		}
		if err := resourcepage.StorePart(p, part.Record); err != nil {
			return nil, err
		}
		if _, err := composestore.ParseService(p.Unit, p.Record); err != nil {
			if _, unwritten := errors.AsType[*composestore.FilesError](err); unwritten {
				return nil, errors.Join(p.Unit.Commit(), err) // PHP keeps the setting.
			}
			return nil, err
		}
	} else {
		if err := resourcepage.SaveSettings(p.Unit, resourcepage.Of(p), s.settings, apiwrite.M(column, enabled)); err != nil {
			return nil, err
		}
		if err := s.writeLabels(r); err != nil {
			return nil, err
		}
	}
	r.event("configurationChanged")
	if column == "is_force_https_enabled" {
		r.toast("success", "HTTP to HTTPS redirect updated.")
	} else {
		r.toast("success", "Redirect type updated.")
	}
	return domainAnswer(p, r)
}
