package services

import (
	"slices"
	"strings"

	"app/internal/apiview"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/databases"
	"app/internal/dns"
	"app/internal/domains"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/internal/serverstate"
)

// Part is the kind of a container of a service.
type Part struct{ kind, param, label string }

var (
	Application = Part{"service_application", "app_uuid", "Service application"}
	Database    = Part{"service_database", "database_uuid", "Service database"}
)

// target is one part with its service.
type target struct {
	*apiwrite.Record
	service *apiwrite.Resource
}

func (p Part) find(c *apiwrite.Call, ability string) (t target, err error) {
	if t.service, err = c.Find("service", c.Param("uuid")); err != nil {
		return t, err
	}
	if t.Record, err = c.Load(p.kind, "service_id=$1 AND uuid=$2", t.service.ID(), c.Param(p.param)); err != nil {
		return t, err
	}
	if t.Record == nil {
		return t, apiwrite.NotFound(p.label)
	}
	err = c.Authorize(ability, t.service)
	if err != nil && ability == "update" && c.Authorize("manage", t.service) == nil {
		// The policy of a part drops the reason of the policy of the service.
		err = apiwrite.Denied("")
	}
	return t, err
}

func (t target) server(c *apiwrite.Call) (*serverstate.Server, error) {
	id, err := c.LiveDestinationServer(t.service.Text("destination_type"), t.service.Raw("destination_id"))
	if err != nil {
		return nil, err
	}
	if id == nil {
		return nil, apiwrite.FailMessage(400, "Server is not functional.")
	}
	return serverstate.Load(c.Ctx, c.Tx, *id)
}

// ready gives the server of a part when a command can run on it.
func (t target) ready(c *apiwrite.Call) (*serverstate.Server, error) {
	server, err := t.server(c)
	if err != nil {
		return nil, err
	}
	if server.IsSwarm() {
		return nil, apiwrite.FailMessage(501, "This operation is not supported for Swarm servers yet.")
	}
	if !server.FunctionalOrClose() {
		return nil, apiwrite.FailMessage(400, "Server is not functional.")
	}
	return server, nil
}

func (p Part) act(class, message string, args func(in apiwrite.Input) handoff.Args) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		in, err := c.All()
		if err != nil {
			return nil, err
		}
		part, err := p.find(c, "deploy")
		if err != nil {
			return nil, err
		}
		if _, err := part.ready(c); err != nil {
			return nil, err
		}
		values := args(in)
		values["serviceApplication"] = part.Record.Ref()
		c.Dispatch(handoff.Job{Class: `App\Actions\Service\` + class, Args: values})
		return apiwrite.Message(200, p.label+" "+message+" request queued.")
	}
}

func (p Part) Start() apiwrite.Handler {
	return p.act("DeployServiceApplication", "deploy", func(in apiwrite.Input) handoff.Args {
		return handoff.Args{"pullLatestImages": in.Boolean("latest", false), "forceRebuild": in.Boolean("force", false)}
	})
}

func (p Part) Restart() apiwrite.Handler {
	return p.act("RestartServiceApplication", "restart", func(apiwrite.Input) handoff.Args { return handoff.Args{} })
}

func (p Part) Stop() apiwrite.Handler {
	return p.act("StopServiceApplication", "stop", func(apiwrite.Input) handoff.Args { return handoff.Args{} })
}

// updated saves the Compose file, writes the audit event and gives the new state of the part.
func (p Part) updated(c *apiwrite.Call, part target, in apiwrite.Input) (*apiwrite.Response, error) {
	store, err := composestore.LoadService(c.Unit, part.service.Record)
	if err != nil {
		return nil, err
	}
	if err := store.UpdateCompose(store.Part(part.Record)); err != nil {
		return nil, err
	}
	return nil, c.Audit("api."+p.kind+".updated", apiwrite.M("team_id", c.P.TeamID, "service_uuid", part.service.UUID(), p.kind+"_uuid", part.UUID(), "changed_fields", in.Keys()))
}

func (p Part) reply(c *apiwrite.Call, part target) (*apiwrite.Response, error) {
	if err := c.Commit(); err != nil {
		return nil, err
	}
	body, err := apiview.ServiceChild(c.Ctx, c.DB, c.P.TeamID, part.service.ID(), part.UUID(), p == Application)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, body)
}

var applicationFields = []string{"url", "noindex_domains", "human_name", "description", "image", "exclude_from_status", "is_log_drain_enabled", "is_gzip_enabled",
	"traefik_certificate_resolver", "is_stripprefix_enabled", "is_force_https_enabled", "is_permanent_redirect_enabled", "redirect", "max_restart_count"}

// UpdateApplication changes a service application.
func UpdateApplication(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.JSONBody()
	if err != nil {
		return nil, err
	}
	part, err := Application.find(c, "update")
	if err != nil {
		return nil, err
	}
	errs := in.Validate(nil,
		apiwrite.F("url", apiwrite.RulesOf("applicationDomainRules()")...),
		apiwrite.F("noindex_domains", "sometimes|array|nullable"),
		apiwrite.F("noindex_domains.*", "string"),
		apiwrite.F("human_name", "nullable|string|max:255"),
		apiwrite.F("description", "nullable|string"),
		apiwrite.F("image", "nullable|string"),
		apiwrite.F("exclude_from_status", "sometimes|boolean"),
		apiwrite.F("is_log_drain_enabled", "sometimes|boolean"),
		apiwrite.F("is_gzip_enabled", "sometimes|boolean"),
		apiwrite.F("traefik_certificate_resolver", "sometimes|nullable|string|max:255", "regex:/^[A-Za-z0-9_-]+$/"),
		apiwrite.F("is_stripprefix_enabled", "sometimes|boolean"),
		apiwrite.F("is_force_https_enabled", "sometimes|boolean"),
		apiwrite.F("is_permanent_redirect_enabled", "sometimes|boolean"),
		apiwrite.F("redirect", "sometimes|in:both,www,non-www"),
		apiwrite.F("max_restart_count", "sometimes|integer|min:0"),
	).Extra(in, applicationFields...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}

	records := dns.Of(c, part.service.Record)
	ownHostnames := dns.HostnamesOf(part.Record)
	hostnames, err := records.Hostnames()
	if err != nil {
		return nil, err
	}
	if in.Has("url") || in.Has("redirect") {
		all, err := c.All()
		if err != nil {
			return nil, err
		}
		force := all.Boolean("force_domain_override", false)
		if in.Has("url") {
			if err := setURL(c, part.Record, in.Text("url"), force); err != nil {
				return nil, err
			}
		}
		redirect := part.Text("redirect")
		if in.Has("redirect") {
			redirect = in.Text("redirect")
		}
		if redirect == "www" || redirect == "non-www" {
			if err := addRedirectDomains(c, part.Record, force); err != nil {
				return nil, err
			}
			if in.Has("redirect") && !hasBothWWW(part.Text("fqdn")) {
				return nil, apiwrite.InvalidField("redirect", "The www and non-www redirects need both a www and a non-www domain in url.")
			}
		}
	}
	if in.Has("noindex_domains") {
		if err := part.SetNoindexDomains(phpvalue.Items(in.Get("noindex_domains"))); err != nil {
			return nil, err
		}
	}
	if in.Has("redirect") {
		if err := part.Set("redirect", in.Get("redirect")); err != nil {
			return nil, err
		}
	}
	for _, field := range []string{"human_name", "description", "image"} {
		if in.Has(field) {
			if err := part.Set(field, in.Get(field)); err != nil {
				return nil, err
			}
		}
	}
	if in.Has("traefik_certificate_resolver") {
		value := in.Get("traefik_certificate_resolver")
		if apiwrite.Blank(value) {
			value = nil
		}
		if err := part.Set("traefik_certificate_resolver", value); err != nil {
			return nil, err
		}
	}
	if in.Has("max_restart_count") {
		if err := part.Set("max_restart_count", in.Get("max_restart_count")); err != nil {
			return nil, err
		}
		if err := part.Set("restart_limit_reached", false); err != nil {
			return nil, err
		}
	}
	if in.Boolean("is_log_drain_enabled", false) {
		if err := part.needsLogDrain(c); err != nil {
			return nil, err
		}
	}
	if err := setFlags(part.Record, in, "exclude_from_status", "is_gzip_enabled", "is_stripprefix_enabled", "is_force_https_enabled",
		"is_permanent_redirect_enabled", "is_log_drain_enabled"); err != nil {
		return nil, err
	}
	if err := c.Save(part.Record); err != nil {
		return nil, err
	}
	if err := c.Refresh(part.Record); err != nil {
		return nil, err
	}
	if err := records.QueueReleaseOfRemoved(part.Record, ownHostnames, c.P.TeamID); err != nil {
		return nil, err
	}
	if _, err := records.QueueAutomatic(hostnames); err != nil {
		return nil, err
	}
	if _, err := Application.updated(c, part, in); err != nil {
		return nil, err
	}
	return Application.reply(c, part)
}

func (t target) needsLogDrain(c *apiwrite.Call) error {
	server, err := t.server(c)
	if err != nil || server.LogDrain.Valid {
		return err
	}
	return apiwrite.InvalidField("is_log_drain_enabled", "Log drain is not enabled on the server for this service.")
}

// setURL is ServiceComposeUrl::validateUrlString() and setEditableUrls(). The
// query field force_domain_override allows domains that are already in use.
func setURL(c *apiwrite.Call, part *apiwrite.Record, value string, force bool) error {
	invalid := func(errs []string) error {
		return apiwrite.Fail(422, apiwrite.M("message", "Validation failed.", "errors", errs))
	}
	urls := splitURLs(value)
	errs := compose.DomainErrors(strings.Join(urls, ","))
	if duplicates := repeated(urls); len(duplicates) > 0 && !force {
		errs = append(errs, "The current request contains duplicate URLs: "+strings.Join(duplicates, ", ")+". Use force_domain_override=true to proceed.")
	}
	if len(errs) > 0 {
		return invalid(errs)
	}
	var wanted []string
	for _, url := range urls {
		wanted = append(wanted, phpvalue.ASCIILower(url))
	}
	wanted = unique(wanted)
	var fqdn *string
	if len(wanted) > 0 {
		if err := checkPartDomains(c, part, wanted, force); err != nil {
			return err
		}
		fqdn = new(strings.Join(wanted, ","))
	}
	composestore.SetEditableURLs(part, fqdn)
	return nil
}

func checkPartDomains(c *apiwrite.Call, part *apiwrite.Record, urls []string, force bool) error {
	conflicts, err := domains.Conflicts(c, urls, part.UUID())
	if err != nil {
		return err
	}
	if len(conflicts) > 0 && !force {
		return apiwrite.Fail(409, conflictReply(conflicts))
	}
	return nil
}

// Check the new hosts before adding them. Keep the port of the original URL.
func addRedirectDomains(c *apiwrite.Call, part *apiwrite.Record, force bool) error {
	current := splitURLs(part.Text("fqdn"))
	paired := domains.RedirectPairs(current)
	if len(paired) == len(current) {
		return nil
	}
	added := paired[len(current):]
	if err := checkPartDomains(c, part, added, force); err != nil {
		return err
	}
	overrides := composestore.PortOverrides(part)
	for _, domain := range current {
		port := overrides.Get(compose.DomainWithoutPort(domain))
		if port == nil {
			continue
		}
		pair := domains.RedirectPairs([]string{domain})
		if len(pair) == 2 && slices.Contains(added, pair[1]) {
			overrides.Set(compose.DomainWithoutPort(pair[1]), port)
		}
	}
	if overrides.Len() > 0 {
		part.SetRaw("domain_port_overrides", php.EncodeJSON(overrides))
	} else {
		part.SetRaw("domain_port_overrides", nil)
	}
	return part.Set("fqdn", strings.Join(paired, ","))
}

func repeated(items []string) (out []string) {
	seen := map[string]int{}
	for _, item := range items {
		if seen[item]++; seen[item] == 2 {
			out = append(out, item)
		}
	}
	return out
}

func unique(items []string) (out []string) {
	seen := map[string]bool{}
	for _, item := range items {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	return out
}

func hasBothWWW(fqdn string) bool {
	with, without := false, false
	for url := range strings.SplitSeq(fqdn, ",") {
		if parts, ok := php.ParseURL(phpvalue.StrTrim(url)); ok && parts.Host != nil && php.Truthy(*parts.Host) {
			www := strings.HasPrefix(phpvalue.ASCIILower(*parts.Host), "www.")
			with, without = with || www, without || !www
		}
	}
	return with && without
}

var databaseFields = []string{"human_name", "description", "image", "exclude_from_status", "is_log_drain_enabled", "is_public", "public_port", "public_port_timeout"}

// UpdateDatabase changes a database of a service.
func UpdateDatabase(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.JSONBody()
	if err != nil {
		return nil, err
	}
	part, err := Database.find(c, "update")
	if err != nil {
		return nil, err
	}
	errs := in.Validate(nil,
		apiwrite.F("human_name", "nullable|string|max:255"),
		apiwrite.F("description", "nullable|string"),
		apiwrite.F("image", "sometimes|string"),
		apiwrite.F("exclude_from_status", "sometimes|boolean"),
		apiwrite.F("is_log_drain_enabled", "sometimes|boolean"),
		apiwrite.F("is_public", "sometimes|boolean"),
		apiwrite.F("public_port", "nullable|integer|min:1|max:65535"),
		apiwrite.F("public_port_timeout", "nullable|integer|min:1"),
	).Extra(in, databaseFields...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	proxy := databases.ProxyUpdate(in, part.Record)
	if err := proxy.Authorize(c, missingDeploy); err != nil {
		return nil, err
	}
	if apiwrite.Bool(in.Get("is_log_drain_enabled")) {
		if err := part.needsLogDrain(c); err != nil {
			return nil, err
		}
	}
	if err := proxy.Validate(); err != nil {
		return nil, err
	}
	if proxy.CheckPort {
		server, err := part.server(c)
		if err != nil {
			return nil, err
		}
		if err := databases.CheckPublicPort(c, server.ID, proxy.Port, part.Record); err != nil {
			return nil, err
		}
	}
	fields := apiwrite.M()
	for _, field := range in.Keys() {
		fields.Set(field, in.Get(field))
	}
	if err := part.Fill(fields); err != nil {
		return nil, err
	}
	if err := c.Save(part.Record); err != nil {
		return nil, err
	}
	if err := c.Refresh(part.Record); err != nil {
		return nil, err
	}
	proxy.Dispatch(c.Unit, part.Record)
	if _, err := Database.updated(c, part, in); err != nil {
		return nil, err
	}
	return Database.reply(c, part)
}
