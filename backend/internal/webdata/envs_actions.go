package webdata

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/envvars"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webresource"
)

// RegisterEnvironmentVariables adds the routes of EnvironmentVariableController.
func RegisterEnvironmentVariables() {
	for name, handler := range map[string]webauth.Handler{
		"settings":        webresource.Action("manageEnvironment", saveEnvSettings),
		"add":             webresource.Action("manageEnvironment", addEnv),
		"bulk":            webresource.Action("manageEnvironment", saveDevView),
		"availability":    webresource.Action("manageEnvironment", saveAvailability),
		"hardcoded-copy":  webresource.Action("", copyHardcoded),
		"vault-keys":      webresource.Action("", vaultKeys),
		"values":          onVariable("view", showValues),
		"copy":            onVariable("view", copyValue),
		"update":          onVariable("update", updateEnv),
		"lock":            onVariable("update", lockEnv),
		"delete":          onVariable("delete", deleteEnv),
		"compose-default": onVariable("update", useComposeDefault),
	} {
		webresource.AddAction(webresource.Every, "environment-variables."+name, handler)
	}
}

// envCall is a request for one variable of the resource, a production or a preview one.
type envCall struct {
	*webresource.Page
	owner    *envvars.Owner
	variable *apiwrite.Record
}

// onVariable checks an ability of EnvironmentVariablePolicy.
func onVariable(ability string, fn func(*envCall) (*webauth.Response, error)) webauth.Handler {
	return webresource.Action("", func(p *webresource.Page) (*webauth.Response, error) {
		owner, err := envvars.OwnerOf(p.Unit, p.Record)
		if err != nil {
			return nil, err
		}
		id, err := strconv.ParseInt(p.Context.Params["environment_variable"], 10, 64)
		if err != nil {
			return nil, webauth.Missing("EnvironmentVariable")
		}
		variable, err := owner.FindID(id)
		if err != nil {
			return nil, err
		}
		if variable == nil {
			return nil, &webauth.Abort{Status: http.StatusNotFound, Message: fmt.Sprintf(`No query results for model [App\Models\EnvironmentVariable] %d`, id)}
		}
		allowed, err := p.Can(map[string]string{"view": "view", "update": "manageEnvironment", "delete": "manageEnvironment"}[ability])
		if err != nil {
			return nil, err
		}
		managed, err := p.ManagedReason()
		if err != nil {
			return nil, err
		}
		if !allowed || managed != "" && (ability == "delete" || ability == "update" && configForm(variable) != "required") {
			return nil, webauth.Forbidden
		}
		return fn(&envCall{p, owner, variable})
	})
}

func (e *envCall) flag(field string) bool { return apiwrite.Bool(e.variable.Raw(field)) }

func saveEnvSettings(p *webresource.Page) (*webauth.Response, error) {
	if err := p.Authorize("update"); err != nil {
		return nil, err
	}
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("setting", "required|string|in:is_env_sorting_enabled,use_build_secrets,include_coolify_default_variables,redact_all_env_values_in_logs"), apiwrite.F("value", "required|boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	setting, record := in.Text("setting"), p.Record
	if p.Type == "application" {
		list, err := p.Unit.List("application_setting", "id", "application_id=$1", p.Record.ID())
		if err != nil {
			return nil, err
		}
		if len(list) == 0 {
			return nil, fmt.Errorf("application %d has no settings", p.Record.ID())
		}
		record = list[0]
	} else if setting == "is_env_sorting_enabled" || setting == "use_build_secrets" {
		return nil, fmt.Errorf("a %s has no setting %s", p.Type, setting)
	}
	if err := record.Set(setting, apiwrite.Bool(in.Get("value"))); err != nil {
		return nil, err
	}
	changed := record.ChangedFields()
	if err := p.Unit.Save(record); err != nil {
		return nil, err
	}
	if p.Type == "application" && len(changed) > 0 {
		if err := p.Unit.Audit("ui.application.settings_updated", apiwrite.M("team_id", p.TeamID, "application_uuid", p.Record.UUID(), "application_name", p.Record.Get("name"), "changed_fields", changed)); err != nil {
			return nil, err
		}
	}
	if setting == "redact_all_env_values_in_logs" {
		return webresource.Success(p.Context, "Log redaction setting updated.")
	}
	return webresource.Success(p.Context, "Environment variable settings updated.")
}

func keyMessages(more apiwrite.Messages) apiwrite.Messages {
	messages := apiwrite.Messages{
		"key.regex": "The key must start with a letter or underscore and may only contain letters, numbers, underscores, and dots.",
		"key.max":   "The key may not be greater than :max characters.",
	}
	for name, text := range more {
		messages[name] = text
	}
	return messages
}

func addEnv(p *webresource.Page) (*webauth.Response, error) {
	in := p.Form()
	in.Set("key", php.StrTrim(in.Text("key")))
	messages := keyMessages(apiwrite.Messages{"attributes.is_multiline": "multiline", "attributes.is_literal": "literal", "attributes.is_runtime": "runtime", "attributes.is_buildtime": "buildtime"})
	if errs := in.Validate(messages,
		apiwrite.F("key", apiwrite.RulesOf("environmentVariableKeyRules()")...), apiwrite.F("value", "nullable|string"),
		apiwrite.F("is_multiline", "required|boolean"), apiwrite.F("is_literal", "required|boolean"), apiwrite.F("is_runtime", "required|boolean"), apiwrite.F("is_buildtime", "required|boolean"),
		apiwrite.F("comment", "nullable|string|max:256"), apiwrite.F("copy_value_to_preview", "nullable|boolean"),
	); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	t, err := openEnvTable(p)
	if err != nil {
		return nil, err
	}
	key := in.Text("key")
	taken, err := p.Unit.Exists("environment_variables WHERE resourceable_type=$1 AND resourceable_id=$2 AND NOT is_preview AND key=$3", p.Record.Model.Class, p.Record.ID(), key)
	if err != nil {
		return nil, err
	}
	if taken {
		return webresource.Toasts(p.Context, inertia.P("saved", false), toast("error", "Environment variable already exists."))
	}
	list, err := t.owner.List(false)
	if err != nil {
		return nil, err
	}
	last := 0
	for i, variable := range list {
		if order := php.Int(apiwrite.String(variable.Raw("order"))); variable.Raw("order") != nil && (i == 0 || order > last) {
			last = order
		}
	}
	attributes := apiwrite.M("key", key, "value", in.Get("value"))
	for _, field := range []string{"is_multiline", "is_literal", "is_runtime", "is_buildtime"} {
		attributes.Set(field, apiwrite.Bool(in.Get(field)))
	}
	attributes.Set("is_preview", false)
	attributes.Set("comment", in.Get("comment"))
	attributes.Set("order", last+1)
	variable, err := t.owner.New(attributes)
	if err != nil {
		return caught(p, err)
	}
	if t.leavesPreviewEmpty() {
		envvars.CopyToPreview(variable, orDefault(in.Get("copy_value_to_preview"), true))
	}
	if err := p.Unit.Save(variable); err != nil {
		return caught(p, err)
	}
	return webresource.Toasts(p.Context, inertia.P("saved", true), toast("success", "Environment variable added."))
}

func saveAvailability(p *webresource.Page) (*webauth.Response, error) {
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("field", "required|string|in:is_buildtime,is_runtime"), apiwrite.F("value", "required|boolean"), apiwrite.F("ids", "required|array|max:500"), apiwrite.F("ids.*", "integer")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	field, value := in.Text("field"), apiwrite.Bool(in.Get("value"))
	var ids []int64
	for _, id := range items(in.Get("ids")) {
		switch id := id.(type) {
		case string:
			if id != "" && strings.Trim(id, "0123456789") == "" {
				ids = append(ids, int64(php.Int(id)))
			}
		case int64:
			ids = append(ids, id)
		}
	}
	answer := func(kind, text string, updated int) (*webauth.Response, error) {
		return webresource.Toasts(p.Context, inertia.P("updated", updated), toast(kind, text))
	}
	if len(ids) == 0 {
		return answer("error", "Select at least one environment variable first.", 0)
	}
	list, err := p.Unit.List("environment_variable", "id", "resourceable_type=$1 AND resourceable_id=$2 AND id=ANY($3)", p.Record.Model.Class, p.Record.ID(), ids)
	if err != nil {
		return nil, err
	}
	updated := 0
	for _, variable := range list {
		if key := variable.Text("key"); hasPrefix(key, magicKeys) || isRedisCredential(p.Record, key) || apiwrite.Bool(variable.Raw(field)) == value {
			continue
		}
		if err := variable.Set(field, value); err != nil {
			return nil, err
		}
		if err := p.Unit.Save(variable); err != nil {
			return nil, webauth.Keep(err)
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
}

// items are the values of a list or an object of the request.
func items(value any) []any {
	if fields, ok := value.(*apiwrite.Map); ok {
		var list []any
		for _, key := range fields.Keys() {
			list = append(list, fields.Get(key))
		}
		return list
	}
	list, _ := value.([]any)
	return list
}

func showValues(e *envCall) (*webauth.Response, error) {
	sensitive, err := e.Can("viewSensitive")
	if err != nil {
		return nil, err
	}
	shared, err := envvars.IsShared(e.Unit, e.variable)
	if err != nil {
		return nil, err
	}
	var value, real *string
	if sensitive && !e.flag("is_shown_once") {
		if value, err = envvars.Value(e.Unit, e.variable); err != nil {
			return nil, err
		}
		if shared {
			if real, err = e.owner.RealValue(e.variable, e.owner.ReadableBy(e.Unit.Principal())); err != nil {
				return nil, err
			}
		}
	}
	changes, err := e.owner.LegacyEscapingChanges(e.variable)
	if err != nil {
		return nil, err
	}
	return e.JSON(http.StatusOK, inertia.P("value", value, "realValue", real, "isShared", shared, "legacyEscapingChangesValue", changes))
}

func copyValue(e *envCall) (*webauth.Response, error) {
	sensitive, err := e.Can("viewSensitive")
	if err != nil {
		return nil, err
	}
	var value *string
	if sensitive && !e.flag("is_shown_once") {
		if value, err = e.owner.ReferencedValue(e.variable); err != nil {
			return nil, err
		}
		if value, err = e.owner.Resolve(value, nil, e.owner.ReadableBy(e.Unit.Principal())); err != nil {
			return nil, err
		}
	}
	return e.JSON(http.StatusOK, inertia.P("value", value))
}

func copyHardcoded(p *webresource.Page) (*webauth.Response, error) {
	in := p.Form()
	if errs := in.Validate(nil, apiwrite.F("key", "required|string"), apiwrite.F("service", "nullable|string"), apiwrite.F("preview", "nullable|boolean")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	empty := func() (*webauth.Response, error) { return p.JSON(http.StatusOK, inertia.P("value", nil)) }
	if allowed, err := p.Can("update"); err != nil {
		return nil, err
	} else if !allowed {
		return empty()
	}
	t, err := openEnvTable(p)
	if err != nil {
		return nil, err
	}
	preview := apiwrite.Bool(in.Get("preview"))
	list := t.allHardcoded(preview)
	at := slices.IndexFunc(list, func(a compose.Assignment) bool { return a.Key == in.Text("key") && a.Service == in.Text("service") })
	if at < 0 || php.Blank(in.Text("service")) {
		return empty()
	}
	value := list[at].Value
	if value != nil {
		value = php.String(value)
	}
	variable, err := t.owner.New(apiwrite.M("value", value, "is_preview", preview))
	if err != nil {
		return nil, err
	}
	found, err := t.owner.ReferencedValue(variable)
	if err != nil {
		return nil, err
	}
	return p.JSON(http.StatusOK, inertia.P("value", found))
}

func updateEnv(e *envCall) (*webauth.Response, error) {
	form := e.Form()
	if errs := form.Validate(nil,
		apiwrite.F("key", "required|string"), apiwrite.F("value", "nullable|string"), apiwrite.F("comment", "nullable|string"), apiwrite.F("newLockedValue", "nullable|string"),
		apiwrite.F("is_multiline", "required|boolean"), apiwrite.F("is_literal", "required|boolean"), apiwrite.F("is_runtime", "required|boolean"), apiwrite.F("is_buildtime", "required|boolean"),
		apiwrite.F("allContainers", "sometimes|boolean"), apiwrite.F("compose_services", "sometimes|array"),
	); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	in := form.Only("key", "value", "comment", "newLockedValue", "is_multiline", "is_literal", "is_runtime", "is_buildtime", "allContainers", "compose_services")
	if in.Has("allContainers") {
		in.Set("allContainers", in.Boolean("allContainers", false))
		services := items(in.Get("compose_services"))
		if services == nil {
			services = []any{}
		}
		in.Set("compose_services", services)
	}
	sensitive, err := e.Can("viewSensitive")
	if err != nil {
		return nil, err
	}
	if !sensitive {
		value, err := envvars.Value(e.Unit, e.variable)
		if err != nil {
			return nil, err
		}
		in.Set("value", optional(value))
	}
	return e.save(in)
}

func optional(text *string) any {
	if text == nil {
		return nil
	}
	return *text
}

// composeText is $resource->docker_compose_raw ?? $resource->docker_compose.
func composeText(p *webresource.Page) string {
	if p.Type == "database" {
		return ""
	}
	if raw := p.Record.Raw("docker_compose_raw"); raw != nil {
		return apiwrite.String(raw)
	}
	return p.Record.Text("docker_compose")
}

func useComposeDefault(e *envCall) (*webauth.Response, error) {
	info, err := compose.VariableInfoOf(composeText(e.Page), e.variable.Text("key"))
	if err != nil {
		return nil, err
	}
	if e.flag("is_shown_once") || info == nil || info.Default == nil || info.Required {
		return webresource.Toasts(e.Context, nil)
	}
	if err := e.variable.Set("preserve_compose_null", false); err != nil {
		return nil, err
	}
	return e.save(apiwrite.Input{Map: apiwrite.M("key", e.variable.Text("key"), "value", nil, "comment", e.variable.Get("comment"),
		"is_multiline", e.flag("is_multiline"), "is_literal", e.flag("is_literal"),
		"is_runtime", orDefault(e.variable.Raw("is_runtime"), true), "is_buildtime", orDefault(e.variable.Raw("is_buildtime"), true))})
}

// save is UpdateEnvironmentVariable with the answer of saveVariable().
func (e *envCall) save(in apiwrite.Input) (*webauth.Response, error) {
	refused := func(message string, fields ...any) (*webauth.Response, error) {
		return webresource.Toasts(e.Context, append(inertia.P("saved", false), inertia.P(fields...)...), toast("error", message))
	}
	stored, key := e.variable.Text("key"), in.Text("key")
	info, err := compose.VariableInfoOf(composeText(e.Page), stored)
	if err != nil {
		return nil, err
	}
	if info != nil && key != stored {
		return refused("Compose-linked environment variable names cannot be changed.", "key", stored)
	}
	if taken, err := e.duplicate(php.StrTrim(key)); err != nil {
		return nil, err
	} else if taken {
		return refused("Environment variable already exists.", "key", stored)
	}
	value, err := envvars.Value(e.Unit, e.variable)
	if err != nil {
		return nil, err
	}
	locked, required := e.flag("is_shown_once"), e.flag("is_required")
	replacement := in.Get("newLockedValue")
	next := in.Get("value")
	if locked {
		if next = optional(value); !apiwrite.Blank(replacement) {
			next = replacement
		}
	}
	if required && apiwrite.String(next) == "" {
		if locked {
			return refused("Required environment variables cannot be empty.")
		}
		return refused("Required environment variables cannot be empty.", "value", value)
	}
	in.Set("key", php.StrTrim(key))
	in.Set("is_shown_once", locked)
	in.Set("is_required", required)
	rules := []apiwrite.FieldRules{
		apiwrite.F("key", apiwrite.RulesOf("environmentVariableKeyRules()")...), apiwrite.F("value", "nullable"), apiwrite.F("comment", "nullable|string|max:256"),
		apiwrite.F("is_multiline", "required|boolean"), apiwrite.F("is_literal", "required|boolean"), apiwrite.F("is_shown_once", "required|boolean"), apiwrite.F("newLockedValue", "nullable|string"),
		apiwrite.F("is_runtime", "required|boolean"), apiwrite.F("is_buildtime", "required|boolean"), apiwrite.F("is_required", "required|boolean"),
	}
	var containers []string
	if in.Has("allContainers") {
		containers = containerNames(e.Page)
	}
	if len(containers) > 0 {
		known := append(slices.Clone(containers), names(e.variable.Get("compose_services"))...)
		rules = append(rules, apiwrite.F("allContainers", "boolean"), apiwrite.F("compose_services", "array", "required_if:allContainers,false"),
			apiwrite.F("compose_services.*", "string", apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
				name := apiwrite.String(value)
				if slices.Contains(known, name) {
					return nil
				}
				return []string{`The container "` + name + `" is not in the Compose file.`}
			})))
	}
	messages := keyMessages(apiwrite.Messages{"compose_services.required_if": "Select at least one container, or select All containers."})
	if errs := in.Validate(messages, rules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	attributes := apiwrite.M("is_required", required, "is_runtime", apiwrite.Bool(in.Get("is_runtime")), "is_buildtime", apiwrite.Bool(in.Get("is_buildtime")))
	if len(containers) > 0 {
		attributes.Set("compose_services", in.Get("compose_services"))
		if apiwrite.Bool(in.Get("allContainers")) {
			attributes.Set("compose_services", nil)
		}
	}
	attributes.Set("key", in.Get("key"))
	if !locked || !apiwrite.Blank(replacement) {
		attributes.Set("value", next)
	}
	attributes.Set("comment", in.Get("comment"))
	attributes.Set("is_multiline", apiwrite.Bool(in.Get("is_multiline")))
	attributes.Set("is_literal", apiwrite.Bool(in.Get("is_literal")))
	for _, field := range attributes.Keys() {
		if err := e.variable.Set(field, attributes.Get(field)); err != nil {
			return nil, err
		}
	}
	if err := e.Unit.Save(e.variable); err != nil {
		return nil, err
	}
	if required && e.Type == "service" {
		e.Unit.Dispatch(handoff.Job{Class: `App\Events\ApplicationConfigurationChanged`, Args: handoff.Args{"teamId": e.TeamID}})
	}
	return webresource.Toasts(e.Context, inertia.P("saved", true), toast("success", "Environment variable updated."))
}

// duplicate is sameKeyVariables()->exists(): another variable of the resource has the key.
func (e *envCall) duplicate(key string) (bool, error) {
	return e.Unit.Exists("environment_variables WHERE resourceable_type=$1 AND resourceable_id=$2 AND is_preview=$3 AND key=$4 AND id<>$5",
		e.Record.Model.Class, e.Record.ID(), e.flag("is_preview"), key, e.variable.ID())
}

func lockEnv(e *envCall) (*webauth.Response, error) {
	if err := e.variable.Set("is_shown_once", true); err != nil {
		return nil, err
	}
	if err := e.Unit.Save(e.variable); err != nil {
		return nil, err
	}
	return webresource.Toasts(e.Context, nil)
}

func inUse(key string) webresource.Toast {
	return toast("error", "Cannot delete environment variable '"+key+"' <br><br>Please remove it from the Docker Compose file first.")
}

func deleteEnv(e *envCall) (*webauth.Response, error) {
	key := e.variable.Text("key")
	duplicate, err := e.duplicate(key)
	if err != nil {
		return nil, err
	}
	if !duplicate && e.Type != "database" && compose.UsesVariable(e.Record.Text("docker_compose"), key) {
		return webresource.Toasts(e.Context, inertia.P("deleted", false), inUse(key))
	}
	if err := e.Unit.Delete(e.variable); err != nil {
		return caught(e.Page, err)
	}
	return webresource.Toasts(e.Context, inertia.P("deleted", true), toast("success", "Environment variable deleted successfully."))
}
