package clusterapplications

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/envvars"
	"app/internal/nodestack"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
)

var envFields = []string{"key", "value", "is_literal", "is_multiline", "is_shown_once", "is_buildtime", "is_runtime", "comment"}

func envItem(in apiwrite.Input) (apiwrite.Input, error) {
	item := in
	if item.Has("key") {
		item.Set("key", phpvalue.StrTrim(item.Text("key")))
	}
	errs := item.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("key", apiwrite.RulesOf("environmentVariableKeyRules()")...),
		apiwrite.F("value", "string|nullable"),
		apiwrite.F("is_literal", "boolean"), apiwrite.F("is_multiline", "boolean"), apiwrite.F("is_shown_once", "boolean"),
		apiwrite.F("is_buildtime", "boolean"), apiwrite.F("is_runtime", "boolean"),
		apiwrite.F("comment", "string|nullable|max:256"),
	)
	for _, key := range item.Keys() {
		if !contains(envFields, key) {
			errs.Add(key, "This field is not allowed.")
		}
	}
	if errs.Any() {
		return item, apiwrite.Invalid(errs)
	}
	return item.Only(envFields...), nil
}

func envRow(c *apiwrite.Call, service *string, owner *envvars.Owner, variable *models.EnvironmentVariable) (*apiwrite.Map, error) {
	canRead, err := canReadSecrets(c, owner.ID())
	if err != nil {
		return nil, err
	}
	reveal := canRead && !variable.IsShownOnce
	real, err := owner.RealValue(variable, envvars.Everything)
	if err != nil {
		return nil, err
	}
	shared, err := envvars.IsShared(c.Unit, variable)
	if err != nil {
		return nil, err
	}
	required := variable.IsRequired && (real == nil || *real == "")
	fields := apiwrite.M(
		"uuid", variable.UUID, "key", variable.Key, "is_preview", variable.IsPreview,
		"is_literal", variable.IsLiteral, "is_multiline", variable.IsMultiline, "is_shown_once", variable.IsShownOnce,
		"is_runtime", variable.IsRuntime, "is_buildtime", variable.IsBuildtime, "is_required", variable.IsRequired,
		"comment", variable.Comment, "is_shared", shared, "is_really_required", required,
		"is_buildpack_control", envvars.IsBuildpackControl(variable.Key),
		"is_coolify", strings.HasPrefix(variable.Key, "SERVICE_"), "version", variable.Version,
		"order", variable.Order, "preserve_compose_null", variable.PreserveComposeNull,
		"is_production_value_copy", variable.IsProductionValueCopy, "config_meta", variable.ConfigMeta.Decode(),
		"compose_services", variable.ComposeServices.Decode(), "is_file_secret", variable.IsFileSecret,
		"secret_file_uid", variable.SecretFileUID, "secret_file_gid", variable.SecretFileGID, "secret_file_mode", variable.SecretFileMode,
		"created_at", models.JSONTime(variable.CreatedAt), "updated_at", models.JSONTime(variable.UpdatedAt),
	)
	if service != nil {
		fields.Set("service", *service)
	}
	if reveal {
		value, err := envvars.Value(c.Unit, variable)
		if err != nil {
			return nil, err
		}
		if real, err = owner.RealValue(variable, owner.ReadableBy(&c.P)); err != nil {
			return nil, err
		}
		fields.Set("value", phpvalue.Nullable(value))
		fields.Set("real_value", phpvalue.Nullable(real))
	}
	return fields, nil
}

// Envs lists the environment variables of a cluster application, or of each service of a stack.
func Envs(c *apiwrite.Call) (*apiwrite.Response, error) {
	var workloads []*models.NodeWorkload
	if stack, err := wholeStack(c, clusternode.Read); err != nil {
		return nil, err
	} else if stack != nil {
		if workloads, err = nodestack.Services(c.Ctx, stack.ID); err != nil {
			return nil, err
		}
	} else {
		found, err := find(c, clusternode.Read)
		if err != nil {
			return nil, err
		}
		workloads = append(workloads, found)
	}
	list := []any{}
	for _, found := range workloads {
		owner, err := workload.Variables(c.Unit, found)
		if err != nil {
			return nil, err
		}
		variables, err := owner.List(false)
		if err != nil {
			return nil, err
		}
		for _, variable := range variables {
			row, err := envRow(c, found.StackService, owner, variable)
			if err != nil {
				return nil, err
			}
			list = append(list, row)
		}
	}
	return apiwrite.JSON(200, list)
}

// openEnvs loads an application and the owner of its variables.
func openEnvs(c *apiwrite.Call, level string) (*models.NodeWorkload, *envvars.Owner, error) {
	found, err := find(c, level)
	if err != nil {
		return nil, nil, err
	}
	owner, err := workload.Variables(c.Unit, found)
	return found, owner, err
}

func envCreate(owner *envvars.Owner, item apiwrite.Input) (*models.EnvironmentVariable, error) {
	if _, err := owner.Create(apiwrite.M("key", item.Text("key"), "value", item.Get("value"), "is_preview", false,
		"is_literal", item.Boolean("is_literal", false), "is_multiline", item.Boolean("is_multiline", false),
		"is_shown_once", item.Boolean("is_shown_once", false), "is_runtime", item.Boolean("is_runtime", true),
		"is_buildtime", item.Boolean("is_buildtime", true), "comment", item.Get("comment"))); err != nil {
		return nil, err
	}
	return owner.Find(item.Text("key"), false)
}

func envUpdate(owner *envvars.Owner, variable *models.EnvironmentVariable, item apiwrite.Input) (*models.EnvironmentVariable, error) {
	attributes := apiwrite.M()
	for _, field := range envFields {
		switch {
		case field == "key" || !item.Has(field):
		case strings.HasPrefix(field, "is_"):
			attributes.Set(field, item.Boolean(field, false))
		default:
			attributes.Set(field, item.Get(field))
		}
	}
	if err := owner.Update(variable, attributes); err != nil {
		return nil, err
	}
	return owner.FindID(variable.ID)
}

// CreateEnv creates an environment variable of a cluster application.
func CreateEnv(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, owner, err := openEnvs(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	in, err := settings(c)
	if err != nil {
		return nil, err
	}
	item, err := envItem(in)
	if err != nil {
		return nil, err
	}
	existing, err := owner.Find(item.Text("key"), false)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, apiwrite.FailMessage(409, "Environment variable already exists. Use PATCH request to update it.")
	}
	variable, err := envCreate(owner, item)
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.cluster.env_created", apiwrite.M("team_id", found.TeamID, "workload_uuid", found.UUID,
		"env_uuid", variable.UUID, "env_key", variable.Key)); err != nil {
		return nil, err
	}
	row, err := envRow(c, found.StackService, owner, variable)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, row)
}

// UpdateEnv updates the environment variable with the key in the request.
func UpdateEnv(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, owner, err := openEnvs(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	in, err := settings(c)
	if err != nil {
		return nil, err
	}
	item, err := envItem(in)
	if err != nil {
		return nil, err
	}
	env, err := owner.Find(item.Text("key"), false)
	if err != nil {
		return nil, err
	}
	if env == nil {
		return nil, apiwrite.FailMessage(404, "Environment variable not found.")
	}
	if env, err = envUpdate(owner, env, item); err != nil {
		return nil, err
	}
	if err := c.Audit("api.cluster.env_updated", apiwrite.M("team_id", found.TeamID, "workload_uuid", found.UUID,
		"env_uuid", env.UUID, "env_key", env.Key)); err != nil {
		return nil, err
	}
	row, err := envRow(c, found.StackService, owner, env)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, row)
}

// BulkEnvs creates or updates many environment variables of a cluster application.
func BulkEnvs(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, owner, err := openEnvs(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	in, err := settings(c)
	if err != nil {
		return nil, err
	}
	if !in.Filled("data") {
		return nil, apiwrite.FailMessage(400, "Bulk data is required.")
	}
	var items []apiwrite.Input
	switch data := in.Get("data").(type) {
	case []any:
		for _, entry := range data {
			item, ok := entry.(*apiwrite.Map)
			if !ok {
				item = apiwrite.M()
			}
			validated, err := envItem(apiwrite.Input{Map: item})
			if err != nil {
				return nil, err
			}
			items = append(items, validated)
		}
	case *apiwrite.Map:
		for _, key := range data.Keys() {
			entry, ok := data.Get(key).(*apiwrite.Map)
			if !ok {
				entry = apiwrite.M()
			}
			validated, err := envItem(apiwrite.Input{Map: entry})
			if err != nil {
				return nil, err
			}
			items = append(items, validated)
		}
	default:
		return nil, apiwrite.FailMessage(400, "Bulk data is required.")
	}
	if len(items) == 0 {
		return nil, apiwrite.FailMessage(400, "Bulk data is required.")
	}
	result := []any{}
	for _, item := range items {
		env, err := owner.Find(item.Text("key"), false)
		if err != nil {
			return nil, err
		}
		var variable *models.EnvironmentVariable
		if env == nil {
			variable, err = envCreate(owner, item)
		} else {
			variable, err = envUpdate(owner, env, item)
		}
		if err != nil {
			return nil, err
		}
		row, err := envRow(c, found.StackService, owner, variable)
		if err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	if err := c.Audit("api.cluster.env_bulk_upserted", apiwrite.M("team_id", found.TeamID, "workload_uuid", found.UUID,
		"env_count", len(result))); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, result)
}

// DeleteEnv deletes an environment variable of a cluster application.
func DeleteEnv(c *apiwrite.Call) (*apiwrite.Response, error) {
	found, owner, err := openEnvs(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	env, err := owner.FindUUID(c.Param("env_uuid"))
	if err != nil {
		return nil, err
	}
	if env == nil {
		return nil, apiwrite.FailMessage(404, "Environment variable not found.")
	}
	if err := c.Audit("api.cluster.env_deleted", apiwrite.M("team_id", found.TeamID, "workload_uuid", found.UUID,
		"env_uuid", env.UUID, "env_key", env.Key)); err != nil {
		return nil, err
	}
	if err := owner.Delete(env); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Environment variable deleted.")
}
