package webdeployments

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/cryptreader"
	"app/internal/dns"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webresource"
)

// Cloudflare Domain Connect works only on Coolify Cloud, which the Go web server does not serve.
const (
	noDomainConnect    = "Automated DNS configuration is only available on Coolify Cloud when Domain Connect is configured."
	noDomainConnectKey = "Automated DNS configuration is only available on Coolify Cloud when a Domain Connect private key is configured."
)

var domainTypes = []string{"application", "service"}

func init() {
	for name, action := range map[string]func(*webresource.Page) (*webauth.Response, error){
		"domains.dns.proposals": showProposals, "domains.dns.create": createRecord, "domains.dns.replace": replaceRecord, "domains.dns.finished": recordFinished,
		"domains.cloudflare.open": openCloudflare, "domains.cloudflare.apply": applyCloudflare,
	} {
		webresource.AddAction(domainTypes, name, webresource.Action("", action))
	}
}

// changeable opens the domains for an action of a user who can update the resource.
func changeable(p *webresource.Page) (*domainSet, error) {
	if err := p.Authorize("update"); err != nil {
		return nil, err
	}
	return openDomains(p)
}

func (s *domainSet) hostnames(all bool, more ...string) []string {
	working, list := map[string]bool{}, []string{}
	add := func(host string) {
		if apiwrite.Bool(host) && !slices.Contains(list, host) {
			list = append(list, host)
		}
	}
	for _, r := range s.rows {
		host := php.Lower(hostOf(r.url))
		working[host] = working[host] || r.status == "ok"
		add(host)
	}
	for _, candidate := range more {
		add(php.Lower(typedHost(candidate)))
	}
	if !all {
		list = slices.DeleteFunc(list, func(host string) bool { return working[host] })
	}
	slices.SortStableFunc(list, phpvalue.Compare)
	return list
}

var urlScheme = regexp.MustCompile(`(?i)^https?://`)

// typedHost is normalizeHostnameInput().
func typedHost(text string) string {
	text, _, _ = strings.Cut(urlScheme.ReplaceAllString(php.TrimSpace(text), ""), "/")
	text, _, _ = strings.Cut(text, ":")
	return strings.TrimRight(text, ".")
}

// dnsProps is dnsView(): the records that the domains need.
func (s *domainSet) dnsProps() inertia.Props {
	hints, lines, width := []inertia.Props{}, [][3]string{}, 0
	for _, host := range s.hostnames(false) {
		if host = typedHost(host); !strings.Contains(host, ".") || net.ParseIP(host) != nil {
			continue
		}
		for _, record := range [][2]string{{"A", s.addresses.V4}, {"AAAA", s.addresses.V6}} {
			if record[1] == "" {
				continue
			}
			hints = append(hints, inertia.P("type", record[0], "name", host, "value", record[1], "isPublic", dns.IsPublic(record[1])))
			lines, width = append(lines, [3]string{host + ".", record[0], record[1]}), max(width, len(host)+1)
		}
	}
	var text strings.Builder
	for _, line := range lines {
		fmt.Fprintf(&text, "%-*s  IN %-5s %s\n", width, line[0], line[1], line[2])
	}
	address := s.addresses.First()
	if address == "" {
		address = "Unavailable"
	}
	return inertia.P("serverIp", s.address, "domainConnectAvailable", false, "cloudflare", inertia.P("hosts", s.hostnames(true), "ip", address),
		"dnsHints", hints, "dnsCopyText", text.String(), "noPublicAddressMessage", dns.NoPublicAddressMessage)
}

func (s *domainSet) records() *dns.Resource {
	return dns.New(s.Unit).Resource(s.Record, s.TeamID, teamWide(s.Page))
}

// findProposals is LoadDnsProviderProposals.
func (s *domainSet) findProposals(hostnames []string) ([]proposal, error) {
	records, list := s.records(), []proposal{}
	for _, hostname := range hostnames {
		zones, err := records.FindZones(s.TeamID, hostname, "")
		if err != nil {
			return nil, err
		}
		if len(zones) == 0 {
			continue
		}
		managed, err := s.Unit.Exists("managed_dns_records WHERE team_id=$1 AND name=$2", s.TeamID, hostname)
		if err != nil {
			return nil, err
		}
		for _, zone := range zones {
			list = append(list, proposal{hostname, zone, orNil(s.addresses.First()), managed})
		}
	}
	return list, nil
}

func (s *domainSet) propose(r *domainResult) error {
	list, err := s.findProposals(s.hostnames(true))
	r.setProposals(list)
	return err
}

func showProposals(p *webresource.Page) (*webauth.Response, error) {
	s, err := changeable(p)
	if err != nil {
		return nil, err
	}
	r := &domainResult{}
	if err := s.propose(r); err != nil {
		return nil, err
	}
	r.event("open-dns-records-modal")
	return domainAnswer(p, r)
}

// users are the resources that a record of the hostname belongs to. The one of the first row comes first.
func (s *domainSet) users(hostname string) []*apiwrite.Record {
	if !s.isService() {
		return []*apiwrite.Record{s.Record}
	}
	var list []*apiwrite.Record
	for _, r := range s.rows {
		if php.Lower(hostOf(r.url)) == hostname && !slices.Contains(list, r.part.Record) {
			list = append(list, r.part.Record)
		}
	}
	return list
}

func (s *domainSet) uses(hostname string) bool {
	return slices.ContainsFunc(s.rows, func(r siteRow) bool { return hostOf(r.url) != "" && php.Lower(hostOf(r.url)) == hostname })
}

func (s *domainSet) zone(records *dns.Resource, hostname string, id int64) (*dns.Zone, error) {
	zones, err := records.FindZones(s.TeamID, hostname, "")
	for _, zone := range zones {
		if zone.ID == id {
			return zone, err
		}
	}
	return nil, err
}

// markDNS is markDnsStatus().
func (s *domainSet) markDNS(hostnames []string, status, message string) error {
	for i := range s.rows {
		if r := &s.rows[i]; slices.Contains(hostnames, php.Lower(hostOf(r.url))) {
			r.status, r.message, r.checkedAt = status, message, s.now()
		}
	}
	return s.persist()
}

func busy(hostname string) string {
	return "Another DNS change for " + hostname + " is in progress. Try again in a few seconds."
}

// change makes the DNS change for one hostname. missing is the toast when no zone or address fits.
func (s *domainSet) change(r *domainResult, hostname string, zoneID int64, requested any, missing string) (*dns.Resource, dns.Change, error) {
	change := dns.Change{Hostname: hostname, OnlyUnused: !teamWide(s.Page)}
	if len(s.addresses.Public()) == 0 {
		r.toast("error", dns.NoPublicAddressMessage)
		return nil, change, nil
	}
	records := s.records()
	var err error
	if change.Zone, err = s.zone(records, hostname, zoneID); err != nil {
		return nil, change, err
	}
	if change.Content = s.addresses.First(); requested != nil {
		change.Content = s.addresses.Content(apiwrite.String(requested))
	}
	if change.Zone == nil || change.Content == "" || !s.uses(hostname) {
		r.toast("error", missing)
		return nil, change, nil
	}
	if ok, err := records.MayClaim(hostname); err != nil {
		return nil, change, err
	} else if !ok {
		r.toast("error", dns.TeamWideAccessMessage)
		return nil, change, nil
	}
	change.Users = s.users(hostname)
	return records, change, nil
}

func createRecord(p *webresource.Page) (*webauth.Response, error) {
	in, err := validate(p.Context, apiwrite.F("hostname", "required|string|max:253"), apiwrite.F("zoneId", "required|integer"), apiwrite.F("content", "nullable|string|max:64"))
	if err != nil {
		return nil, err
	}
	s, err := changeable(p)
	if err != nil {
		return nil, err
	}
	r, hostname, zoneID := &domainResult{}, php.Lower(in.Text("hostname")), apiwrite.Int(in.Get("zoneId"))
	records, change, err := s.change(r, hostname, zoneID, in.Get("content"), "No connected DNS provider or public server IP is available for this domain.")
	if err != nil {
		return nil, err
	}
	if records == nil {
		return domainAnswer(p, r)
	}
	_, err = records.Manager.Create(change)
	conflict, conflicts := errors.AsType[*dns.Conflict](err)
	switch {
	case conflicts:
		r.found = map[string]*dns.Conflict{hostname + "|" + strconv.FormatInt(zoneID, 10): conflict}
	case errors.Is(err, dns.ErrBusy):
		r.toast("error", busy(hostname))
	case err != nil:
		err = r.providerError(err)
	default:
		if err = s.markDNS([]string{hostname}, "ok", "DNS record created through "+change.Zone.Token.Name+"."); err == nil {
			r.toast("success", "DNS record created for "+hostname+".")
			err = s.propose(r)
		}
	}
	if err != nil && !conflicts && !errors.Is(err, dns.ErrBusy) {
		return nil, err
	}
	return domainAnswer(p, r)
}

// providerError shows an error of the DNS provider.
func (r *domainResult) providerError(err error) error {
	if errors.Is(err, dns.ErrTeamWideAccess) {
		r.toast("error", dns.TeamWideAccessMessage)
		return nil
	}
	return r.handled(err)
}

func replaceRecord(p *webresource.Page) (*webauth.Response, error) {
	in, err := validate(p.Context, apiwrite.F("hostname", "required|string|max:253"), apiwrite.F("zoneId", "required|integer"))
	if err != nil {
		return nil, err
	}
	s, err := changeable(p)
	if err != nil {
		return nil, err
	}
	stored, err := dnsConflicts(p)
	if err != nil {
		return nil, err
	}
	const gone = "The DNS conflict is no longer available. Check the record again."
	r, hostname, zoneID := &domainResult{}, php.Lower(in.Text("hostname")), apiwrite.Int(in.Get("zoneId"))
	key := hostname + "|" + strconv.FormatInt(zoneID, 10)
	conflict := stored.Get(key)
	text := func(field string) any {
		if text, ok := conflict.Get(field).Str(); ok {
			return text
		}
		return nil
	}
	if conflict.Kind() != phpserialize.Array && len(s.addresses.Public()) > 0 {
		r.toast("error", gone)
		return domainAnswer(p, r)
	}
	records, change, err := s.change(r, hostname, zoneID, text("proposed"), gone)
	if err != nil {
		return nil, err
	}
	if records == nil {
		return domainAnswer(p, r)
	}
	_, err = records.Manager.Replace(change, apiwrite.String(text("record_id")), apiwrite.String(text("current")))
	if errors.Is(err, dns.ErrBusy) {
		r.toast("error", busy(hostname))
		return domainAnswer(p, r)
	}
	r.resolved = []string{key}
	if err == nil {
		r.toast("success", "DNS record replaced for "+hostname+".")
		err = s.propose(r)
	} else {
		err = r.providerError(err)
	}
	if err != nil {
		return nil, err
	}
	return domainAnswer(p, r)
}

// recordFinished is ApplyDnsRecordConfigurationFinished: the browser passes on the event of the job.
func recordFinished(p *webresource.Page) (*webauth.Response, error) {
	in, err := validate(p.Context, apiwrite.F("event", "required|array"))
	if err != nil {
		return nil, err
	}
	s, err := changeable(p)
	if err != nil {
		return nil, err
	}
	r := &domainResult{}
	event, err := finishedEvent(p, in.Get("event"))
	if err != nil {
		return nil, err
	}
	text := func(v *phpserialize.Value, name string) (string, bool) { return v.Get(name).Str() }
	hostname, ok1 := text(event, "hostname")
	kind, ok2 := text(event, "resourceType")
	credential, ok3 := text(event, "credential")
	message, ok4 := text(event, "message")
	id, ok5 := scalar(event.Get("resourceId"))
	team, ok6 := scalar(event.Get("teamId"))
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || event.Get("successful").Kind() != phpserialize.Bool || !php.IsNumeric(team) || apiwrite.Int(team) != s.TeamID {
		return domainAnswer(p, r)
	}
	host := php.Lower(hostname)
	users := s.users(host)
	if len(users) == 0 || users[0].Model.Class != kind || strconv.FormatInt(users[0].ID(), 10) != id {
		return domainAnswer(p, r)
	}
	if event.Get("successful").Truthy() {
		if err := s.markDNS([]string{host}, "ok", "DNS record created through "+credential+"."); err != nil {
			return nil, err
		}
		r.toast("success", message)
		return domainAnswer(p, r)
	}
	conflict := event.Get("conflict")
	zone, okZone := scalar(conflict.Get("zone_id"))
	record, okRecord := text(conflict, "record_id")
	current, okCurrent := text(conflict, "current")
	proposed, okProposed := text(conflict, "proposed")
	if okZone && php.IsNumeric(zone) && okRecord && okCurrent && okProposed {
		r.found = map[string]*dns.Conflict{host + "|" + strconv.FormatInt(apiwrite.Int(zone), 10): {RecordID: record, Current: current, Proposed: proposed}}
		if err := s.propose(r); err != nil {
			return nil, err
		}
		r.open = true
	}
	if err := s.markDNS([]string{host}, "failed", message); err != nil {
		return nil, err
	}
	r.toast("error", "DNS record could not be added for "+hostname+": "+message)
	return domainAnswer(p, r)
}

// scalar is the text of a number or a string.
func scalar(v *phpserialize.Value) (string, bool) {
	if number, ok := v.Integer(); ok {
		return strconv.FormatInt(number, 10), true
	}
	return v.Str()
}

// finishedEvent opens the sealed data of a team event. Data that Coolify did not seal comes from the browser as it is.
func finishedEvent(p *webresource.Page, input any) (*phpserialize.Value, error) {
	event, ok := input.(*apiwrite.Map)
	if !ok {
		return phpserialize.List(), nil
	}
	if !event.Has("payload") {
		return phpserialize.From(event), nil
	}
	sealed, ok := event.Get("payload").(string)
	if !ok {
		return nil, &webauth.Abort{Status: http.StatusInternalServerError, Message: "Server Error"}
	}
	text, err := cryptreader.String(p.Unit.Crypt, sealed)
	if err != nil {
		return phpserialize.List(), nil
	}
	value, err := phpserialize.ParseInert(text)
	if err != nil {
		return nil, err
	}
	if value.Kind() != phpserialize.Array {
		return phpserialize.List(), nil
	}
	return value, nil
}

func candidates(p *webresource.Page) ([]string, error) {
	in, err := validate(p.Context, apiwrite.F("candidates", "nullable|array|max:2"), apiwrite.F("candidates.*", "nullable|string|max:2048"))
	if err != nil {
		return nil, err
	}
	var list []string
	for _, value := range items(in.Get("candidates")) {
		if text := apiwrite.String(value); !apiwrite.Blank(text) {
			list = append(list, text)
		}
	}
	return list, nil
}

// items are the values of a submitted array.
func items(value any) []any {
	switch value := value.(type) {
	case []any:
		return value
	case *apiwrite.Map:
		var list []any
		for _, key := range value.Keys() {
			list = append(list, value.Get(key))
		}
		return list
	}
	return nil
}

func openCloudflare(p *webresource.Page) (*webauth.Response, error) {
	typed, err := candidates(p)
	if err != nil {
		return nil, err
	}
	s, err := changeable(p)
	if err != nil {
		return nil, err
	}
	r := &domainResult{}
	r.toast("error", noDomainConnect)
	return domainAnswer(p, r, "cloudflareOpen", false, "cloudflareHosts", s.hostnames(true, typed...))
}

func applyCloudflare(p *webresource.Page) (*webauth.Response, error) {
	if _, err := candidates(p); err != nil {
		return nil, err
	}
	if _, err := changeable(p); err != nil {
		return nil, err
	}
	r := &domainResult{}
	r.toast("error", noDomainConnectKey)
	return domainAnswer(p, r, "cloudflareOpen", true)
}

// configure is ConfigureDnsForNewDomains: it tells whether a DNS provider of the team handles the domains.
func (s *domainSet) configure(r *domainResult, urls []string) (bool, error) {
	hostnames := hosts(urls)
	list, err := s.findProposals(hostnames)
	if err != nil {
		return false, err
	}
	r.setProposals(list)
	if len(list) == 0 || s.address == nil || net.ParseIP(*s.address) == nil {
		return false, nil
	}
	content := s.addresses.First()
	if content == "" {
		r.toast("warning", dns.NoPublicAddressMessage)
		return false, nil
	}
	if err := s.markDNS(hostnames, "pending", "A connected DNS provider can create this record."); err != nil {
		return false, err
	}
	records, seen := s.records(), map[string]int{}
	for _, one := range list {
		seen[one.hostname]++
	}
	for _, one := range list {
		claim, err := records.MayClaim(one.hostname)
		if err != nil {
			return false, err
		}
		if seen[one.hostname] != 1 || !claim || !one.zone.Token.Automatic {
			r.open = true
			return true, nil
		}
	}
	for _, one := range list {
		args := handoff.Args{"teamId": s.TeamID, "zoneId": one.zone.ID, "resourceType": nil, "resourceId": nil, "hostname": one.hostname, "content": content, "onlyUnusedHostname": !teamWide(s.Page)}
		if users := s.users(one.hostname); len(users) > 0 {
			args["resourceType"], args["resourceId"] = users[0].Model.Class, users[0].ID()
		}
		s.Unit.Dispatch(handoff.Job{Class: `App\Jobs\ConfigureDnsRecordJob`, Args: args})
		r.toast("info", "Adding DNS record for "+one.hostname+".")
	}
	return true, nil
}

// configureEdited is ConfigureDnsForNewDomains::afterEdit(). It returns the domains that still need a check.
func (s *domainSet) configureEdited(r *domainResult, urls, previous []string) ([]string, error) {
	added := slices.DeleteFunc(slices.Clone(urls), func(url string) bool {
		host := php.Lower(hostOf(url))
		return host == "" || slices.Contains(previous, host)
	})
	if len(added) == 0 {
		return urls, nil
	}
	if handled, err := s.configure(r, added); err != nil || !handled {
		return urls, err
	}
	return slices.DeleteFunc(slices.Clone(urls), func(url string) bool { return slices.Contains(added, url) }), nil
}

func (r *domainResult) released(result dns.Result, change string) {
	switch result {
	case dns.ChangedExternally:
		r.toast("warning", "The domain was "+change+", but its DNS record changed externally and was left untouched.")
	case dns.Failed:
		r.toast("warning", "The domain was "+change+", but the deletion of its DNS record could not be confirmed because the DNS provider did not respond. Coolify still tracks the record; check it at the DNS provider.")
	case dns.Busy:
		r.toast("warning", "The domain was "+change+", but another DNS change for the same hostname was in progress. Its DNS record was left untouched.")
	}
}

// release is ReleaseManagedDns for a removed domain.
func (s *domainSet) release(r *domainResult, rec *apiwrite.Record, url string, remove bool) error {
	host := hostOf(url)
	if host == "" {
		return nil
	}
	result, err := dns.New(s.Unit).ReleaseHostname(rec, host, s.TeamID, remove)
	r.released(result, "removed")
	return err
}

// releaseEdited is ReleaseManagedDns::afterEdit(): it releases the hostnames that an edit removed.
func (s *domainSet) releaseEdited(r *domainResult, rec *apiwrite.Record, previous []string) error {
	worst := dns.Result("")
	manager := dns.New(s.Unit)
	for _, hostname := range previous {
		result, err := manager.ReleaseHostname(rec, hostname, s.TeamID, true)
		if err != nil {
			return err
		}
		worst = worst.Worse(result)
	}
	r.released(worst, "updated")
	return nil
}
