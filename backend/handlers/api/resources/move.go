package resources

import (
	"strings"

	"app/internal/apiwrite"
	_ "app/internal/application" // the model events of an application
	"app/internal/cloneresource"
	_ "app/internal/composestore" // the model events of a service
	"app/internal/envvars"
)

var resourceLabels = map[string]string{"application": "Application", "database": "Database", "service": "Service"}

func routed(c *apiwrite.Call, kind string) (*apiwrite.Resource, apiwrite.Input, error) {
	in, err := c.All()
	if err != nil {
		return nil, in, err
	}
	res, err := c.FindRouted(kind)
	if err != nil {
		return nil, in, err
	}
	return res, in, c.Authorize("update", res)
}

// strictFields validates with the default messages of Laravel. Extra fields come only after valid ones, and
// their errors are texts, not lists.
func strictFields(in apiwrite.Input, rules ...apiwrite.FieldRules) error {
	if errs := in.Validate(nil, rules...); errs.Any() {
		return apiwrite.Invalid(errs)
	}
	extra := apiwrite.M()
	for _, name := range in.Keys() {
		allowed := false
		for _, rule := range rules {
			allowed = allowed || rule.Name == name
		}
		if !allowed {
			extra.Set(name, "This field is not allowed.")
		}
	}
	if extra.Len() > 0 {
		return apiwrite.Fail(422, apiwrite.M("message", "Validation failed.", "errors", extra))
	}
	return nil
}

// Move is moveResourceToEnvironment().
func Move(kind string) apiwrite.Handler {
	label := resourceLabels[kind]
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		res, in, err := routed(c, kind)
		if err != nil {
			return nil, err
		}
		if err := strictFields(in, apiwrite.F("environment_uuid", "required|string")); err != nil {
			return nil, err
		}
		target, err := c.Find("environment", in.Text("environment_uuid"))
		if apiwrite.IsNotFound(err) {
			return apiwrite.Message(404, "Target environment not found or not owned by your team.")
		}
		if err != nil {
			return nil, err
		}
		if err := c.Authorize("update", target); err != nil {
			return nil, err
		}
		if apiwrite.Int(res.Raw("environment_id")) == target.ID() {
			return apiwrite.Message(400, label+" is already in this environment.")
		}
		owner, err := envvars.OwnerOf(c.Unit, res.Record)
		if err != nil {
			return nil, err
		}
		if err := owner.AuthorizeMove(apiwrite.Int(target.Raw("project_id")), target.UUID(), target.Project); err != nil {
			return nil, err
		}
		if blocker, err := cloneresource.MoveBlocker(c.Unit, res.Record, c.P.TeamID, target.ID()); err != nil {
			return nil, err
		} else if blocker != "" {
			return nil, apiwrite.InvalidField("environment_uuid", blocker)
		}
		if err := res.Set("environment_id", target.ID()); err != nil {
			return nil, err
		}
		if err := c.Save(res.Record); err != nil {
			return nil, err
		}
		kind := strings.ToLower(label)
		if err := c.Audit("api."+kind+".moved", apiwrite.M(
			"team_id", apiwrite.String(c.P.TeamID), "resource_uuid", res.UUID(), "resource_type", kind,
			"from_project_uuid", res.Project, "from_environment_uuid", res.Environment,
			"to_project_uuid", target.Project, "to_environment_uuid", target.UUID(),
		)); err != nil {
			return nil, err
		}
		return apiwrite.JSON(200, apiwrite.M("message", label+" moved successfully.", "uuid", res.UUID(),
			"project_uuid", target.Project, "environment_uuid", target.UUID()))
	}
}
