package domains

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/handlers/web/support"
	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/remote"
	"app/internal/webauth"
	"app/internal/webresource"
)

// domainResult is DomainResult: what a domain action tells the page.
type domainResult struct {
	toasts    []support.Toast
	events    []string
	invalid   inertia.Props // The field errors.
	conflicts []any
	port      *int // The port that needs a confirmation.
	required  any  // The port that a service requires, and the requested one.
	proposals []proposal
	loaded    bool // The action loaded the proposals.
	open      any  // Whether the dialog of the DNS providers opens. nil leaves it.
	urls      []string
	saved     bool
	found     map[string]*dns.Conflict // Conflicts at the DNS provider, by "hostname|zone ID".
	resolved  []string
}

// proposal is a zone of a connected DNS provider that can hold the record of a hostname.
type proposal struct {
	hostname string
	zone     *dns.Zone
	target   any
	managed  bool
}

func (r *domainResult) toast(kind, message string) {
	r.toasts = append(r.toasts, support.Toast{Type: kind, Title: strings.ToUpper(kind[:1]) + kind[1:], Text: message})
}

func (r *domainResult) event(name string) {
	if !slices.Contains(r.events, name) {
		r.events = append(r.events, name)
	}
}

func (r *domainResult) refuse(field, message string) { r.invalid = inertia.P(field, message) }

// handled is handleError(): the user sees the message of the exception. Other errors are internal.
func (r *domainResult) handled(err error) error {
	if err == nil {
		return nil
	}
	message, ok := support.Refusal(err)
	if provider, is := errors.AsType[*dns.Error](err); is {
		message, ok = provider.Message, true
	}
	if !ok {
		return err
	}
	r.toast("error", message)
	return nil
}

func (r *domainResult) setProposals(list []proposal) { r.proposals, r.loaded = list, true }

// domainAnswer is AnswersDomainActions::answer(). It keeps the conflicts at the DNS provider for "Replace record".
func domainAnswer(p *webresource.Page, r *domainResult, extra ...any) (*webauth.Response, error) {
	stored, err := dnsConflicts(p)
	if err != nil {
		return nil, err
	}
	if len(r.found) > 0 || len(r.resolved) > 0 {
		for key, conflict := range r.found {
			stored.Set(key, phpserialize.From(apiwrite.M("record_id", conflict.RecordID, "current", conflict.Current, "proposed", conflict.Proposed)))
		}
		for _, key := range r.resolved {
			stored.Delete(key)
		}
		cache, err := pageCache(p)
		if err != nil {
			return nil, err
		}
		if err := cache.PutValue(p, conflictsKey(p), stored, time.Hour); err != nil {
			return nil, err
		}
	}
	conflicts := inertia.Props{}
	for _, item := range stored.Items() {
		current, _ := item.Value.Get("current").Str()
		proposed, _ := item.Value.Get("proposed").Str()
		conflicts = append(conflicts, inertia.P(item.Key.String(), inertia.P("current", current, "proposed", proposed))...)
	}
	var proposals, claims any
	if r.loaded {
		list := []inertia.Props{}
		for _, one := range r.proposals {
			list = append(list, inertia.P("hostname", one.hostname, "zoneId", one.zone.ID, "zone", one.zone.Name, "credential", one.zone.Token.Name, "target", one.target, "managed", one.managed))
		}
		proposals = list
	}
	if r.conflicts != nil {
		claims = r.conflicts
	}
	data := inertia.P("events", append([]string{}, r.events...), "errors", assoc(r.invalid), "saved", r.saved, "conflicts", claims,
		"dnsProvider", inertia.P("open", r.open, "proposals", proposals, "conflicts", assoc(conflicts)), "openUrls", append([]string{}, r.urls...))
	return support.Answer(p.Context, append(data, inertia.P(extra...)...), r.toasts...)
}

// assoc is a PHP array with text keys: the empty one is a list in JSON.
func assoc(props inertia.Props) any {
	if len(props) == 0 {
		return []any{}
	}
	return props
}

func pageCache(p *webresource.Page) (remote.RedisCache, error) {
	cache, err := p.Unit.Cache()
	if err != nil {
		return remote.RedisCache{}, err
	}
	redis, ok := cache.(remote.RedisCache)
	if !ok {
		return redis, errors.New("webdeployments: no Redis cache")
	}
	return redis, nil
}

func conflictsKey(p *webresource.Page) string {
	return "domains:dns-conflicts:" + strconv.FormatInt(p.User.ID, 10) + ":" + p.Record.Model.Class + ":" + strconv.FormatInt(p.Record.ID(), 10)
}

// dnsConflicts reads the conflicts that an earlier action of the user found.
func dnsConflicts(p *webresource.Page) (*phpserialize.Value, error) {
	cache, err := pageCache(p)
	if err != nil {
		return nil, err
	}
	stored, err := cache.GetValue(p, conflictsKey(p))
	if err != nil {
		return nil, err
	}
	if stored == nil || stored.Kind() != phpserialize.Array {
		return phpserialize.List(), nil
	}
	return stored, nil
}
