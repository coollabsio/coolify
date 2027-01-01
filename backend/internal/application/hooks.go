// Package application ports the domain code of App\Models\Application that the
// API, live jobs and other writers share. Import it before you save an
// application: its hooks run on every write.
package application

import (
	"encoding/base64"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/envvars"
	"app/internal/phpvalue"
	"app/models"

	"go.laravel.com/str"
)

func init() {
	mutate := func(field string, fn func(rec *apiwrite.Record, value any) any) {
		apiwrite.RegisterMutator("application", field, func(_ *apiwrite.Unit, rec *apiwrite.Record, value any) (any, error) { return fn(rec, value), nil })
	}
	mutate("ports_mappings", func(_ *apiwrite.Record, value any) any {
		if value == "" {
			return nil
		}
		return value
	})
	mutate("base_directory", func(_ *apiwrite.Record, value any) any { return "/" + strings.TrimLeft(apiwrite.String(value), "/") })
	mutate("publish_directory", func(_ *apiwrite.Record, value any) any {
		if !apiwrite.Bool(value) {
			return nil
		}
		return "/" + strings.TrimLeft(apiwrite.String(value), "/")
	})
	mutate("status", func(_ *apiwrite.Record, value any) any { return applicationStatus(apiwrite.String(value)) })
	mutate("dockerfile_location", func(rec *apiwrite.Record, value any) any {
		if value != nil && value != "" {
			return absolutePath(apiwrite.String(value))
		}
		if rec.Raw("build_pack") == "dockerfile" {
			return "/Dockerfile"
		}
		return nil
	})
	mutate("docker_compose_location", func(_ *apiwrite.Record, value any) any {
		if value == nil || value == "" {
			return "/docker-compose.yaml"
		}
		return absolutePath(apiwrite.String(value))
	})
	mutate("custom_nginx_configuration", func(_ *apiwrite.Record, value any) any {
		if value == nil {
			return nil
		}
		return base64.StdEncoding.EncodeToString([]byte(apiwrite.String(value)))
	})
	mutate("custom_network_aliases", func(_ *apiwrite.Record, value any) any { return networkAliases(value) })
	mutate("ip_allowlist", func(_ *apiwrite.Record, value any) any {
		if entries := compose.AllowlistEntries(apiwrite.String(value)); len(entries) > 0 {
			return strings.Join(entries, ",")
		}
		return nil
	})
	mutate("watch_paths", func(_ *apiwrite.Record, value any) any { return watchPaths(value) })

	apiwrite.RegisterAccessor("application", "custom_nginx_configuration", func(_ *apiwrite.Unit, _ *apiwrite.Record, value any) (any, error) {
		return decodedNginx(value), nil
	})
	apiwrite.RegisterAccessor("application", "custom_network_aliases", func(_ *apiwrite.Unit, _ *apiwrite.Record, value any) (any, error) {
		return shownAliases(value), nil
	})
	apiwrite.RegisterAccessor("application", "status", shownStatus)

	apiwrite.RegisterHook("application", "creating", func(_ *apiwrite.Unit, app *apiwrite.Record) error {
		for _, provider := range []string{"github", "gitlab", "bitbucket", "gitea"} {
			field := "manual_webhook_secret_" + provider
			if app.Get(field) != nil {
				continue
			}
			if err := app.Set(field, str.Random(40)); err != nil {
				return err
			}
		}
		if apiwrite.Blank(app.Get("sticky_session_cookie_name")) {
			if err := app.Set("sticky_session_cookie_name", generateStickySessionCookieName()); err != nil {
				return err
			}
		}
		return app.Set("compose_parsing_version", "5")
	})
	apiwrite.RegisterHook("application", "saving", applicationSaving)
	apiwrite.RegisterHook("application", "updated", func(u *apiwrite.Unit, app *apiwrite.Record) error {
		if !slices.ContainsFunc([]string{"git_repository", "source_id", "source_type"}, func(field string) bool { return slices.Contains(app.Changed, field) }) {
			return nil
		}
		_, err := u.Tx.ExecContext(u.Ctx, "UPDATE application_previews SET is_same_repository=false,updated_at=$2 WHERE application_id=$1 AND deleted_at IS NULL",
			app.ID(), u.Now().Format(time.DateTime))
		return err
	})
	apiwrite.RegisterHook("application", "created", func(u *apiwrite.Unit, app *apiwrite.Record) error {
		if _, err := models.Create[models.ApplicationSetting](u.Ctx, apiwrite.M("application_id", app.ID(), "use_build_secrets", true)); err != nil {
			return err
		}
		if app.Raw("build_pack") != "nixpacks" {
			return nil
		}
		_, err := models.Create[models.EnvironmentVariable](u.Ctx, apiwrite.M("key", "NIXPACKS_NODE_VERSION", "value", "22", "is_multiline", false, "is_literal", false,
			"is_buildtime", true, "is_runtime", false, "is_preview", false, "resourceable_type", app.Model.Class, "resourceable_id", app.ID()))
		return err
	})
	apiwrite.RegisterHook("application", "deleting", func(u *apiwrite.Unit, app *apiwrite.Record) error {
		// The global scope of the model adds these counts, and the audit event lists them.
		for _, relation := range []string{"servers", "networks"} {
			var count int64
			if err := u.Tx.QueryRowContext(u.Ctx, additionalCount[relation], app.ID()).Scan(&count); err != nil {
				return err
			}
			app.SetComputed("additional_"+relation+"_count", count)
		}
		return u.DeleteScansAndSecretLinks(app)
	})
	apiwrite.RegisterHook("application", "deleted", func(u *apiwrite.Unit, app *apiwrite.Record) error {
		if err := u.DeleteStarsAndLinks(app); err != nil {
			return err
		}
		return u.ReleaseManagedDNS(app)
	})
}

var additionalCount = map[string]string{
	"servers":  "SELECT count(*) FROM additional_destinations a JOIN servers s ON s.id=a.server_id WHERE a.application_id=$1 AND s.deleted_at IS NULL",
	"networks": "SELECT count(*) FROM additional_destinations a JOIN standalone_dockers d ON d.id=a.standalone_docker_id WHERE a.application_id=$1",
}

func applicationSaving(u *apiwrite.Unit, app *apiwrite.Record) error {
	dirty := func(field string) bool { return slices.Contains(app.Dirty(), field) }
	// An empty name, or the old `lb` default when sticky sessions turn on, gets a random name.
	if app.Has("sticky_session_cookie_name") && (apiwrite.Blank(app.Get("sticky_session_cookie_name")) ||
		app.Text("sticky_session_cookie_name") == "lb" && !dirty("sticky_session_cookie_name") &&
			apiwrite.Bool(app.Get("is_sticky_session_enabled")) && dirty("is_sticky_session_enabled")) {
		if err := app.Set("sticky_session_cookie_name", generateStickySessionCookieName()); err != nil {
			return err
		}
	}
	if dirty("docker_compose_raw") {
		if err := authorizeReferences(u, app); err != nil {
			return err
		}
	}
	if app.Exists && (dirty("environment_id") || dirty("destination_id") || dirty("destination_type")) && !dirty("docker_compose") {
		if err := app.Set("docker_compose", nil); err != nil {
			return err
		}
	}
	if dirty("fqdn") {
		if err := normalizeApplicationDomains(app); err != nil {
			return err
		}
	}
	for _, field := range []string{"install_command", "build_command", "start_command", "base_directory", "git_repository", "git_branch", "git_commit_sha"} {
		if !dirty(field) {
			continue
		}
		// PHP sets the trimmed text as an object, so an empty text that replaces null is a change. The base directory has a mutator.
		set := app.SetObject
		if field == "base_directory" {
			set = func(field, value string) error { return app.Set(field, value) }
		}
		if err := set(field, phpvalue.StrTrim(apiwrite.String(app.Raw(field)))); err != nil {
			return err
		}
	}
	if dirty("publish_directory") {
		// PHP passes the trimmed text as an object, which is never empty for the mutator: a cleared directory becomes "/".
		app.SetRaw("publish_directory", "/"+strings.TrimLeft(phpvalue.StrTrim(apiwrite.String(app.Raw("publish_directory"))), "/"))
	}
	if dirty("status") {
		if err := app.Set("last_online_at", u.Now()); err != nil {
			return err
		}
	}
	if dirty("custom_nginx_configuration") && app.Raw("custom_nginx_configuration") == "" {
		if err := app.Set("custom_nginx_configuration", nil); err != nil {
			return err
		}
	}
	if !dirty("build_pack") {
		return nil
	}
	clearFields := func(fields ...string) error {
		for _, field := range fields {
			if err := app.Set(field, nil); err != nil {
				return err
			}
		}
		return nil
	}
	switch app.Original("build_pack") {
	case "dockercompose":
		if err := clearFields("docker_compose_domains", "docker_compose_raw", "docker_compose"); err != nil {
			return err
		}
		_, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM environment_variables WHERE resourceable_type=$1 AND resourceable_id=$2
 AND (key LIKE 'SERVICE_FQDN_%' OR key LIKE 'SERVICE_URL_%')`, app.Model.Class, app.ID())
		return err
	case "dockerfile":
		if err := clearFields("dockerfile", "dockerfile_location", "dockerfile_target_build"); err != nil {
			return err
		}
		return app.Set("custom_healthcheck_found", false)
	}
	return nil
}

// generateStickySessionCookieName is Application::generateStickySessionCookieName().
func generateStickySessionCookieName() string { return "lb_" + strings.ToLower(str.Random(10)) }

func decodedNginx(value any) any {
	if value == nil {
		return nil
	}
	decoded, _ := base64.StdEncoding.DecodeString(apiwrite.String(value))
	return string(decoded)
}

// shownAliases is the getter of Application::customNetworkAliases().
func shownAliases(value any) any {
	list, err := apiwrite.Decode([]byte(apiwrite.String(value)))
	items, ok := list.([]any)
	if err != nil || !ok {
		return value
	}
	names := make([]string, len(items))
	for i, item := range items {
		names[i] = apiwrite.String(item)
	}
	return strings.Join(names, ",")
}

func normalizeApplicationDomains(app *apiwrite.Record) error {
	if app.Raw("fqdn") == "" {
		if err := app.Set("fqdn", nil); err != nil {
			return err
		}
	}
	domains := textPointer(app.Raw("fqdn"))
	if app.Raw("build_pack") != "dockercompose" || domains != nil {
		stored, _ := php.DecodeJSON(apiwrite.String(app.Raw("domain_port_overrides"))).(*php.Array)
		var overrides *php.Array
		domains, overrides = compose.NormalizeDomainPorts(domains, stored)
		if err := app.Set("fqdn", phpvalue.Nullable(domains)); err != nil {
			return err
		}
		var value any
		if overrides != nil {
			value, _ = apiwrite.Decode([]byte(php.EncodeJSON(overrides)))
		}
		if err := app.Set("domain_port_overrides", value); err != nil {
			return err
		}
	}
	return app.KeepNoindexDomains()
}

func textPointer(value any) *string {
	if value == nil {
		return nil
	}
	text := apiwrite.String(value)
	return &text
}

func absolutePath(path string) string {
	if path != "/" {
		path = strings.TrimSuffix(path, "/")
	}
	return "/" + strings.TrimLeft(path, "/")
}

// applicationStatus is the setter of Application::status(): "running (healthy)"
// and "running:healthy" give "running:healthy".
func applicationStatus(value string) string {
	status, health, found := strings.Cut(value, "(")
	if found {
		health, _, _ = strings.Cut(health, ")")
	} else if status, health, found = strings.Cut(value, ":"); !found {
		return value + ":unhealthy"
	}
	return phpvalue.StrTrim(status) + ":" + phpvalue.StrTrim(health)
}

func shownStatus(u *apiwrite.Unit, app *apiwrite.Record, value any) (any, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT d.status FROM additional_destinations d JOIN servers s ON s.id=d.server_id
 WHERE d.application_id=$1 AND s.deleted_at IS NULL ORDER BY d.id`, app.ID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stored := apiwrite.String(value)
	status, health, separated := strings.Cut(stored, ":")
	if !separated {
		health = stored
	}
	shownState, shownHealth, additional := status, health, false
	for rows.Next() {
		var other string
		if err := rows.Scan(&other); err != nil {
			return nil, err
		}
		additional = true
		state, check, hasHealth := strings.Cut(other, ":")
		if state != status {
			shownState = "degraded"
		}
		if hasHealth && check != health {
			shownHealth = "unhealthy"
		}
	}
	if !additional {
		return applicationStatus(stored), rows.Err()
	}
	return shownState + ":" + shownHealth, rows.Err()
}

func networkAliases(value any) any {
	if value == nil || value == "" {
		return nil
	}
	if text, ok := value.(string); ok {
		if decoded, err := apiwrite.Decode([]byte(text)); err == nil {
			value = decoded
		}
	}
	if text, ok := value.(string); ok {
		list := []any{}
		for item := range strings.SplitSeq(text, ",") {
			list = append(list, item)
		}
		value = list
	}
	items, ok := value.([]any)
	if object, isObject := value.(*apiwrite.Map); isObject {
		for _, key := range object.Keys() {
			items = append(items, object.Get(key))
		}
	} else if !ok {
		items = []any{value}
	}
	aliases := []any{}
	for _, item := range items {
		alias, _ := item.(string)
		alias = strings.ReplaceAll(phpvalue.Trim(alias), " ", "-")
		if apiwrite.Bool(alias) && !slices.Contains(aliases, any(alias)) {
			aliases = append(aliases, alias)
		}
	}
	if len(aliases) == 0 {
		return nil
	}
	raw, err := apiwrite.Encode(aliases)
	if err != nil {
		return nil
	}
	return string(raw)
}

func authorizeReferences(u *apiwrite.Unit, app *apiwrite.Record) error {
	raw := app.Text("docker_compose_raw")
	if raw == "" || u.Principal() == nil {
		return nil
	}
	owner, err := envvars.OwnerOf(u, app)
	if err != nil {
		return err
	}
	return owner.AuthorizeComposeReferences(apiwrite.String(app.Original("docker_compose_raw")), raw, envvars.AllowWithoutUser)
}

func watchPaths(value any) any {
	if !apiwrite.Bool(value) {
		return nil
	}
	var paths []string
	for path := range strings.SplitSeq(apiwrite.String(value), "\n") {
		path = phpvalue.Trim(path)
		if rest, negated := strings.CutPrefix(path, "!"); negated {
			path = "!" + strings.TrimLeft(phpvalue.Trim(rest), "/")
		} else {
			path = strings.TrimLeft(path, "/")
		}
		if path != "" {
			paths = append(paths, path)
		}
	}
	return phpvalue.Trim(strings.Join(paths, "\n"))
}
