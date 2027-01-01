package clusterapps

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/envvars"
	"app/internal/inertia"
	"app/internal/nodepreview"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/workload"
	"app/models"
)

//go:embed problematic_variables.json
var problematicVariables json.RawMessage

var (
	envFilters  = []string{"managed", "user", "buildtime", "runtime", "multiline", "literal"}
	envScopes   = []string{"all", "production", "preview"}
	envSorts    = []string{"default", "name_asc", "name_desc"}
	magicPrefix = []string{"SERVICE_FQDN", "SERVICE_URL", "SERVICE_NAME"}
	protected   = []string{"SERVICE_FQDN_", "SERVICE_URL_", "SERVICE_NAME_"}
)

func hasPrefix(text string, prefixes []string) bool {
	return slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(text, prefix) })
}

func queryList(values url.Values, name string) []string {
	list := slices.Clone(values[name+"[]"])
	keys := []string{}
	for key := range values {
		if strings.HasPrefix(key, name+"[") && key != name+"[]" && strings.HasSuffix(key, "]") {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		list = append(list, values.Get(key))
	}
	if text := values.Get(name); text != "" && len(list) == 0 {
		list = []string{text}
	}
	return list
}

func only(allowed, given []string) []string {
	list := []string{}
	for _, value := range allowed {
		if slices.Contains(given, value) {
			list = append(list, value)
		}
	}
	return list
}

func queryInt(values url.Values, name string, fallback int) int {
	if !values.Has(name) {
		return fallback
	}
	return int(apiwrite.Int(phpvalue.StrTrim(values.Get(name))))
}

type envTable struct {
	search, scope, sort string
	filters             []string
	services            []string
	page, perPage       int
	variables, previews []*models.EnvironmentVariable
	canView             bool
	owner               *envvars.Owner
}

func (p *page) envTable(prefix string) (*envTable, error) {
	values := p.query
	t := &envTable{
		search: phpvalue.StrTrim(values.Get(prefix + "search")), scope: values.Get(prefix + "scope"), sort: values.Get(prefix + "sort"),
		filters: only(envFilters, queryList(values, prefix+"filters")),
		page:    max(1, queryInt(values, prefix+"page", 1)), perPage: max(1, min(100, queryInt(values, prefix+"per_page", 10))),
	}
	if slices.Contains(t.filters, "managed") {
		t.filters = slices.DeleteFunc(t.filters, func(filter string) bool { return filter == "user" })
	}
	if !slices.Contains(envScopes, t.scope) {
		t.scope = "all"
	}
	if !slices.Contains(envSorts, t.sort) {
		t.sort = "default"
	}
	var err error
	if t.owner, err = workload.Variables(p.unit, p.workload); err != nil {
		return nil, err
	}
	if t.variables, err = t.owner.List(false); err != nil {
		return nil, err
	}
	if nodepreview.CanHavePreviews(p.workload) {
		if t.previews, err = t.owner.List(true); err != nil {
			return nil, err
		}
	}
	if t.canView, err = p.may(clusternode.ReadSensitive); err != nil {
		return nil, err
	}
	return t, nil
}

func (t *envTable) reallyRequired(variable *models.EnvironmentVariable) (bool, error) {
	if !variable.IsRequired {
		return false, nil
	}
	value, err := t.owner.RealValue(variable, envvars.Everything)
	return value == nil || *value == "", err
}

// rows are the variables of the table: production before preview.
func (t *envTable) rows() ([]*models.EnvironmentVariable, error) {
	list := []*models.EnvironmentVariable{}
	if t.scope != "preview" {
		rows, err := t.sorted(t.variables)
		if err != nil {
			return nil, err
		}
		list = append(list, rows...)
	}
	if t.scope != "production" {
		rows, err := t.sorted(t.previews)
		if err != nil {
			return nil, err
		}
		list = append(list, rows...)
	}
	return list, nil
}

func (t *envTable) sorted(variables []*models.EnvironmentVariable) ([]*models.EnvironmentVariable, error) {
	all := slices.Clone(variables)
	magic := map[int64]bool{}
	missing := map[int64]bool{}
	for _, variable := range all {
		magic[variable.ID] = hasPrefix(variable.Key, magicPrefix)
		really, err := t.reallyRequired(variable)
		if err != nil {
			return nil, err
		}
		missing[variable.ID] = really
	}
	filtered := all[:0]
	for _, variable := range all {
		if t.search != "" && !strings.Contains(strings.ToLower(variable.Key), strings.ToLower(t.search)) {
			continue
		}
		if slices.Contains(t.filters, "managed") && !magic[variable.ID] {
			continue
		}
		if slices.Contains(t.filters, "user") && magic[variable.ID] {
			continue
		}
		if slices.Contains(t.filters, "buildtime") && !variable.IsBuildtime || slices.Contains(t.filters, "runtime") && !variable.IsRuntime ||
			slices.Contains(t.filters, "multiline") && !variable.IsMultiline || slices.Contains(t.filters, "literal") && !variable.IsLiteral {
			continue
		}
		filtered = append(filtered, variable)
	}
	slices.SortStableFunc(filtered, func(a, b *models.EnvironmentVariable) int {
		if missing[a.ID] != missing[b.ID] {
			if missing[a.ID] {
				return -1
			}
			return 1
		}
		if magic[a.ID] != magic[b.ID] {
			if magic[a.ID] {
				return -1
			}
			return 1
		}
		switch {
		case t.sort == "name_desc":
			return strings.Compare(b.Key, a.Key)
		case t.sort == "name_asc":
			return strings.Compare(a.Key, b.Key)
		}
		orderA, orderB := int64(1<<62), int64(1<<62)
		if a.Order != nil {
			orderA = *a.Order
		}
		if b.Order != nil {
			orderB = *b.Order
		}
		if orderA != orderB {
			if orderA < orderB {
				return -1
			}
			return 1
		}
		return int(a.ID - b.ID)
	})
	return filtered, nil
}

func envConfigForm(variable *models.EnvironmentVariable) any {
	if variable.ConfigMeta == nil {
		return nil
	}
	meta, _ := variable.ConfigMeta.Decode().(*apiwrite.Map)
	if meta == nil {
		return nil
	}
	return meta.Get("form")
}

func (p *page) envRow(t *envTable, variable *models.EnvironmentVariable, canManage bool) (inertia.Props, error) {
	required, err := t.reallyRequired(variable)
	if err != nil {
		return nil, err
	}
	base := []string{"project_uuid", p.project.UUID, "environment_uuid", p.environment.UUID, "workload_uuid", p.workload.UUID,
		"environment_variable", strconv.FormatInt(variable.ID, 10)}
	link := func(action string) string {
		return p.Path("project.cluster-application.environment-variables."+action, base...)
	}
	urls := inertia.P("values", link("values"), "copy", link("copy"), "update", link("update"), "lock", link("lock"),
		"delete", link("delete"), "useComposeDefault", link("compose-default"))
	isMagic := hasPrefix(variable.Key, magicPrefix)
	configForm := envConfigForm(variable)
	missing := false
	if configForm == "required" {
		value, err := envvars.Value(p.unit, variable)
		if err != nil {
			return nil, err
		}
		missing = value == nil || phpvalue.Trim(*value) == ""
	}
	var fileSecret any
	if !isMagic {
		uid, gid := "", ""
		if variable.SecretFileUID != nil {
			uid = strconv.FormatInt(*variable.SecretFileUID, 10)
		}
		if variable.SecretFileGID != nil {
			gid = strconv.FormatInt(*variable.SecretFileGID, 10)
		}
		mode := ""
		if variable.SecretFileMode != nil {
			mode = *variable.SecretFileMode
		}
		fileSecret = inertia.P("enabled", variable.IsFileSecret, "uid", uid, "gid", gid, "mode", mode)
	}
	return inertia.P(
		"id", variable.ID, "key", variable.Key, "comment", variable.Comment,
		"isPreview", variable.IsPreview, "isMultiline", variable.IsMultiline, "isLiteral", variable.IsLiteral,
		"isRuntime", variable.IsRuntime, "isBuildtime", variable.IsBuildtime,
		"isRequired", variable.IsRequired, "isReallyRequired", required, "isLocked", variable.IsShownOnce, "isMagic", isMagic,
		"isRedisCredential", false, "isValueHidden", !t.canView,
		"canUpdate", canManage, "canDelete", canManage, "canManageEnvironment", canManage,
		"composeInfo", nil, "sameAsProduction", false, "configForm", configForm, "configValueMissing", missing,
		"containers", nil, "fileSecret", fileSecret, "connectLink", nil, "urls", urls,
	), nil
}

func (p *page) envAutocomplete() (inertia.Props, error) {
	keys := func(kind string, id int64, visible bool) ([]string, error) {
		if !visible {
			return []string{}, nil
		}
		vars, err := models.List[models.SharedEnvironmentVariable](p.unit.Ctx, "id", "type=$2 AND "+kind+"_id=$1", id, kind)
		if err != nil {
			return nil, err
		}
		out := []string{}
		for _, variable := range vars {
			out = append(out, variable.Key)
		}
		return out, nil
	}
	team, err := keys("team", p.workload.TeamID, p.access.Allows("read", "", "", ""))
	if err != nil {
		return nil, err
	}
	project, err := keys("project", p.project.ID, p.access.Allows("read", p.project.UUID, "", ""))
	if err != nil {
		return nil, err
	}
	environment, err := keys("environment", p.environment.ID, p.access.Allows("read", p.project.UUID, p.environment.UUID, ""))
	if err != nil {
		return nil, err
	}
	scopeProject, scopeEnvironment := p.project.UUID, p.environment.UUID
	environmentURL := p.Path("shared-variables.environment.show", "project_uuid", scopeProject, "environment_uuid", scopeEnvironment)
	return inertia.P("availableVars", inertia.P("team", team, "project", project, "environment", environment, "server", []string{}),
		"hasVaultSource", false, "vaultKeysUrl", nil,
		"scopeUrls", inertia.P("team", p.Path("shared-variables.team.index"), "project", p.Path("shared-variables.project.index"),
			"environment", environmentURL, "server", p.Path("shared-variables.server.index"), "default", p.Path("shared-variables.index"))), nil
}

func (p *page) envDevText(t *envTable, variables []*models.EnvironmentVariable) (string, error) {
	list := slices.Clone(variables)
	slices.SortStableFunc(list, func(a, b *models.EnvironmentVariable) int {
		missing := func(v *models.EnvironmentVariable) int {
			if v.IsRequired && v.Value == nil {
				return 0
			}
			return 1
		}
		if diff := missing(a) - missing(b); diff != 0 {
			return diff
		}
		if p.workload.IsEnvSortingEnabled {
			return strings.Compare(a.Key, b.Key)
		}
		order := func(v *models.EnvironmentVariable) int64 {
			if v.Order == nil {
				return 1 << 40
			}
			return *v.Order
		}
		if order(a) < order(b) {
			return -1
		}
		if order(a) > order(b) {
			return 1
		}
		return int(a.ID - b.ID)
	})
	lines := []string{}
	for _, variable := range list {
		if hasPrefix(variable.Key, protected) {
			continue
		}
		line, err := envvars.DevViewLine(p.unit, variable, t.canView, false)
		if err != nil {
			return "", err
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), nil
}

func (p *page) environmentVariables() (inertia.Props, error) {
	if nodepreview.IsPreview(p.workload) { // Its application has the settings of these variables.
		variables, err := models.List[models.EnvironmentVariable](p.unit.Ctx, "key", "resourceable_type=$1 AND resourceable_id=$2", class, p.workload.ID)
		if err != nil {
			return nil, err
		}
		list := []inertia.Props{}
		for _, variable := range variables {
			list = append(list, inertia.P("key", variable.Key, "isBuildtime", variable.IsBuildtime, "isRuntime", variable.IsRuntime))
		}
		return inertia.P("kind", "preview", "variables", list), nil
	}
	panel, err := p.envPanel("env_")
	return inertia.P("kind", "workload", "panel", panel), err
}

// envPanel reads its filters from the query fields that start with prefix. The page of a stack has a panel for each service.
func (p *page) envPanel(prefix string) (inertia.Props, error) {
	canManage, err := p.may(clusternode.Write)
	if err != nil {
		return nil, err
	}
	t, err := p.envTable(prefix)
	if err != nil {
		return nil, err
	}
	rows, err := t.rows()
	if err != nil {
		return nil, err
	}
	total := len(rows)
	last := max(1, (total+t.perPage-1)/t.perPage)
	current := min(t.page, last)
	start := (current - 1) * t.perPage
	end := min(start+t.perPage, total)
	pageRows := []inertia.Props{}
	if start < total {
		for _, variable := range rows[start:end] {
			row, err := p.envRow(t, variable, canManage)
			if err != nil {
				return nil, err
			}
			scope := "production"
			if variable.IsPreview {
				scope = "preview"
			}
			pageRows = append(pageRows, inertia.P("kind", "managed", "scope", scope, "env", row))
		}
	}
	from, to := 0, 0
	if total > 0 {
		from = start + 1
		to = end
	}
	withPreviews := nodepreview.CanHavePreviews(p.workload)
	view, devView := "normal", any(nil)
	if canManage && p.query.Get(prefix+"view") == "dev" {
		view = "dev"
		text, err := p.envDevText(t, t.variables)
		if err != nil {
			return nil, err
		}
		var previewText any
		if withPreviews {
			if previewText, err = p.envDevText(t, t.previews); err != nil {
				return nil, err
			}
		}
		devView = inertia.P("variables", text, "variablesPreview", previewText)
	}
	autocomplete, err := p.envAutocomplete()
	if err != nil {
		return nil, err
	}
	link := func(action string) string {
		return p.link("project.cluster-application.environment-variables." + action)
	}
	return inertia.P(
		"canManage", canManage, "canUpdate", canManage, "isApplication", false, "isClusterWorkload", true, "queryPrefix", prefix,
		"isDockerCompose", false, "showPreview", withPreviews, "canLeavePreviewValueEmpty", false,
		"settings", inertia.P("isEnvSortingEnabled", p.workload.IsEnvSortingEnabled, "useBuildSecrets", false,
			"includeCoolifyDefaultVariables", p.workload.IncludeCoolifyDefaultVariables, "hasLogRedactionSetting", true,
			"redactAllEnvValuesInLogs", p.workload.RedactAllEnvValuesInLogs),
		"view", view, "devView", devView,
		"table", inertia.P("search", t.search, "variableFilters", t.filters, "serviceFilters", []string{}, "environmentFilter", t.scope,
			"tableSort", t.sort, "serviceFilterOptions", []string{}, "total", total, "currentPage", current, "lastPage", last,
			"perPage", t.perPage, "from", from, "to", to, "rows", pageRows),
		"autocomplete", autocomplete, "problematicVariables", problematicVariables, "secretManager", nil,
		"urls", inertia.P("settings", link("settings"), "add", link("add"), "bulk", link("bulk"), "availability", link("availability")),
	), nil
}

// envMutation wraps a cluster application environment action that requires manageEnvironment (Write).
func envMutation(fn func(*page, apiwrite.Input) (*webauth.Response, error)) webauth.Handler {
	return opened(func(p *page) (*webauth.Response, error) {
		if nodepreview.IsPreview(p.workload) {
			return nil, webauth.Missing("NodeWorkload")
		}
		if err := p.need(clusternode.Write); err != nil {
			return nil, err
		}
		return fn(p, p.Form())
	})
}

// envCall is a request for one variable of the application.
type envCall struct {
	*page
	owner    *envvars.Owner
	variable *models.EnvironmentVariable
}

func envOnVariable(level string, fn func(*envCall) (*webauth.Response, error)) webauth.Handler {
	return opened(func(p *page) (*webauth.Response, error) {
		if nodepreview.IsPreview(p.workload) {
			return nil, webauth.Missing("NodeWorkload")
		}
		if err := p.need(level); err != nil {
			return nil, err
		}
		id, err := strconv.ParseInt(p.params["environment_variable"], 10, 64)
		if err != nil {
			return nil, webauth.Missing("EnvironmentVariable")
		}
		owner, err := workload.Variables(p.unit, p.workload)
		if err != nil {
			return nil, err
		}
		variable, err := owner.FindID(id)
		if err != nil {
			return nil, err
		}
		if variable == nil {
			return nil, webauth.Missing("EnvironmentVariable")
		}
		return fn(&envCall{p, owner, variable})
	})
}

// SaveEnvSettings is EnvironmentVariableController::settings().
var SaveEnvSettings = envMutation(func(p *page, in apiwrite.Input) (*webauth.Response, error) {
	if errs := in.Validate(nil, apiwrite.F("setting", "required|string|in:is_env_sorting_enabled,use_build_secrets,include_coolify_default_variables,redact_all_env_values_in_logs"),
		apiwrite.F("value", "required|boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	setting := in.Text("setting")
	if setting == "use_build_secrets" {
		return nil, &webauth.Abort{Status: http.StatusUnprocessableEntity}
	}
	if err := models.Update(p.unit.Ctx, p.workload, apiwrite.M(setting, in.Boolean("value", false))); err != nil {
		return nil, err
	}
	if setting == "redact_all_env_values_in_logs" {
		return resources.Success(p.Context, "Log redaction setting updated.")
	}
	return resources.Success(p.Context, "Environment variable settings updated.")
})

func envRefused(p *page, message string, fields ...any) (*webauth.Response, error) {
	return resources.Toasts(p.Context, inertia.P(append([]any{"saved", false}, fields...)...), resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(message)})
}

// AddEnv is EnvironmentVariableController::add().
var AddEnv = envMutation(func(p *page, in apiwrite.Input) (*webauth.Response, error) {
	in.Set("key", phpvalue.StrTrim(in.Text("key")))
	if errs := in.Validate(envKeyMessages(),
		apiwrite.F("key", apiwrite.RulesOf("environmentVariableKeyRules()")...), apiwrite.F("value", "nullable|string"),
		apiwrite.F("is_multiline", "required|boolean"), apiwrite.F("is_literal", "required|boolean"),
		apiwrite.F("is_runtime", "required|boolean"), apiwrite.F("is_buildtime", "required|boolean"),
		apiwrite.F("comment", "nullable|string|max:256"), apiwrite.F("copy_value_to_preview", "nullable|boolean"),
		apiwrite.F("is_preview", "nullable|boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	owner, err := workload.Variables(p.unit, p.workload)
	if err != nil {
		return nil, err
	}
	preview := in.Boolean("is_preview", false) && nodepreview.CanHavePreviews(p.workload)
	variables, err := owner.List(preview)
	if err != nil {
		return nil, err
	}
	var order int64
	for _, variable := range variables {
		if variable.Order != nil {
			order = max(order, *variable.Order)
		}
	}
	attributes := apiwrite.M(
		"key", in.Text("key"), "value", in.Get("value"), "is_multiline", in.Boolean("is_multiline", false), "is_literal", in.Boolean("is_literal", false),
		"is_runtime", in.Boolean("is_runtime", true), "is_buildtime", in.Boolean("is_buildtime", true), "is_preview", preview,
		"is_shown_once", false, "comment", in.Get("comment"), "order", order+1,
	)
	if _, err := owner.Create(attributes); errors.Is(err, envvars.ErrExists) {
		return envRefused(p, "Environment variable already exists.")
	} else if err != nil {
		return nil, err
	}
	return resources.Toasts(p.Context, inertia.P("saved", true), resources.Toast{Type: "success", Title: "Success", Text: "Environment variable added."})
})

func envKeyMessages() apiwrite.Messages {
	return apiwrite.Messages{
		"key.regex": "The key must start with a letter or underscore and may only contain letters, numbers, underscores, and dots.",
		"key.max":   "The key may not be greater than :max characters.",
	}
}

// SaveEnvBulk is EnvironmentVariableController::bulk(). It saves all lines or none.
func SaveEnvBulk(c *webauth.Context) (*webauth.Response, error) {
	response, err := saveEnvBulk(c)
	if _, aborted := errors.AsType[*webauth.Abort](err); aborted {
		return nil, err
	}
	if message, shown := resourcepage.Shown(err); err != nil && shown {
		return resources.Toasts(c, inertia.P("saved", false), resourcepage.Failure(phpvalue.EscapeHTML(message)))
	}
	return response, err
}

var saveEnvBulk = envMutation(func(p *page, in apiwrite.Input) (*webauth.Response, error) {
	if errs := in.Validate(nil, apiwrite.F("variables", "nullable|string"), apiwrite.F("variablesPreview", "nullable|string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	lines, err := envvars.ParseDevView(in.Text("variables"), false)
	if err != nil {
		return envRefused(p, err.Error())
	}
	withPreviews := nodepreview.CanHavePreviews(p.workload)
	var previewLines []envvars.Line
	if withPreviews {
		if previewLines, err = envvars.ParseDevView(in.Text("variablesPreview"), false); err != nil {
			return envRefused(p, "Preview deployments: "+err.Error())
		}
	}
	owner, err := workload.Variables(p.unit, p.workload)
	if err != nil {
		return nil, err
	}
	changed, err := p.syncVariables(owner, lines, false)
	if err != nil {
		return nil, err
	}
	if withPreviews {
		previewsChanged, err := p.syncVariables(owner, previewLines, true)
		if err != nil {
			return nil, err
		}
		changed = changed || previewsChanged
	}
	toasts := []resources.Toast{}
	if changed {
		toasts = append(toasts, resourcepage.Success("Environment variables updated."))
	}
	return resources.Toasts(p.Context, inertia.P("saved", true), toasts...)
})

// syncVariables makes the stored variables equal to the lines of the developer view.
func (p *page) syncVariables(owner *envvars.Owner, lines []envvars.Line, preview bool) (bool, error) {
	stored, err := owner.List(preview)
	if err != nil {
		return false, err
	}
	changed := false
	known := map[string]bool{}
	for _, variable := range stored {
		line := slices.IndexFunc(lines, func(line envvars.Line) bool { return line.Key == variable.Key })
		if line < 0 {
			if !hasPrefix(variable.Key, protected) {
				if err := owner.Delete(variable); err != nil {
					return false, err
				}
				changed = true
			}
			continue
		}
		known[variable.Key] = true
		value, err := envvars.Value(p.unit, variable)
		if err != nil {
			return false, err
		}
		attributes := apiwrite.M("order", line+1)
		// The text has only a placeholder for the other values.
		if _, shown := envvars.DevViewValue(phpvalue.OrEmpty(value)); shown && !variable.IsShownOnce && !variable.IsMultiline && !hasPrefix(variable.Key, magicPrefix) {
			if value == nil || *value != lines[line].Value {
				attributes.Set("value", lines[line].Value)
			}
			if lines[line].Comment != nil {
				attributes.Set("comment", *lines[line].Comment)
			}
			for _, field := range lines[line].Settings.Keys() {
				attributes.Set(field, lines[line].Settings.Get(field))
			}
		}
		record, err := owner.Edit(variable)
		if err != nil {
			return false, err
		}
		if err := record.Fill(attributes); err != nil {
			return false, err
		}
		changed = changed || len(slices.DeleteFunc(record.Dirty(), func(field string) bool { return field == "order" })) > 0
		if err := owner.Save(record); err != nil {
			return false, err
		}
	}
	for i, line := range lines {
		if known[line.Key] || hasPrefix(line.Key, magicPrefix) {
			continue
		}
		known[line.Key], changed = true, true
		attributes := apiwrite.M("key", line.Key, "value", line.Value, "comment", nil, "is_multiline", false, "is_preview", preview, "order", i+1)
		if line.Comment != nil {
			attributes.Set("comment", *line.Comment)
		}
		for _, field := range line.Settings.Keys() {
			attributes.Set(field, line.Settings.Get(field))
		}
		if _, err := owner.Create(attributes); err != nil {
			return false, err
		}
	}
	return changed, nil
}

// SaveEnvAvailability is EnvironmentVariableController::availability().
var SaveEnvAvailability = envMutation(func(p *page, in apiwrite.Input) (*webauth.Response, error) {
	if errs := in.Validate(nil, apiwrite.F("field", "required|string|in:is_buildtime,is_runtime"), apiwrite.F("value", "required|boolean"),
		apiwrite.F("ids", "required|array|max:500"), apiwrite.F("ids.*", "integer")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	field, value := in.Text("field"), in.Boolean("value", false)
	ids := []int64{}
	if list, ok := in.Get("ids").([]any); ok {
		for _, item := range list {
			ids = append(ids, apiwrite.Int(item))
		}
	}
	answer := func(kind, text string, updated int) (*webauth.Response, error) {
		title := strings.ToUpper(kind[:1]) + kind[1:]
		return resources.Toasts(p.Context, inertia.P("updated", updated), resources.Toast{Type: kind, Title: title, Text: text})
	}
	if len(ids) == 0 {
		return answer("error", "Select at least one environment variable first.", 0)
	}
	owner, err := workload.Variables(p.unit, p.workload)
	if err != nil {
		return nil, err
	}
	variables, err := owner.List(false)
	if err != nil {
		return nil, err
	}
	if nodepreview.CanHavePreviews(p.workload) {
		previews, err := owner.List(true)
		if err != nil {
			return nil, err
		}
		variables = append(variables, previews...)
	}
	updated := 0
	for _, variable := range variables {
		if !slices.Contains(ids, variable.ID) {
			continue
		}
		current := variable.IsRuntime
		if field == "is_buildtime" {
			current = variable.IsBuildtime
		}
		if hasPrefix(variable.Key, magicPrefix) || current == value {
			continue
		}
		if err := owner.Update(variable, apiwrite.M(field, value)); err != nil {
			return nil, err
		}
		updated++
	}
	if updated == 0 {
		return answer("info", "The selected environment variables already have this availability.", 0)
	}
	label, noun := "Runtime", "environment variables"
	if field == "is_buildtime" {
		label = "Build time"
	}
	if updated == 1 {
		noun = "environment variable"
	}
	return answer("success", fmt.Sprintf("%s availability updated for %d %s.", label, updated, noun), updated)
})

// EnvValues is EnvironmentVariableController::values().
var EnvValues = envOnVariable(clusternode.Read, func(e *envCall) (*webauth.Response, error) {
	sensitive, err := e.may(clusternode.ReadSensitive)
	if err != nil {
		return nil, err
	}
	shared, err := envvars.IsShared(e.unit, e.variable)
	if err != nil {
		return nil, err
	}
	var value, real *string
	if sensitive && !e.variable.IsShownOnce {
		if value, err = envvars.Value(e.unit, e.variable); err != nil {
			return nil, err
		}
		if shared {
			if real, err = e.owner.RealValue(e.variable, e.owner.ReadableBy(e.unit.Principal())); err != nil {
				return nil, err
			}
		}
	}
	return e.JSON(http.StatusOK, inertia.P("value", value, "realValue", real, "isShared", shared, "legacyEscapingChangesValue", false))
})

// EnvCopy is EnvironmentVariableController::copy().
var EnvCopy = envOnVariable(clusternode.Read, func(e *envCall) (*webauth.Response, error) {
	sensitive, err := e.may(clusternode.ReadSensitive)
	if err != nil {
		return nil, err
	}
	var value *string
	if sensitive && !e.variable.IsShownOnce {
		if value, err = e.owner.ReferencedValue(e.variable); err != nil {
			return nil, err
		}
		if value, err = e.owner.Resolve(value, nil, e.owner.ReadableBy(e.unit.Principal())); err != nil {
			return nil, err
		}
	}
	return e.JSON(http.StatusOK, inertia.P("value", value))
})

// EnvUpdate is EnvironmentVariableController::update().
var EnvUpdate = envOnVariable(clusternode.Write, func(e *envCall) (*webauth.Response, error) {
	p, in, variable := e.page, e.Form(), e.variable
	key := strings.TrimSpace(in.Text("key"))
	if exists, err := envSameKey(p, variable, key); err != nil {
		return nil, err
	} else if exists {
		return envRefused(p, "Environment variable already exists.", "key", variable.Key)
	}
	newLocked := in.Get("newLockedValue")
	stored, err := envvars.Value(p.unit, variable)
	if err != nil {
		return nil, err
	}
	submitted := in.Get("value")
	if variable.IsShownOnce {
		if apiwrite.Filled(newLocked) {
			submitted = newLocked
		} else if stored != nil {
			submitted = *stored
		} else {
			submitted = nil
		}
	}
	if variable.IsRequired && apiwrite.Blank(submitted) {
		if variable.IsShownOnce {
			return envRefused(p, "Required environment variables cannot be empty.")
		}
		return envRefused(p, "Required environment variables cannot be empty.", "value", phpvalue.Plain(stored))
	}
	in.Set("key", key)
	in.Set("is_shown_once", variable.IsShownOnce)
	in.Set("is_required", variable.IsRequired)
	hasFileSecret := in.Has("is_file_secret")
	rules := []apiwrite.FieldRules{
		apiwrite.F("key", apiwrite.RulesOf("environmentVariableKeyRules()")...), apiwrite.F("value", "nullable"),
		apiwrite.F("comment", "nullable|string|max:256"), apiwrite.F("is_multiline", "required|boolean"),
		apiwrite.F("is_literal", "required|boolean"), apiwrite.F("is_shown_once", "required|boolean"),
		apiwrite.F("newLockedValue", "nullable|string"), apiwrite.F("is_runtime", "required|boolean"),
		apiwrite.F("is_buildtime", "required|boolean"), apiwrite.F("is_required", "required|boolean"),
	}
	messages := envKeyMessages()
	if hasFileSecret {
		rules = append(rules,
			apiwrite.F("is_file_secret", "required|boolean"),
			apiwrite.F("secret_file_uid", "nullable|integer|between:0,2147483647"),
			apiwrite.F("secret_file_gid", "nullable|integer|between:0,2147483647"),
			apiwrite.F("secret_file_mode", "nullable", `regex:/^0?[0-7]{3}$/`),
		)
		messages["secret_file_uid.integer"] = "The owner UID must be a number from 0 to 2147483647."
		messages["secret_file_uid.between"] = "The owner UID must be a number from 0 to 2147483647."
		messages["secret_file_gid.integer"] = "The group GID must be a number from 0 to 2147483647."
		messages["secret_file_gid.between"] = "The group GID must be a number from 0 to 2147483647."
		messages["secret_file_mode.regex"] = "The mode must be 3 or 4 octal digits, for example 0400."
	}
	if errs := in.Validate(messages, rules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	attributes := apiwrite.M(
		"is_required", variable.IsRequired, "is_runtime", in.Boolean("is_runtime", false), "is_buildtime", in.Boolean("is_buildtime", false),
		"key", in.Text("key"), "is_multiline", in.Boolean("is_multiline", false), "is_literal", in.Boolean("is_literal", false),
		"comment", in.Get("comment"),
	)
	if !variable.IsShownOnce || apiwrite.Filled(newLocked) {
		attributes.Set("value", submitted)
	}
	if hasFileSecret {
		attributes.Set("is_file_secret", in.Boolean("is_file_secret", false))
		setNumber := func(field string) {
			value := in.Get(field)
			if apiwrite.Filled(value) {
				attributes.Set(field, apiwrite.Int(value))
			} else {
				attributes.Set(field, nil)
			}
		}
		setNumber("secret_file_uid")
		setNumber("secret_file_gid")
		if apiwrite.Filled(in.Get("secret_file_mode")) {
			attributes.Set("secret_file_mode", in.Text("secret_file_mode"))
		} else {
			attributes.Set("secret_file_mode", nil)
		}
	}
	if err := e.owner.Update(variable, attributes); err != nil {
		return nil, err
	}
	return resources.Toasts(p.Context, inertia.P("saved", true), resources.Toast{Type: "success", Title: "Success", Text: "Environment variable updated."})
})

func envSameKey(p *page, variable *models.EnvironmentVariable, key string) (bool, error) {
	return models.Exists[models.EnvironmentVariable](p.unit.Ctx,
		"resourceable_type=$1 AND resourceable_id=$2 AND is_preview=$3 AND key=$4 AND id<>$5",
		`App\Models\NodeWorkload`, p.workload.ID, variable.IsPreview, key, variable.ID)
}

// EnvLock is EnvironmentVariableController::lock().
var EnvLock = envOnVariable(clusternode.Write, func(e *envCall) (*webauth.Response, error) {
	if err := e.owner.Update(e.variable, apiwrite.M("is_shown_once", true)); err != nil {
		return nil, err
	}
	return resources.Toasts(e.Context, nil)
})

// EnvDelete is EnvironmentVariableController::delete().
var EnvDelete = envOnVariable(clusternode.Write, func(e *envCall) (*webauth.Response, error) {
	if err := e.owner.Delete(e.variable); err != nil {
		return nil, err
	}
	return resources.Toasts(e.Context, inertia.P("deleted", true), resourcepage.Success("Environment variable deleted successfully."))
})

// EnvComposeDefault is EnvironmentVariableController::composeDefault(): a cluster application has no Compose file.
var EnvComposeDefault = envOnVariable(clusternode.Write, func(e *envCall) (*webauth.Response, error) {
	return resources.Toasts(e.Context, nil)
})

// EnvHardcodedCopy is EnvironmentVariableController::hardcodedCopy(). A cluster application has no Compose file.
var EnvHardcodedCopy = opened(func(p *page) (*webauth.Response, error) {
	if err := p.need(clusternode.Read); err != nil {
		return nil, err
	}
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("key", "required|string"), apiwrite.F("service", "nullable|string"), apiwrite.F("preview", "nullable|boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	return p.JSON(http.StatusOK, inertia.P("value", nil))
})

// EnvVaultKeys is EnvironmentVariableController::vaultKeys(). A cluster application has no secret manager.
var EnvVaultKeys = opened(func(p *page) (*webauth.Response, error) {
	if err := p.need(clusternode.Read); err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("keys", []string{}))
})
