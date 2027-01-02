package applications

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/domains"
	"app/internal/gitsource"
	"app/internal/phpvalue"
)

// settingsOf is applicationSettingsFromRequest().
func settingsOf(in apiwrite.Input) *apiwrite.Map {
	settings := apiwrite.M()
	for _, field := range settingFields {
		switch {
		case !in.Has(field):
		case slices.Contains(settingValues, field):
			settings.Set(field, in.Get(field))
		default:
			settings.Set(field, in.Boolean(field, false))
		}
	}
	const prefix = "custom_container_name_prefix"
	if settings.Has(prefix) {
		switch value := settings.Get(prefix).(type) {
		case []any, *apiwrite.Map:
		default:
			settings.Set(prefix, nil)
			if slug := php.Slug(apiwrite.String(value)); apiwrite.Bool(slug) {
				settings.Set(prefix, slug)
			}
		}
	}
	// Only consistent container naming uses the internal name.
	if !apiwrite.Blank(settings.Get("custom_internal_name")) && !settings.Has("is_consistent_container_name_enabled") {
		settings.Set("is_consistent_container_name_enabled", true)
	}
	return settings
}

// checkNames checks the container names of a new application.
func checkNames(c *apiwrite.Call, settings *apiwrite.Map, server int64) error {
	if err := checkPrefix(c, settings, server, nil); err != nil {
		return err
	}
	return checkInternalName(c, settings, server, nil)
}

func idOf(app *application.Application) int64 {
	if app == nil {
		return 0
	}
	return app.ID()
}

// checkPrefix is containerNamePrefixValidationResponse(). app is nil for a new application.
func checkPrefix(c *apiwrite.Call, settings *apiwrite.Map, server int64, app *application.Application) error {
	const field = "custom_container_name_prefix"
	prefix := settings.Get(field)
	text, ok := prefix.(string)
	if prefix != nil && !ok {
		return apiwrite.InvalidField(field, "The custom container name prefix field must be a string.")
	}
	if apiwrite.Blank(text) {
		return nil
	}
	used, err := application.NameInUse(c.Unit, text, server, idOf(app))
	if used {
		return apiwrite.InvalidField(field, "This container name prefix is already in use by another application.")
	}
	return err
}

// checkInternalName is customInternalNameValidationResponse().
func checkInternalName(c *apiwrite.Call, settings *apiwrite.Map, server int64, app *application.Application) error {
	const field = "custom_internal_name"
	name := settings.Get(field)
	if apiwrite.Blank(name) {
		return nil
	}
	if settings.Get("is_consistent_container_name_enabled") == false {
		return apiwrite.InvalidField(field, "Set is_consistent_container_name_enabled to true to use custom_internal_name. Coolify ignores the custom internal name while consistent container naming is turned off.")
	}
	text, ok := name.(string)
	if !ok || app != nil && app.Settings.Get(field) == text {
		return nil
	}
	// A deployment removes the container with this name.
	used, err := application.NameInUse(c.Unit, text, server, idOf(app))
	if used {
		return apiwrite.InvalidField(field, "This custom container name is already in use by another application on this server.")
	}
	return err
}

// checkReplicas refuses replicas and a load balancer strategy that the server
// or the other settings do not allow.
func checkReplicas(in apiwrite.Input, app *application.Application) error {
	if apiwrite.Int(in.Get("replicas")) > 1 {
		reason, err := app.ReplicasUnavailable()
		if err != nil {
			return err
		}
		if reason != "" {
			return apiwrite.InvalidField("replicas", reason)
		}
	}
	strategy := in.Text("load_balancer_strategy")
	if strategy == "" || strategy == app.Text("load_balancer_strategy") {
		return nil
	}
	if reason := app.StrategyUnavailable(strategy); reason != "" {
		return apiwrite.InvalidField("load_balancer_strategy", reason)
	}
	return nil
}

// checkData is validateDataApplications(). uuid is the changed application.
func checkData(c *apiwrite.Call, in apiwrite.Input, server *application.Server, uuid string) error {
	if in.Get("http_basic_auth_hash_algorithm") == "argon2id" && !server.SupportsArgon2id() {
		return apiwrite.InvalidField("http_basic_auth_hash_algorithm", "Argon2id needs a server that runs the Caddy proxy, version 2.11 or newer.")
	}
	if mappings, ok := in.Get("ports_mappings").(string); ok && repeatsHostPort(mappings) {
		return apiwrite.InvalidField("ports_mappings", "Each host IP, port, and protocol can only be used once.")
	}
	if in.Has("custom_labels") {
		labels, ok := decodeLabels(in.Get("custom_labels"))
		if !ok {
			return apiwrite.InvalidField("custom_labels", "The custom_labels should be base64 encoded.")
		}
		in.Set("custom_labels", phpvalue.Base64(labels))
	}
	if !in.Has("domains") || !server.RunsProxy() {
		return nil
	}
	return checkApplicationDomains(c, in, uuid)
}

func checkApplicationDomains(c *apiwrite.Call, in apiwrite.Input, uuid string) error {
	urls := in.Text("domains")
	if errs := compose.DomainErrors(urls); len(errs) > 0 {
		return apiwrite.Fail(http.StatusUnprocessableEntity, apiwrite.M("message", "Validation failed.", "errors", errs))
	}
	normalizeDomains(in)
	urls = in.Text("domains")
	return checkConflicts(c, compose.DomainList(&urls), uuid, in.Boolean("force_domain_override", false))
}

func checkConflicts(c *apiwrite.Call, urls []string, uuid string, force bool) error {
	if len(urls) == 0 || force {
		return nil
	}
	conflicts, err := domains.Conflicts(c, urls, uuid)
	if err != nil || len(conflicts) == 0 {
		return err
	}
	return apiwrite.Fail(http.StatusConflict, apiwrite.M(
		"message", "Domain conflicts detected. Use force_domain_override=true to proceed.",
		"conflicts", conflicts,
		"warning", "Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.",
	))
}

// composeDomain is one item of docker_compose_domains.
type composeDomain struct {
	name             string
	domain, redirect any
	redirects        bool // The item has a redirect, which can be null.
}

func composeDomainsOf(in apiwrite.Input) []composeDomain {
	var items []any
	switch list := in.Get("docker_compose_domains").(type) {
	case []any:
		items = list
	case *apiwrite.Map:
		for _, key := range list.Keys() {
			items = append(items, list.Get(key))
		}
	}
	var out []composeDomain
	for _, item := range items {
		if fields, ok := item.(*apiwrite.Map); ok {
			out = append(out, composeDomain{apiwrite.String(fields.Get("name")), fields.Get("domain"), fields.Get("redirect"), fields.Has("redirect")})
		}
	}
	return out
}

// checkComposeDomains checks the URLs of all items together. Its last error
// line has the text end.
func checkComposeDomains(c *apiwrite.Call, items []composeDomain, uuid, end string, force bool) error {
	var urls, errs, duplicates []string
	for _, item := range items {
		text, _ := item.domain.(string)
		text = phpvalue.StrTrim(strings.TrimSuffix(strings.TrimPrefix(text, ","), ","))
		for url := range strings.SplitSeq(text, ",") {
			if url = phpvalue.StrTrim(url); !apiwrite.Bool(url) {
				continue
			}
			if slices.Contains(urls, url) && !slices.Contains(duplicates, url) {
				duplicates = append(duplicates, url)
			}
			urls = append(urls, url)
			if !compose.ValidDomain(url) {
				errs = append(errs, "Invalid URL: "+url)
			}
		}
	}
	if len(duplicates) > 0 && !force {
		errs = append(errs, "The current request contains conflicting URLs: "+strings.Join(duplicates, ", ")+" Use force_domain_override=true to proceed."+end)
	}
	if len(errs) > 0 {
		return apiwrite.Fail(http.StatusUnprocessableEntity, apiwrite.M("message", "Validation failed.", "errors", apiwrite.M("docker_compose_domains", errs)))
	}
	return checkConflicts(c, urls, uuid, force)
}

func (r *creation) setComposeDomains(app *apiwrite.Record) error {
	if !r.in.Has("docker_compose_domains") {
		return nil
	}
	end := ""
	if r.kind == GithubApp || r.kind == GiteaApp {
		end = " "
	}
	items := composeDomainsOf(r.in)
	if err := checkComposeDomains(r.c, items, "", end, r.force); err != nil {
		return err
	}
	entries := php.NewArray()
	for _, item := range items {
		entry := php.Map("domain", item.domain)
		if redirect, ok := item.redirect.(string); ok {
			entry.Set("redirect", redirect)
		}
		entries.Set(item.name, entry)
	}
	if entries.Len() == 0 {
		return nil
	}
	return storeComposeDomains(app, entries, nil)
}

// storeComposeDomains is normalizeDockerComposeDomainPorts(): the ports move
// from the domains to domain_port_overrides.
func storeComposeDomains(app *apiwrite.Record, entries, overrides *php.Array) error {
	var all []string
	for _, entry := range entries.Values() {
		if domain := php.String(entry.(*php.Array).Get("domain")); php.Truthy(domain) {
			all = append(all, domain)
		}
	}
	text := strings.Join(all, ",")
	_, ports := compose.NormalizeDomainPorts(&text, overrides)
	for _, key := range entries.Keys() {
		entry := entries.Get(key).(*php.Array)
		domain := php.String(entry.Get("domain"))
		list := compose.DomainList(&domain)
		for i, url := range list {
			list[i] = compose.DomainWithoutPort(url)
		}
		entry.Set("domain", strings.Join(list, ","))
	}
	if err := app.Set("docker_compose_domains", php.EncodeJSON(entries)); err != nil {
		return err
	}
	var value any
	if ports != nil {
		value, _ = apiwrite.Decode([]byte(php.EncodeJSON(ports)))
	}
	return app.Set("domain_port_overrides", value)
}

// source finds the git source of the request and asks it for the repository.
func (r *creation) source() (*apiwrite.Map, error) {
	if r.kind == GithubApp {
		return githubSource(r.c, r.in.Text("github_app_uuid"), r.in.Text("git_repository"))
	}
	return giteaSource(r.c, r.in.Text("gitea_app_uuid"), r.in.Text("git_repository"))
}

func teamSource(c *apiwrite.Call, kind, uuid string) (*apiwrite.Record, error) {
	return c.Load(kind, "uuid=$1 AND (team_id=$2 OR is_system_wide)", uuid, c.P.TeamID)
}

func sourceAttributes(source *apiwrite.Record, path string, id any) *apiwrite.Map {
	return apiwrite.M("git_repository", phpvalue.StrTrim(path), "source_type", source.Model.Class, "source_id", source.ID(), "repository_project_id", id)
}

// githubSource is githubAppRepository().
func githubSource(c *apiwrite.Call, uuid, repository string) (*apiwrite.Map, error) {
	source, err := teamSource(c, "github_app", uuid)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return nil, apiwrite.NotFound("Github App")
	}
	client, err := gitsource.ForCall(c)
	if err != nil {
		return nil, err
	}
	github, err := client.Github(c.Ctx, source.ID())
	if err != nil {
		return nil, err
	}
	found, err := client.LookupGithub(c.Ctx, github, repository)
	if known, ok := errors.AsType[*gitsource.Error](err); ok {
		status := known.Code
		if status == 0 {
			status = http.StatusBadRequest
		}
		return nil, apiwrite.FailMessage(status, known.Message)
	}
	if status, message, ok := gitsource.AppFailure(err); ok {
		return nil, apiwrite.FailMessage(status, message)
	}
	if err != nil {
		return nil, err
	}
	return sourceAttributes(source, found.Path, found.ID), nil
}

// giteaSource is gitSourceRepository() for a Gitea app of the team.
func giteaSource(c *apiwrite.Call, uuid, repository string) (*apiwrite.Map, error) {
	source, err := teamSource(c, "gitea_app", uuid)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return nil, apiwrite.NotFound("Gitea App")
	}
	client, err := gitsource.ForCall(c)
	if err != nil {
		return nil, err
	}
	gitea, err := client.Gitea(c.Ctx, source.ID())
	if err != nil {
		return nil, err
	}
	if !gitea.Connected() {
		return nil, apiwrite.NotFound("Gitea App")
	}
	found, err := client.ResolveOAuth(c.Ctx, gitea, repository)
	if err != nil {
		return nil, sourceError(err)
	}
	return sourceAttributes(source, found.Path, found.ID), nil
}

// sourceError is the reply for an exception of resolveGitSourceRepository().
func sourceError(err error) error {
	known, ok := errors.AsType[*gitsource.Error](err)
	switch {
	case !ok:
		return apiwrite.InvalidField("git_repository", err.Error())
	case known.Code == http.StatusNotFound:
		return apiwrite.FailMessage(http.StatusNotFound, known.Message)
	}
	return apiwrite.FailMessage(http.StatusBadRequest, known.Message)
}
