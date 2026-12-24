package webdeployments

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/dns"
	"app/internal/domains"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webplace"
	"app/internal/webresource"
)

// domainSet is ApplicationDomains or ServiceDomains: the domains of an application, or of the applications of a service.
type domainSet struct {
	*webresource.Page
	server    *apiwrite.Record
	addresses dns.Addresses
	address   *string // The address that DNS must point to.
	checks    bool    // DNS validation is on.
	many      bool    // The application runs on more servers.
	rows      []siteRow
	settings  *apiwrite.Record // Of an application.
	services  []string         // The web services of a Compose application.
	parts     []*servicePart   // The applications of a service, by name.

	force, forcePort bool // The user confirmed the conflicts or the port.
}

// servicePart is an application of a service.
type servicePart struct {
	*apiwrite.Record
	endpoints []compose.Endpoint
	port      *int // The port that the service requires.
}

func (s *servicePart) label() string {
	if name := s.Text("human_name"); apiwrite.Bool(name) {
		return name
	}
	return s.Text("name")
}

// siteRow is one domain. service is set for a Compose application, and part for a service.
type siteRow struct {
	url             string
	service         *string
	part            *servicePart
	port, inherited *int
	overridden      bool
	endpoint        *compose.Endpoint
	status, message string
	expected        any
	checkedAt       any
	checkID         any
}

func (r siteRow) key() string {
	owner := ""
	if r.service != nil {
		owner = *r.service
	}
	if r.part != nil {
		owner = strconv.FormatInt(r.part.ID(), 10)
	}
	sum := sha256.Sum256([]byte(r.url + "|" + owner))
	return hex.EncodeToString(sum[:])
}

// stored is the key of the row in domain_dns_statuses.
func (r siteRow) stored() string { return storedKey(r.url, r.service) }

func storedKey(url string, service *string) string {
	if service != nil && apiwrite.Bool(*service) {
		return *service + "|" + url
	}
	return url
}

func openDomains(p *webresource.Page) (*domainSet, error) {
	s := &domainSet{Page: p}
	if p.Type == "service" && p.Record.Text("compose_parsing_version") != "5" {
		return nil, webresource.Unported(composestore.ErrOldParser.Error())
	}
	return s, s.load()
}

// load is refresh(): it builds the state from the database.
func (s *domainSet) load() error {
	if err := s.Unit.Refresh(s.Record); err != nil {
		return err
	}
	if err := s.Unit.Tx.QueryRowContext(s.Unit.Ctx, "SELECT COALESCE(is_dns_validation_enabled,false) FROM instance_settings WHERE id=0").Scan(&s.checks); err != nil {
		return err
	}
	var err error
	if s.isService() {
		s.server, err = webplace.First(s.Unit, "server", "id", "id=$1", s.Record.Raw("server_id"))
	} else {
		s.server, err = of(s.Page).server(s.Unit)
	}
	if err != nil {
		return err
	}
	s.address = nil
	if s.server != nil {
		if s.addresses, err = dns.ServerAddresses(s.Unit.Ctx, s.Unit.Tx, s.server.ID()); err != nil {
			return err
		}
		if s.addresses.Target != "" {
			s.address = &s.addresses.Target
		}
	}
	if s.isService() {
		err = s.loadParts()
	} else {
		err = s.loadApplication()
	}
	return err
}

func (s *domainSet) isService() bool { return s.Type == "service" }
func (s *domainSet) isCompose() bool {
	return !s.isService() && s.Record.Text("build_pack") == "dockercompose"
}

func (s *domainSet) loadApplication() (err error) {
	if s.settings, err = of(s.Page).settings(s.Unit); err != nil {
		return err
	}
	s.many, err = s.Unit.Exists("additional_destinations d JOIN servers s ON s.id=d.server_id WHERE d.application_id=$1 AND s.deleted_at IS NULL", s.Record.ID())
	if err != nil {
		return err
	}
	s.services = []string{}
	if s.isCompose() {
		s.services = compose.WebServices(s.Record.Text("docker_compose_raw"))
	}
	return s.build()
}

func (s *domainSet) loadParts() error {
	list, err := s.Unit.List("service_application", "id", "service_id=$1", s.Record.ID())
	if err != nil {
		return err
	}
	store, err := composestore.LoadService(s.Unit, s.Record)
	if err != nil {
		return err
	}
	s.parts = nil
	for _, record := range list {
		state := store.Part(record)
		endpoints, err := compose.Endpoints(store.State, state, apiwrite.Headline)
		if err != nil {
			return err
		}
		s.parts = append(s.parts, &servicePart{record, endpoints, compose.InternalPort(store.State, state)})
	}
	slices.SortStableFunc(s.parts, func(a, b *servicePart) int { return phpvalue.Compare(php.Lower(a.label()), php.Lower(b.label())) })
	return s.build()
}

// build is buildDomainRows(). Failed domains come first.
func (s *domainSet) build() error {
	s.rows = []siteRow{}
	switch {
	case s.isService():
		for _, part := range s.parts {
			for _, url := range splitDomains(textPointer(part.Record, "fqdn")) {
				s.rows = append(s.rows, s.row(part.Record, url, nil, part))
			}
		}
	case s.isCompose():
		for _, service := range s.serviceNames() {
			for _, url := range s.current(s.Record, &service) {
				s.rows = append(s.rows, s.row(s.Record, url, &service, nil))
			}
		}
	default:
		urls := splitDomains(textPointer(s.Record, "fqdn"))
		if labels := s.Record.Text("custom_labels"); s.settings.Raw("is_container_label_readonly_enabled") == false && phpvalue.Filled(labels) {
			if routed := dns.LabelURLs(labels); len(routed) > 0 {
				urls = routed
			}
		}
		for _, url := range urls {
			s.rows = append(s.rows, s.row(s.Record, url, nil, nil))
		}
	}
	slices.SortStableFunc(s.rows, func(a, b siteRow) int {
		return map[bool]int{true: 0, false: 1}[a.status == "failed"] - map[bool]int{true: 0, false: 1}[b.status == "failed"]
	})
	return nil
}

// serviceNames are the services of the Compose file, then those that only have stored domains.
func (s *domainSet) serviceNames() []string {
	names := slices.Clone(s.services)
	for _, name := range decodedDomains(s.Record).StringKeys() {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

func (s *domainSet) row(owner *apiwrite.Record, url string, service *string, part *servicePart) siteRow {
	r := siteRow{url: url, service: service, part: part, status: "pending", message: "Not checked yet.", expected: pointed(s.address)}
	canonical, legacy := compose.DomainWithoutPort(url), compose.SplitDomain(url).Port
	if part != nil {
		if part.port != nil && *part.port > 0 {
			r.inherited = part.port
		}
		if endpoints, _ := part.Get("domain_endpoints").(*apiwrite.Map); endpoints != nil {
			for _, one := range part.endpoints {
				if endpoints.Get(canonical) == one.Key {
					r.endpoint = &one
				}
			}
		}
	} else {
		r.inherited = s.inheritedPort(service)
	}
	r.port = r.inherited
	overrides := composestore.PortOverrides(owner)
	if overrides != nil && overrides.Has(canonical) {
		r.port, r.overridden = new(php.Int(overrides.Get(canonical))), true
	} else if legacy != "" && (part == nil || php.Int(legacy) > 0) {
		r.port, r.overridden = new(php.Int(legacy)), true
	}
	statuses, _ := owner.Get("domain_dns_statuses").(*apiwrite.Map)
	entry, _ := statuses.Get(r.stored()).(*apiwrite.Map)
	if status := entry.Get("status"); !apiwrite.Blank(status) {
		r.status = apiwrite.String(status)
		if message := entry.Get("message"); message != nil {
			r.message = apiwrite.String(message)
		}
		if expected := entry.Get("expected_ip"); apiwrite.Bool(expected) {
			r.expected = expected
		}
		r.checkedAt, r.checkID = entry.Get("checked_at"), entry.Get("check_id")
	}
	return r
}

// inheritedPort is the port of a domain of the application without an own port.
func (s *domainSet) inheritedPort(service *string) *int {
	if service != nil {
		if ports := compose.ServicePorts(s.Record.Text("docker_compose_raw"), *service); len(ports) > 0 {
			return &ports[0]
		}
	}
	if s.isCompose() && service != nil {
		return nil
	}
	if apiwrite.Bool(s.settings.Raw("is_static")) {
		return new(80)
	}
	if port, _, _ := strings.Cut(s.Record.Text("ports_exposes"), ","); php.IsNumeric(port) && php.Int(port) > 0 {
		return new(php.Int(port))
	}
	return nil
}

// current are the saved domains of the application, of one of its Compose services, or of a part of a service.
func (s *domainSet) current(owner *apiwrite.Record, service *string) []string {
	if !s.isCompose() {
		return splitDomains(textPointer(owner, "fqdn"))
	}
	if service == nil {
		return nil
	}
	text, ok := entryOf(owner, *service).Get("domain").(string)
	if !ok {
		return nil
	}
	return splitDomains(&text)
}

// entryOf is the entry of a service in docker_compose_domains.
func entryOf(rec *apiwrite.Record, service string) *php.Array {
	if entry := decodedDomains(rec).Array(service); entry != nil {
		return entry
	}
	return php.NewArray()
}

// direction is the www redirect of a row.
func (s *domainSet) direction(r siteRow) string {
	switch {
	case r.part != nil:
		return direction(r.part.Raw("redirect"))
	case r.service != nil:
		return direction(entryOf(s.Record, *r.service).Get("redirect"))
	}
	return direction(s.Record.Raw("redirect"))
}

func direction(value any) string {
	if value == "www" || value == "non-www" {
		return value.(string)
	}
	return "both"
}

func (s *domainSet) find(key string) *siteRow {
	for i := range s.rows {
		if s.rows[i].key() == key {
			return &s.rows[i]
		}
	}
	return nil
}

func (s *domainSet) now() string { return s.Unit.Now().UTC().Format("2006-01-02T15:04:05-07:00") }

func (s *domainSet) owners() []*apiwrite.Record {
	if !s.isService() {
		return []*apiwrite.Record{s.Record}
	}
	var list []*apiwrite.Record
	for _, part := range s.parts {
		list = append(list, part.Record)
	}
	return list
}

// persist is persistDomainDnsStatuses(). The result of a newer check wins over the row, except for the keys of starting.
func (s *domainSet) persist(starting ...string) error {
	for _, owner := range s.owners() {
		known, _ := owner.Get("domain_dns_statuses").(*apiwrite.Map)
		statuses := apiwrite.M()
		for _, r := range s.rows {
			if r.part != nil && r.part.Record != owner {
				continue
			}
			if r.status == "pending" {
				if entry, ok := known.Get(r.stored()).(*apiwrite.Map); ok && !apiwrite.Blank(entry.Get("status")) {
					statuses.Set(r.stored(), entry)
				}
				continue
			}
			expected, checkedAt := r.expected, r.checkedAt
			if expected == nil {
				expected = pointed(s.address)
			}
			if checkedAt == nil {
				checkedAt = s.now()
			}
			statuses.Set(r.stored(), apiwrite.M("status", r.status, "message", r.message, "expected_ip", expected, "checked_at", checkedAt, "check_id", r.checkID))
		}
		locked, err := s.Unit.Load(owner.Model.Type, "id=$1", owner.ID())
		if err != nil {
			return err
		}
		if locked == nil {
			return errors.New("the owner of the domains is gone")
		}
		newer, _ := locked.Get("domain_dns_statuses").(*apiwrite.Map)
		for _, key := range statuses.Keys() {
			saved, ok := newer.Get(key).(*apiwrite.Map)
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
		if err := locked.Set("domain_dns_statuses", value); err != nil {
			return err
		}
		if err := s.Unit.Save(locked); err != nil {
			return err
		}
		if err := s.Unit.Refresh(owner); err != nil {
			return err
		}
	}
	return nil
}

// check starts a DNS check of a domain in the queue.
func (s *domainSet) check(url string, service *string, part *servicePart) error {
	id, err := apiwrite.NewPublicID()
	if err != nil {
		return err
	}
	s.mark(url, service, part, id)
	if err := s.persist(storedKey(url, service)); err != nil {
		return err
	}
	s.queue(url, service, part, id)
	return nil
}

func (s *domainSet) mark(url string, service *string, part *servicePart, id string) {
	for i := range s.rows {
		r := &s.rows[i]
		if r.url != url || service != nil && !sameService(r.service, service) || part != nil && r.part.ID() != part.ID() {
			continue
		}
		r.status, r.message, r.checkID = "checking", "Checking DNS...", id
	}
}

func (s *domainSet) queue(url string, service *string, part *servicePart, id string) {
	owner, many := s.Record, s.many
	if part != nil {
		owner, many = part.Record, false
	}
	var server any
	if s.server != nil {
		server = handoff.Model("Server", s.server.ID())
	}
	kind := "Application"
	if part != nil {
		kind = "ServiceApplication"
	}
	s.Unit.Dispatch(handoff.Job{Class: `App\Jobs\CheckDomainDnsJob`, Args: handoff.Args{"resource": handoff.Model(kind, owner.ID()), "statusKey": storedKey(url, service), "url": url,
		"server": server, "expectedIp": pointed(s.address), "checkId": id, "skipForMultipleServers": many}})
}

// checkNew starts the checks of the domains that an action added.
func (s *domainSet) checkNew(urls []string, service *string, part *servicePart) error {
	ids, keys := map[string]string{}, []string{}
	for _, url := range urls {
		id, err := apiwrite.NewPublicID()
		if err != nil {
			return err
		}
		s.mark(url, service, part, id)
		ids[url], keys = id, append(keys, storedKey(url, service))
	}
	if err := s.persist(keys...); err != nil {
		return err
	}
	for _, url := range urls {
		s.queue(url, service, part, ids[url])
	}
	return nil
}

// checkRows is CheckApplicationDomainDns and CheckServiceDomainDns for one row, or for all rows without a key.
func (s *domainSet) checkRows(key string, all bool) error {
	for _, r := range slices.Clone(s.rows) {
		if all || r.key() == key {
			if err := s.check(r.url, r.service, r.part); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkNow is checkUrlsDns(): the checks run in the request.
func (s *domainSet) checkNow(urls []string, service *string) error {
	const limit = 5 * time.Second
	started := time.Now()
	for i := range s.rows {
		r := &s.rows[i]
		if !slices.Contains(urls, r.url) || service != nil && !sameService(r.service, service) {
			continue
		}
		reason := ""
		switch {
		case !s.checks:
			reason = "DNS validation is disabled in instance settings."
		case s.many:
			reason = "DNS check skipped for multi-server applications."
		case s.server == nil:
			reason = "No server available for DNS validation."
		}
		if reason != "" {
			r.status, r.message, r.checkedAt, r.expected = "skipped", reason, s.now(), pointed(s.address)
			continue
		}
		found, err := dns.New(s.Unit).CheckDomain(dns.Check{URL: r.url, Server: &dns.Target{ID: s.server.ID(), Team: s.server.Raw("team_id").(int64), IP: s.server.Text("ip")},
			ExpectedIP: s.address, Timeout: max(0, limit-time.Since(started))})
		if err != nil {
			return err
		}
		r.status, r.message = apiwrite.String(found.Get("status")), apiwrite.String(found.Get("message"))
		r.expected, r.checkedAt, r.checkID = found.Get("expected_ip"), found.Get("checked_at"), nil
	}
	return s.persist()
}

func setOverrides(rec *apiwrite.Record, ports *php.Array) error {
	if ports == nil || ports.Len() == 0 {
		return rec.Set("domain_port_overrides", nil)
	}
	value, err := apiwrite.Decode([]byte(php.EncodeJSON(ports)))
	if err != nil {
		return err
	}
	return rec.Set("domain_port_overrides", value)
}

// noindexed is isDomainNoindexed().
func noindexed(rec *apiwrite.Record, url string) bool {
	return slices.Contains(noindex(rec), compose.DomainWithoutPort(compose.NormalizeDomain(url)))
}

// noindex is noindexDomains().
func noindex(rec *apiwrite.Record) []string {
	stored, _ := rec.Get("noindex_domains").([]any)
	names := []string{}
	for _, item := range stored {
		if domain, ok := item.(string); ok && !apiwrite.Blank(domain) {
			if domain = compose.DomainWithoutPort(compose.NormalizeDomain(domain)); !slices.Contains(names, domain) {
				names = append(names, domain)
			}
		}
	}
	return names
}

// conflicts are the other resources that use the domains of the record.
func (s *domainSet) conflicts(rec *apiwrite.Record) ([]any, error) {
	var wanted []string
	if s.isCompose() {
		for _, service := range decodedDomains(rec).StringKeys() {
			wanted = append(wanted, splitDomains(compose.DomainText(decodedDomains(rec).Get(service)))...)
		}
	} else {
		wanted = splitDomains(textPointer(rec, "fqdn"))
	}
	return domains.ResourceConflicts(s.Unit, wanted, rec, s.TeamID, conflictViewer{s.Context})
}

// validList gives the normalized text of the domains, or the message of the first rule that refuses them.
func validList(urls []string) (text *string, refused string) {
	list := []string{}
	for _, url := range urls {
		if apiwrite.Bool(url) && !slices.Contains(list, url) {
			list = append(list, url)
		}
	}
	text = compose.NormalizeDomains(strings.Join(list, ","))
	if text == nil {
		return nil, ""
	}
	in := apiwrite.Input{Map: apiwrite.M("domains", *text)}
	if errs := in.Validate(nil, apiwrite.F("domains", apiwrite.RulesOf("applicationDomainRules()")...)); errs.Any() {
		return nil, errs.First()
	}
	return text, ""
}

// sslipWarned is sslipDomainWarning().
func sslipWarned(domains string) bool {
	return slices.ContainsFunc(strings.Split(domains, ","), func(domain string) bool {
		return strings.Contains(domain, "https") && strings.Contains(domain, "sslip")
	})
}

// counterpart is DomainUrls::wwwCounterpartUrl(), or "". Generated hosts have one only for a redirect.
func counterpart(url string, redirect bool) string {
	host := hostOf(url)
	lower := php.Lower(host)
	if host == "" || net.ParseIP(strings.Trim(host, "[]")) != nil || lower == "localhost" {
		return ""
	}
	if !redirect && (strings.Contains(lower, "sslip.io") || strings.Contains(lower, "nip.io")) {
		return ""
	}
	parts := compose.SplitDomain(url)
	if parts.Host = "www." + host; strings.HasPrefix(lower, "www.") {
		parts.Host = host[4:]
	}
	if parts.Host == "" {
		return ""
	}
	return parts.String()
}

// merged adds the domains that the list does not have.
func merged(list []string, more ...string) []string {
	out := []string{}
	for _, url := range append(slices.Clone(list), more...) {
		if !slices.Contains(out, url) {
			out = append(out, url)
		}
	}
	return out
}

func hosts(urls []string) []string {
	list := []string{}
	for _, url := range urls {
		if host := php.Lower(hostOf(url)); host != "" && !slices.Contains(list, host) {
			list = append(list, host)
		}
	}
	return list
}

var (
	localSuffixes = []string{".localhost", ".local", ".lan", ".internal", ".home.arpa", ".test"}
	embeddedIPv4  = regexp.MustCompile(`(?:^|\.)(\d{1,3}(?:[.-]\d{1,3}){3})\.(?:sslip|nip)\.io$`)
	embeddedIPv6  = regexp.MustCompile(`(?:^|\.)([0-9a-f]*-[0-9a-f-]*)\.(?:sslip|nip)\.io$`)
)

// favicon is DomainFavicon::url(): nil for a host that the browser of the user cannot reach.
func favicon(url string, r siteRow) any {
	parts, ok := phpvalue.ParseURL(url)
	if !ok || parts.Scheme == "" || parts.Host == "" || privateHost(parts.Host) {
		return nil
	}
	if expected := apiwrite.String(r.expected); r.status == "ok" && !apiwrite.Blank(expected) && !dns.IsPublic(expected) {
		return nil
	}
	port := ""
	if parts.HasPort {
		port = ":" + strconv.Itoa(parts.Port)
	}
	return parts.Scheme + "://" + parts.Host + port + "/favicon.ico"
}

func privateHost(host string) bool {
	host = php.Lower(strings.Trim(host, "[]"))
	if net.ParseIP(host) != nil {
		return !dns.IsPublic(host)
	}
	if host == "localhost" || slices.ContainsFunc(localSuffixes, func(suffix string) bool { return strings.HasSuffix(host, suffix) }) {
		return true
	}
	if match := embeddedIPv4.FindStringSubmatch(host); match != nil {
		return !dns.IsPublic(strings.ReplaceAll(match[1], "-", "."))
	}
	if match := embeddedIPv6.FindStringSubmatch(host); match != nil {
		address := strings.ReplaceAll(match[1], "-", ":")
		return net.ParseIP(address) != nil && !dns.IsPublic(address)
	}
	return false
}

// props is a row of the page.
func (s *domainSet) props(r siteRow) inertia.Props {
	parts, public := compose.SplitDomain(r.url), compose.PublicDomain(r.url)
	row := inertia.P("url", r.url)
	icon := favicon(public, r)
	owner := s.Record
	if r.part != nil {
		owner = r.part.Record
		name := r.part.label()
		label := "-"
		if !apiwrite.Blank(name) {
			label = apiwrite.Headline(name)
		}
		if compose.HasBasicAuthLabel(s.Record.Text("docker_compose_raw"), owner.Text("name")) {
			icon = nil
		}
		row = append(row, inertia.P("serviceApplicationId", owner.ID(), "serviceName", name, "serviceLabel", label)...)
	} else {
		if apiwrite.Bool(owner.Raw("is_http_basic_auth_enabled")) {
			icon = nil
		}
		row = append(row, inertia.P("service", r.service)...)
	}
	if r.port != nil && (r.part != nil || r.overridden) {
		parts.Port = strconv.Itoa(*r.port)
	}
	row = append(row, inertia.P("publicUrl", public, "faviconUrl", icon, "dnsStatus", r.status, "dnsMessage", r.message, "internalPort", r.port, "hasPortOverride", r.overridden)...)
	https := s.settings
	if r.part != nil {
		var key, label any
		if r.endpoint != nil {
			key, label = r.endpoint.Key, r.endpoint.Label
		}
		row, https = append(row, inertia.P("endpointKey", key, "endpointLabel", label)...), owner
	} else {
		row = append(row, inertia.P("inheritedPort", r.inherited)...)
	}
	return append(row, inertia.P("isNoindexed", noindexed(owner, r.url), "domainKey", r.key(), "editingParts", partsProp(parts), "direction", s.direction(r),
		"forceHttps", apiwrite.Bool(https.Raw("is_force_https_enabled")))...)
}

func (s *domainSet) rowProps() []inertia.Props {
	list := []inertia.Props{}
	for _, r := range s.rows {
		list = append(list, s.props(r))
	}
	return list
}
