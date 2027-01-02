package variables

import (
	"errors"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/database"
	"app/internal/envvars"
	"app/internal/phpvalue"
	"app/models"
)

var (
	errExists  = apiwrite.FailMessage(409, "Environment variable already exists. Use PATCH request to update it.")
	errMissing = apiwrite.FailMessage(404, "Environment variable not found.")
)

// target is a resource with the differences between the three PHP controllers.
type target struct {
	*apiwrite.Resource
	owner *envvars.Owner
	kind  string
}

func (t *target) isApplication() bool { return t.kind == "application" }

func find(c *apiwrite.Call, kind string) (*target, error) {
	resource, err := c.Find(kind, c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("manageEnvironment", resource); err != nil {
		return nil, err
	}
	if kind == "application" && apiwrite.Bool(resource.Raw("is_archive_source")) {
		return nil, apiwrite.FailMessage(422, "Archive sites do not use environment variables.")
	}
	owner, err := envvars.OwnerOf(c.Unit, resource.Record)
	return &target{resource, owner, kind}, err
}

// flags are the fields that change an existing variable, next to its value.
func (t *target) flags() []string {
	switch t.kind {
	case "application":
		return []string{"is_literal", "is_multiline", "is_shown_once", "is_runtime", "is_buildtime", "comment", "compose_services"}
	case "service":
		return []string{"is_literal", "is_multiline", "is_shown_once", "comment", "compose_services"}
	}
	return []string{"is_literal", "is_multiline", "is_shown_once", "comment"}
}

func (t *target) validate(in apiwrite.Input, creates bool) *apiwrite.Errors {
	rules := []apiwrite.FieldRules{
		apiwrite.F("key", apiwrite.RulesOf("environmentVariableKeyRules()")...),
		apiwrite.F("value", "string|nullable"),
	}
	booleans := []string{"is_literal", "is_multiline", "is_shown_once"}
	if t.isApplication() {
		booleans = []string{"is_preview", "is_literal", "is_multiline", "is_shown_once", "is_runtime", "is_buildtime"}
	}
	for _, field := range booleans {
		rules = append(rules, apiwrite.F(field, "boolean"))
	}
	rules = append(rules, apiwrite.F("comment", "string|nullable|max:256"))
	if t.isApplication() && creates {
		rules = append(rules, apiwrite.F("copy_value_to_preview", "boolean|nullable"))
	}
	if t.kind != "database" {
		rules = append(rules, apiwrite.F("compose_services", "nullable", "array", apiwrite.RuleFunc(t.composeServices)), apiwrite.F("compose_services.*", "string"))
	}
	return in.Validate(apiwrite.APIMessages(nil), rules...)
}

func (t *target) composeServices(_ *apiwrite.Validation, _ string, value any) []string {
	var requested []string
	items, _ := value.([]any)
	if m, ok := value.(*apiwrite.Map); ok {
		for _, key := range m.Keys() {
			items = append(items, m.Get(key))
		}
	}
	for _, item := range items {
		if name, ok := item.(string); ok {
			requested = append(requested, name)
		}
	}
	if len(requested) == 0 {
		return nil
	}
	var available []string
	if t.kind == "service" || t.Text("build_pack") == "dockercompose" {
		available = compose.ServiceNames(t.Text("docker_compose_raw"))
	}
	if len(available) == 0 {
		return []string{"Only Docker Compose resources with a loaded Compose file can limit a variable to services. For a new Compose application, deploy it once or reload its Compose file first."}
	}
	unknown := slices.DeleteFunc(requested, func(name string) bool { return slices.Contains(available, name) })
	if len(unknown) == 0 {
		return nil
	}
	return []string{"Unknown Compose services: " + strings.Join(unknown, ", ") + ". Available services: " + strings.Join(available, ", ") + "."}
}

func normalizeKey(in apiwrite.Input) {
	if in.Has("key") {
		in.Set("key", phpvalue.StrTrim(in.Text("key")))
	}
}

func (t *target) audit(c *apiwrite.Call, action string, more ...any) error {
	context := apiwrite.M("team_id", c.P.TeamID, t.kind+"_uuid", t.UUID())
	for i := 0; i < len(more); i += 2 {
		context.Set(more[i].(string), more[i+1])
	}
	return c.Audit("api."+t.kind+".env_"+action, context)
}

func (t *target) preview(in apiwrite.Input) bool {
	return t.isApplication() && apiwrite.Bool(in.Get("is_preview"))
}

// Create is create_env().
func Create(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		t, err := find(c, kind)
		if err != nil {
			return nil, err
		}
		in, err := c.All()
		if err != nil {
			return nil, err
		}
		normalizeKey(in)
		errs := t.validate(in, true)
		if t.isApplication() {
			errs.Extra(in, append(t.flags(), "key", "value", "is_preview", "copy_value_to_preview")...)
		}
		if errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		preview := t.preview(in)
		if existing, err := t.owner.Find(in.Text("key"), preview); err != nil {
			return nil, err
		} else if existing != nil {
			return nil, errExists
		}
		variable, err := t.add(in)
		if errors.Is(err, envvars.ErrExists) {
			return nil, errExists
		}
		if err != nil {
			return nil, err
		}
		context := []any{"env_uuid", variable.UUID(), "env_key", variable.Get("key")}
		if t.isApplication() {
			context = append(context, "is_preview", preview)
		}
		if err := t.audit(c, "created", context...); err != nil {
			return nil, err
		}
		if t.isApplication() {
			return apiwrite.JSON(201, apiwrite.M("uuid", variable.UUID()))
		}
		body, err := t.serialize(c, variable)
		if err != nil {
			return nil, err
		}
		return apiwrite.JSON(201, body)
	}
}

// add creates a variable with the defaults of the controller.
func (t *target) add(in apiwrite.Input) (*apiwrite.Record, error) {
	attributes := apiwrite.M("key", in.Get("key"), "value", in.Get("value"))
	set := func(field string, fallback any) {
		if value := in.Get(field); value != nil {
			fallback = value
		}
		attributes.Set(field, fallback)
	}
	if t.isApplication() {
		set("is_preview", false)
	}
	set("is_literal", false)
	set("is_multiline", false)
	set("is_shown_once", false)
	if t.isApplication() {
		set("is_runtime", true)
		set("is_buildtime", true)
	}
	set("comment", nil)
	if t.kind != "database" {
		set("compose_services", nil)
	}
	variable, err := t.owner.New(attributes)
	if err != nil {
		return nil, err
	}
	if copy := in.Get("copy_value_to_preview"); t.isApplication() && copy != nil {
		envvars.CopyToPreview(variable, apiwrite.Bool(copy))
	}
	return variable, t.owner.Save(variable)
}

func (t *target) change(in apiwrite.Input, variable *apiwrite.Record) error {
	if in.Has("value") {
		if apiwrite.Bool(variable.Get("is_required")) && in.Text("value") == "" {
			return apiwrite.InvalidField("value", envvars.RequiredMessage)
		}
		if err := variable.Set("value", in.Get("value")); err != nil {
			return err
		}
	}
	return variable.Fill(in.Only(t.flags()...).Map)
}

// Update is update_env_by_uuid(). It finds the variable by its key.
func Update(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		read := c.All
		if kind == "application" {
			read = c.Body
		}
		in, err := read()
		if err != nil {
			return nil, err
		}
		t, err := find(c, kind)
		if err != nil {
			return nil, err
		}
		normalizeKey(in)
		errs := t.validate(in, false)
		if t.isApplication() {
			errs.Extra(in, append(t.flags(), "key", "value", "is_preview")...)
		}
		if errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		preview := t.preview(in)
		stored, err := t.owner.Find(in.Text("key"), preview)
		if err != nil {
			return nil, err
		}
		if stored == nil {
			return nil, errMissing
		}
		variable, err := t.owner.Edit(stored)
		if err != nil {
			return nil, err
		}
		if err := t.change(in, variable); err != nil {
			return nil, err
		}
		if err := c.SaveWithoutAudit(variable); err != nil {
			return nil, err
		}
		changed := slices.DeleteFunc(slices.Clone(variable.Changed), func(field string) bool { return field == "created_at" || field == "updated_at" })
		if len(changed) > 0 {
			context := []any{"env_uuid", variable.UUID(), "env_key", variable.Get("key")}
			if t.isApplication() {
				context = append(context, "is_preview", preview)
			}
			if err := t.audit(c, "updated", append(context, "changed_fields", changed)...); err != nil {
				return nil, err
			}
		}
		body, err := t.serialize(c, variable)
		if err != nil {
			return nil, err
		}
		return apiwrite.JSON(201, body)
	}
}

// Bulk is create_bulk_envs(). A refused item changes none of the variables.
func Bulk(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		read := c.All
		if kind == "application" {
			read = c.Body
		}
		in, err := read()
		if err != nil {
			return nil, err
		}
		t, err := find(c, kind)
		if err != nil {
			return nil, err
		}
		data := in.Get("data")
		if !apiwrite.Bool(data) {
			return nil, apiwrite.FailMessage(400, "Bulk data is required.")
		}
		items, err := t.items(data)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if errs := t.validate(item, true); errs.Any() {
				return nil, apiwrite.Invalid(errs)
			}
			if item.Has("value") && item.Text("value") == "" {
				stored, err := t.owner.Find(item.Text("key"), t.preview(item))
				if err != nil {
					return nil, err
				}
				if stored != nil && stored.IsRequired {
					return nil, apiwrite.InvalidField("value", envvars.RequiredMessage)
				}
			}
		}
		var body []any
		err = bulkTransaction(c.Unit, func() error {
			body = make([]any, 0, len(items))
			for _, item := range items {
				variable, err := t.upsert(item)
				if err != nil {
					return err
				}
				env, err := t.serialize(c, variable)
				if err != nil {
					return err
				}
				body = append(body, env)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if err := t.audit(c, "bulk_upserted", "env_count", len(body)); err != nil {
			return nil, err
		}
		return apiwrite.JSON(201, body)
	}
}

// A deadlock aborts the transaction. Discard its writes and queued effects
// before attempting the entire batch again, as DB::transaction does.
func bulkTransaction(u *apiwrite.Unit, write func() error) error {
	for attempt := 1; ; attempt++ {
		err := u.InTransaction(write)
		switch database.Code(err) {
		case "40P01", "40001", "55P03":
			if attempt == 3 {
				return err
			}
			if err := u.Restart(); err != nil {
				return err
			}
		default:
			return err
		}
	}
}

func (t *target) items(data any) ([]apiwrite.Input, error) {
	list, ok := data.([]any)
	if m, isMap := data.(*apiwrite.Map); isMap {
		ok = true
		for _, key := range m.Keys() {
			list = append(list, m.Get(key))
		}
	}
	if !ok {
		if !t.isApplication() {
			return nil, errors.New("the bulk data is not a list")
		}
		list = []any{data}
	}
	fields := append(t.flags(), "key", "value")
	if t.isApplication() {
		fields = append(fields, "is_preview", "copy_value_to_preview")
	}
	var items []apiwrite.Input
	for _, entry := range list {
		item, ok := entry.(*apiwrite.Map)
		if _, isList := entry.([]any); !ok && !isList && !t.isApplication() {
			return nil, errors.New("an item of the bulk data is not an object")
		}
		if !ok {
			item = apiwrite.M()
		}
		in := apiwrite.Input{Map: item}.Only(fields...)
		normalizeKey(in)
		items = append(items, in)
	}
	return items, nil
}

func (t *target) upsert(item apiwrite.Input) (*apiwrite.Record, error) {
	if !t.isApplication() {
		variable, created, err := t.owner.FirstOrCreate(item.Text("key"), false, item.Map)
		if err != nil || created {
			return variable, err
		}
		if err := t.change(item, variable); err != nil {
			return nil, err
		}
		return variable, t.owner.Save(variable)
	}
	key, preview := item.Text("key"), t.preview(item)
	stored, err := t.owner.Find(key, preview)
	if err != nil {
		return nil, err
	}
	if stored == nil {
		variable, err := t.add(item)
		if !errors.Is(err, envvars.ErrExists) {
			return variable, err
		}
		// Another request added the key after the check above.
		if stored, err = t.owner.Find(key, preview); err != nil {
			return nil, err
		}
	}
	variable, err := t.owner.Edit(stored)
	if err != nil {
		return nil, err
	}
	if err := t.change(item, variable); err != nil {
		return nil, err
	}
	return variable, t.owner.Save(variable)
}

// Delete is delete_env_by_uuid().
func Delete(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		t, err := find(c, kind)
		if err != nil {
			return nil, err
		}
		variable, err := t.owner.FindUUID(c.Param("env_uuid"))
		if err != nil {
			return nil, err
		}
		if variable == nil {
			return nil, errMissing
		}
		if kind != "database" {
			if needed, err := envvars.NeededByCompose(c.Ctx, t.Record, variable); err != nil {
				return nil, err
			} else if needed {
				return nil, apiwrite.FailMessage(422, "Cannot delete environment variable '"+variable.Key+"'. Please remove it from the Docker Compose file first.")
			}
		}
		if err := t.owner.Delete(variable); err != nil {
			return nil, err
		}
		if err := t.audit(c, "deleted", "env_uuid", variable.UUID, "env_key", variable.Key); err != nil {
			return nil, err
		}
		return apiwrite.Message(200, "Environment variable deleted.")
	}
}

// serialize is removeSensitiveData() with serializeApiResponse().
func (t *target) serialize(c *apiwrite.Call, rec *apiwrite.Record) (*apiwrite.Map, error) {
	variable, err := models.Of[models.EnvironmentVariable](rec)
	if err != nil {
		return nil, err
	}
	real, err := t.owner.RealValue(variable, envvars.Everything)
	if err != nil {
		return nil, err
	}
	shared, err := envvars.IsShared(c.Unit, variable)
	if err != nil {
		return nil, err
	}
	fields := map[string]any{
		"is_shared":            shared,
		"is_really_required":   variable.IsRequired && (real == nil || *real == ""),
		"is_buildpack_control": envvars.IsBuildpackControl(variable.Key),
		"is_coolify":           strings.HasPrefix(variable.Key, "SERVICE_"),
	}
	reveal := c.P.Sensitive || c.P.HasAbility("read:sensitive") && c.P.Allows("read:sensitive", t.Project, t.Environment, t.UUID())
	if reveal && !variable.IsShownOnce {
		value, err := envvars.Value(c.Unit, variable)
		if err != nil {
			return nil, err
		}
		shown, err := t.owner.RealValue(variable, t.owner.ReadableBy(&c.P))
		if err != nil {
			return nil, err
		}
		fields["real_value"] = phpvalue.Nullable(shown)
		if rec.Has("value") {
			fields["value"] = phpvalue.Nullable(value)
		}
	}
	return serialize(rec, fields, "id", "resourceable_id", "resourceable_type", "uses_legacy_escaping"), nil
}

// serialize sorts the fields as serializeApiResponse() does. extra replaces the columns of the same
// name, and a column "value" is only in the result when extra has it.
func serialize(rec *apiwrite.Record, extra map[string]any, hidden ...string) *apiwrite.Map {
	fields := map[string]any{}
	for _, field := range rec.Fields() {
		if field != "value" && !slices.Contains(hidden, field) {
			fields[field] = rec.Get(field)
		}
	}
	names := []string{}
	for field, value := range extra {
		fields[field] = value
	}
	for field := range fields {
		if field != "created_at" && field != "updated_at" && field != "id" && field != "uuid" {
			names = append(names, field)
		}
	}
	slices.Sort(names)
	names = append(append([]string{"id", "uuid"}, names...), "created_at", "updated_at")
	out := apiwrite.M()
	for _, field := range names {
		if value, ok := fields[field]; ok {
			out.Set(field, value)
		}
	}
	return out
}
