// Package variables has the pages and form actions for the data of a resource: environment variables, storages, backups,
// imports and the file browser.
package variables

import (
	_ "embed"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"

	"app/handlers/web/resourcepage"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/envvars"
	"app/internal/inertia"
	"app/internal/webresource"
)

// EnvironmentVariableAnalyzer::getProblematicVariablesForFrontend() as JSON.
//
//go:embed problematic_variables.json
var problematicVariables json.RawMessage

// EnvironmentVariables is EnvironmentVariablesSection.
var EnvironmentVariables = webresource.Section{
	Routes:    []string{"project.application.environment-variables", "project.database.environment-variables", "project.service.environment-variables"},
	Component: "EnvironmentVariables",
	Props:     envProps,
}

func envProps(p *webresource.Page) (inertia.Props, error) {
	t, err := openEnvTable(p)
	if err != nil {
		return nil, err
	}
	manage, err := p.Can("manageEnvironment")
	if err != nil {
		return nil, err
	}
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	segments, err := t.segments()
	if err != nil {
		return nil, err
	}
	total := 0
	for _, segment := range segments {
		total += segment.count
	}
	last := max(1, (total+t.perPage-1)/t.perPage)
	page := min(t.page, last)
	rows, err := t.rows(segments, page)
	if err != nil {
		return nil, err
	}
	list, err := t.rowProps(rows, manage)
	if err != nil {
		return nil, err
	}
	from := 0
	if total > 0 {
		from = (page-1)*t.perPage + 1
	}
	view, devView := "normal", any(nil)
	if manage && p.R.URL.Query().Get("env_view") == "dev" {
		view = "dev"
		if devView, err = t.devView(); err != nil {
			return nil, err
		}
	}
	settingsOwner := p.Record
	if t.settings != nil {
		settingsOwner = t.settings
	}
	autocomplete, err := envAutocomplete(p)
	if err != nil {
		return nil, err
	}
	secretManager, err := secretManagerProps(p)
	if err != nil {
		return nil, err
	}
	redacts := settingsOwner.Raw("redact_all_env_values_in_logs")
	return inertia.P(
		"canManage", manage,
		"canUpdate", update,
		"isApplication", p.Type == "application",
		"isDockerCompose", p.Type == "application" && p.Record.Text("build_pack") == "dockercompose",
		"showPreview", t.showPreview(),
		"canLeavePreviewValueEmpty", t.leavesPreviewEmpty(),
		"settings", inertia.P(
			"isEnvSortingEnabled", t.sorted(),
			"useBuildSecrets", t.setting("use_build_secrets"),
			"includeCoolifyDefaultVariables", settingsOwner.Raw("include_coolify_default_variables") == nil || apiwrite.Bool(settingsOwner.Raw("include_coolify_default_variables")),
			"hasLogRedactionSetting", true,
			"redactAllEnvValuesInLogs", redacts == nil || apiwrite.Bool(redacts),
		),
		"view", view,
		"devView", devView,
		"table", inertia.P(
			"search", t.search, "variableFilters", t.filters, "serviceFilters", t.services, "environmentFilter", t.scope, "tableSort", t.sort,
			"serviceFilterOptions", t.serviceOptions(), "total", total, "currentPage", page, "lastPage", last, "perPage", t.perPage,
			"from", from, "to", min(page*t.perPage, total), "rows", list,
		),
		"autocomplete", autocomplete,
		"problematicVariables", problematicVariables,
		"secretManager", secretManager,
		"urls", resourcepage.Links(p, "environment-variables.", nil, "settings", "add", "bulk", "availability"),
	), nil
}

func (t *envTable) devView() (inertia.Props, error) {
	text, err := t.devText(false)
	if err != nil {
		return nil, err
	}
	preview := any(nil)
	if t.showPreview() {
		if preview, err = t.devText(true); err != nil {
			return nil, err
		}
	}
	return inertia.P("variables", text, "variablesPreview", preview), nil
}

func (t *envTable) rowProps(rows []envRow, manage bool) ([]inertia.Props, error) {
	list, containers := []inertia.Props{}, containerNames(t.Page)
	reason, err := t.ManagedReason()
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		scope := "production"
		if row.preview {
			scope = "preview"
		}
		if row.variable == nil {
			list = append(list, inertia.P("kind", "hardcoded", "scope", scope, "env", t.hardcodedProps(row, scope)))
			continue
		}
		env, err := t.managedProps(row.variable, containers, manage, reason != "")
		if err != nil {
			return nil, err
		}
		list = append(list, inertia.P("kind", "managed", "scope", scope, "env", env))
	}
	return list, nil
}

func names(value any) []string {
	list, _ := value.([]any)
	out := []string{}
	for _, item := range list {
		out = append(out, apiwrite.String(item))
	}
	return out
}

func (t *envTable) managedProps(variable *apiwrite.Record, containers []string, manage, managed bool) (inertia.Props, error) {
	key := variable.Text("key")
	form := configForm(variable)
	info, err := t.composeInfo(key)
	if err != nil {
		return nil, err
	}
	same, err := t.sameAsProduction(variable)
	if err != nil {
		return nil, err
	}
	required, err := t.reallyRequired(variable)
	if err != nil {
		return nil, err
	}
	missing := false
	if form == "required" {
		value, err := envvars.Value(t.Unit, variable)
		if err != nil {
			return nil, err
		}
		missing = value == nil || apiwrite.Blank(*value)
	}
	magic, picker := hasPrefix(key, magicKeys), any(nil)
	if !magic && len(containers) > 0 {
		saved := names(variable.Get("compose_services"))
		stale := slices.DeleteFunc(slices.Clone(saved), func(name string) bool { return slices.Contains(containers, name) })
		picker = inertia.P("names", containers, "saved", saved, "stale", stale)
	}
	id := []string{"environment_variable", strconv.FormatInt(variable.ID(), 10)}
	var urls inertia.Props
	for _, action := range []string{"values", "copy", "update", "lock", "delete"} {
		urls = append(urls, inertia.Prop{Name: action, Value: t.Link("environment-variables."+action, id...)})
	}
	urls = append(urls, inertia.Prop{Name: "useComposeDefault", Value: t.Link("environment-variables.compose-default", id...)})
	flag := func(field string) bool { return apiwrite.Bool(variable.Raw(field)) }
	return inertia.P(
		"id", variable.ID(), "key", key, "comment", variable.Get("comment"),
		"isPreview", flag("is_preview"), "isMultiline", flag("is_multiline"), "isLiteral", flag("is_literal"),
		"isRuntime", resourcepage.OrDefault(variable.Raw("is_runtime"), true), "isBuildtime", resourcepage.OrDefault(variable.Raw("is_buildtime"), true),
		"isRequired", flag("is_required"), "isReallyRequired", required, "isLocked", flag("is_shown_once"), "isMagic", magic,
		"isRedisCredential", isRedisCredential(t.Record, key), "isValueHidden", !t.canView,
		"canUpdate", manage && (!managed || form == "required"), "canDelete", manage && !managed, "canManageEnvironment", manage,
		"composeInfo", composeInfoProps(info), "sameAsProduction", same, "configForm", form, "configValueMissing", missing,
		"containers", picker, "connectLink", nil, "urls", urls,
	), nil
}

func isRedisCredential(resource *apiwrite.Record, key string) bool {
	return resource.Model.Type == "standalone_redis" && (key == "REDIS_PASSWORD" || key == "REDIS_USERNAME")
}

// configForm is $variable->config_meta['form'].
func configForm(variable *apiwrite.Record) any {
	meta, _ := variable.Get("config_meta").(*apiwrite.Map)
	if meta == nil {
		return nil
	}
	return meta.Get("form")
}

func composeInfoProps(info *compose.VariableInfo) any {
	if info == nil {
		return nil
	}
	return inertia.P("services", info.Services, "default", info.Default, "operator", info.Operator, "required", info.Required)
}

func (t *envTable) hardcodedProps(row envRow, scope string) inertia.Props {
	a := row.hardcoded
	value, _ := a.Value.(string)
	references := append([]string{}, compose.References(value)...)
	kind, comment, preview := "literal", any(nil), "0"
	if len(references) > 0 {
		kind = "derived"
	}
	if a.Comment != "" {
		comment = a.Comment
	}
	if scope == "preview" {
		preview = "1"
	}
	query := "?key=" + url.QueryEscape(a.Key) + "&service=" + url.QueryEscape(a.Service) + "&preview=" + preview
	return inertia.P(
		"id", "hardcoded-"+scope+"-"+a.Key+"-"+a.Service+"-"+strconv.Itoa(row.index), "key", a.Key, "value", a.Value, "isValueHidden", !t.canView,
		"comment", comment, "serviceName", a.Service, "composeType", kind, "references", references,
		"copyUrl", t.Link("environment-variables.hardcoded-copy")+query,
	)
}

// envAutocomplete has the names of the shared variables that the user can see.
func envAutocomplete(p *webresource.Page) (inertia.Props, error) {
	owner, err := envvars.OwnerOf(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	keys := func(kind string, id any, visible bool) ([]string, error) {
		out := []string{}
		if !visible {
			return out, nil
		}
		list, err := p.Unit.List("shared_environment_variable", "id", kind+"_id=$1 AND type=$2", id, kind)
		for _, variable := range list {
			out = append(out, variable.Text("key"))
		}
		return out, err
	}
	team, err := keys("team", p.TeamID, p.Access.Allows("read", "", "", ""))
	if err != nil {
		return nil, err
	}
	project, err := keys("project", p.Project.ID, p.Access.Allows("read", p.Project.UUID, "", ""))
	if err != nil {
		return nil, err
	}
	environment, err := keys("environment", p.Environment.ID, p.Access.Allows("read", p.Project.UUID, p.Environment.UUID, ""))
	if err != nil {
		return nil, err
	}
	// $resource->destination->server, also for a service.
	var destination *int64
	server, serverURL := []string{}, p.Path("shared-variables.server.index")
	if destination, err = resourcepage.DestinationServer(p); err != nil {
		return nil, err
	}
	if destination != nil {
		if server, err = keys("server", *destination, p.Access.Allows("read", "", "", "")); err != nil {
			return nil, err
		}
		var uuid string
		if err := p.Unit.Tx.QueryRowContext(p.Unit.Ctx, "SELECT uuid FROM servers WHERE id=$1", *destination).Scan(&uuid); err != nil {
			return nil, err
		}
		serverURL = p.Path("shared-variables.server.show", "server_uuid", uuid)
	}
	vault, err := p.Unit.Exists("secret_manager_links WHERE resourceable_type=$1 AND resourceable_id=$2 AND name='default'", owner.Model.Class, owner.ID())
	if err != nil {
		return nil, err
	}
	vaultURL := any(nil)
	if vault {
		vaultURL = p.Link("environment-variables.vault-keys")
	}
	return inertia.P(
		"availableVars", inertia.P("team", team, "project", project, "environment", environment, "server", server),
		"hasVaultSource", vault, "vaultKeysUrl", vaultURL,
		"scopeUrls", inertia.P(
			"team", p.Path("shared-variables.team.index"), "project", p.Path("shared-variables.project.index"),
			"environment", p.Path("shared-variables.environment.show", "project_uuid", p.Project.UUID, "environment_uuid", p.Environment.UUID),
			"server", serverURL, "default", p.Path("shared-variables.index"),
		),
	), nil
}
