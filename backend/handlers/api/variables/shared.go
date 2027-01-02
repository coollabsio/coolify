package variables

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/sharedvariables"
	"app/internal/sqltext"
	"app/models"
)

// scope is where a shared variable belongs. resource is nil for the team.
type scope struct {
	kind     string
	resource *apiwrite.Resource
}

func findScope(c *apiwrite.Call, kind string) (s scope, err error) {
	s.kind = kind
	switch kind {
	case "team":
	case "server":
		s.resource, err = c.Find("server", c.Param("uuid"))
	default:
		s.resource, err = c.Find("project", c.Param("uuid"))
		if kind == "environment" && err == nil {
			s.resource, err = findEnvironment(c, s.resource, c.Param("environment_name_or_uuid"))
		}
	}
	return s, err
}

// findEnvironment looks for the UUID first: a user can name an environment after the UUID of another one.
func findEnvironment(c *apiwrite.Call, project *apiwrite.Resource, name string) (*apiwrite.Resource, error) {
	for _, column := range []sqltext.SQL{"uuid", "name"} {
		found, err := models.List[models.Environment](c.Ctx, "id", "project_id=$1 AND "+column+"=$2", project.ID(), name)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			continue
		}
		if environment, err := c.Find("environment", found[0].UUID); err == nil {
			return environment, nil
		}
	}
	return nil, apiwrite.NotFound("Environment")
}

// where selects the variables of the scope in the team $1. Later arguments start at $4.
func (s scope) where() (sqltext.SQL, []any) {
	where, args := sqltext.SQL("type=$2"), []any{s.kind}
	if s.resource != nil {
		return where + " AND " + sqltext.Name(s.kind) + "_id=$3", append(args, s.resource.ID())
	}
	return where + " AND $3::bigint IS NULL", append(args, nil)
}

// allow is the policy of the scope for the level of a change.
func (s scope) allow(c *apiwrite.Call) error {
	if s.kind == "project" || s.kind == "environment" {
		// SharedEnvironmentVariablePolicy also needs the write level to delete.
		if c.P.Allows("write", s.resource.Project, s.resource.Environment, "") {
			return nil
		}
		return apiwrite.Denied("")
	}
	if err := c.AuthorizeAdmin(""); err != nil {
		return err
	}
	return c.AuthorizeTeam("write", "")
}

func (s scope) taken(c *apiwrite.Call, key string, except any) (bool, error) {
	where, args := s.where()
	for _, column := range []sqltext.SQL{"project", "environment", "server"} {
		if string(column) != s.kind {
			where += " AND " + column + "_id IS NULL"
		}
	}
	return models.ExistsOwned[models.SharedEnvironmentVariable](c.Ctx, c.P.TeamID, where+" AND key=$4 AND ($5::bigint IS NULL OR id<>$5)", append(args, key, except)...)
}

func (s scope) find(c *apiwrite.Call) (*models.SharedEnvironmentVariable, error) {
	where, args := s.where()
	variable, err := models.LoadOwned[models.SharedEnvironmentVariable](c.Ctx, c.P.TeamID, where+" AND id=$4", append(args, c.Param("env_id"))...)
	if err == nil && variable == nil {
		err = errMissing
	}
	return variable, err
}

func sharedPayload(c *apiwrite.Call, keyRules string) (apiwrite.Input, error) {
	in, err := c.Body()
	if err != nil {
		return in, err
	}
	normalizeKey(in)
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("key", apiwrite.RulesOf(keyRules)...),
		apiwrite.F("value", "string|nullable"),
		apiwrite.F("is_literal", "boolean"),
		apiwrite.F("is_multiline", "boolean"),
		apiwrite.F("is_shown_once", "boolean"),
		apiwrite.F("comment", "string|nullable|max:256"),
	).Extra(in, "key", "value", "is_literal", "is_multiline", "is_shown_once", "comment")
	if errs.Any() {
		return in, apiwrite.Invalid(errs)
	}
	return in, nil
}

func (s scope) audit(c *apiwrite.Call, action string, variable *models.SharedEnvironmentVariable) error {
	return c.Audit("api.shared_env."+action, apiwrite.M("team_id", c.P.TeamID, "env_id", variable.ID, "env_key", variable.Key, "type", s.kind))
}

// CreateShared adds a variable to a team, server, project or environment.
func CreateShared(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		s, err := findScope(c, kind)
		if err != nil {
			return nil, err
		}
		if s.resource != nil {
			ability := "update"
			if kind == "server" {
				ability = "view"
			}
			if err := c.Authorize(ability, s.resource); err != nil {
				return nil, err
			}
		}
		in, err := sharedPayload(c, "environmentVariableKeyRules()")
		if err != nil {
			return nil, err
		}
		if kind == "team" || kind == "server" {
			if err := c.AuthorizeAdmin(""); err != nil {
				return nil, err
			}
		}
		if kind == "server" && slices.Contains(sharedvariables.BuiltIn, in.Text("key")) {
			return nil, apiwrite.FailMessage(422, "Cannot create predefined variable.")
		}
		if taken, err := s.taken(c, in.Text("key"), nil); err != nil {
			return nil, err
		} else if taken {
			return nil, errExists
		}
		attributes := apiwrite.M("key", in.Get("key"), "value", in.Get("value"),
			"is_literal", in.Boolean("is_literal", false), "is_multiline", in.Boolean("is_multiline", false),
			"is_shown_once", in.Boolean("is_shown_once", false), "comment", in.Get("comment"),
			"type", kind, "team_id", c.P.TeamID, "project_id", nil, "environment_id", nil, "server_id", nil)
		if s.resource != nil {
			attributes.Set(kind+"_id", s.resource.ID())
		}
		var variable *models.SharedEnvironmentVariable
		err = c.Savepoint(func() (err error) {
			variable, err = models.Create[models.SharedEnvironmentVariable](c.Ctx, attributes)
			return err
		})
		if apiwrite.IsUniqueViolation(err) {
			return nil, errExists
		}
		if err != nil {
			return nil, err
		}
		if err := s.audit(c, "created", variable); err != nil {
			return nil, err
		}
		return apiwrite.JSON(201, apiwrite.M("id", variable.ID))
	}
}

// change finds the variable for an update or a delete. Both need only view on the scope before the
// policy of the variable decides.
func change(c *apiwrite.Call, kind string) (s scope, variable *models.SharedEnvironmentVariable, err error) {
	if s, err = findScope(c, kind); err != nil {
		return s, nil, err
	}
	if s.resource != nil {
		if err := c.Authorize("view", s.resource); err != nil {
			return s, nil, err
		}
	}
	if variable, err = s.find(c); err != nil {
		return s, nil, err
	}
	return s, variable, s.allow(c)
}

// UpdateShared changes the fields in the request.
func UpdateShared(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		s, variable, err := change(c, kind)
		if err != nil {
			return nil, err
		}
		if kind == "server" && slices.Contains(sharedvariables.BuiltIn, variable.Key) {
			return nil, apiwrite.FailMessage(422, "Cannot update predefined variable.")
		}
		in, err := sharedPayload(c, "environmentVariableKeyRules(required: false)")
		if err != nil {
			return nil, err
		}
		attributes := apiwrite.M()
		if in.Has("key") && in.Get("key") != variable.Key {
			if kind == "server" && slices.Contains(sharedvariables.BuiltIn, in.Text("key")) {
				return nil, apiwrite.FailMessage(422, "Cannot use the name of a predefined variable.")
			}
			taken, err := s.taken(c, in.Text("key"), variable.ID)
			if err != nil {
				return nil, err
			}
			if taken {
				return nil, apiwrite.FailMessage(409, "Environment variable already exists with this key.")
			}
			attributes.Set("key", in.Get("key"))
		}
		for _, field := range []string{"value", "is_literal", "is_multiline", "is_shown_once", "comment"} {
			if !in.Has(field) {
				continue
			}
			value := in.Get(field)
			if strings.HasPrefix(field, "is_") {
				value = in.Boolean(field, false)
			}
			attributes.Set(field, value)
		}
		if err := models.Update(c.Ctx, variable, attributes); err != nil {
			return nil, err
		}
		if err := s.audit(c, "updated", variable); err != nil {
			return nil, err
		}
		rec, err := models.Record(c.Ctx, variable)
		if err != nil {
			return nil, err
		}
		fields := map[string]any{}
		project, environment := "", ""
		if kind == "project" || kind == "environment" {
			project, environment = s.resource.Project, s.resource.Environment
		}
		reveal := c.P.Sensitive || c.P.HasAbility("read:sensitive") && c.P.Allows("read:sensitive", project, environment, "") && (project != "" || c.P.Admin)
		if reveal && !variable.IsShownOnce {
			fields["value"] = rec.Get("value")
		}
		return apiwrite.JSON(200, serialize(rec, fields, "team_id", "project_id", "environment_id", "server_id", "version"))
	}
}

// DeleteShared removes the variable.
func DeleteShared(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		s, variable, err := change(c, kind)
		if err != nil {
			return nil, err
		}
		if kind == "server" && slices.Contains(sharedvariables.BuiltIn, variable.Key) {
			return nil, apiwrite.FailMessage(422, "Cannot delete predefined variable.")
		}
		if err := models.Delete(c.Ctx, variable); err != nil {
			return nil, err
		}
		if err := s.audit(c, "deleted", variable); err != nil {
			return nil, err
		}
		return apiwrite.Message(200, "Environment variable deleted.")
	}
}
