package cloudproviders

import (
	"slices"

	"app/internal/apiwrite"
	"app/models"
)

func scriptContext(c *apiwrite.Call, script *models.CloudInitScript) *apiwrite.Map {
	return apiwrite.M("team_id", c.P.TeamID, "cloud_init_script_uuid", script.UUID, "cloud_init_script_name", script.Name)
}

// scriptReply shows the script only to a token that can read sensitive data.
func scriptReply(c *apiwrite.Call, status int, script *models.CloudInitScript) (*apiwrite.Response, error) {
	body := apiwrite.M("uuid", script.UUID, "name", script.Name, "created_at", models.JSONTime(script.CreatedAt), "updated_at", models.JSONTime(script.UpdatedAt))
	if c.P.Sensitive {
		body.Set("script", nil)
		if text, err := script.Script.Open(c.Crypt); err == nil {
			body.Set("script", text)
		}
	}
	return apiwrite.JSON(status, body)
}

func findScript(c *apiwrite.Call) (*models.CloudInitScript, error) {
	script, err := models.Load[models.CloudInitScript](c.Ctx, "team_id=$1 AND uuid=$2", c.P.TeamID, c.Param("uuid"))
	if err == nil && script == nil {
		err = apiwrite.NotFound("Cloud-init script")
	}
	if err != nil {
		return nil, err
	}
	return script, c.AuthorizeAdmin("")
}

func CreateScript(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("name", "required|string|max:255"),
		apiwrite.F("script", "required", "string", apiwrite.RuleFunc(apiwrite.ValidCloudInitYaml)),
	).Extra(in, "name", "script")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	script, err := models.Create[models.CloudInitScript](c.Ctx, apiwrite.M("team_id", c.P.TeamID, "name", in.Get("name"), "script", in.Get("script")))
	if err != nil {
		return nil, err
	}
	if err := c.Audit("api.cloud_init_script.created", scriptContext(c, script)); err != nil {
		return nil, err
	}
	return scriptReply(c, 201, script)
}

func UpdateScript(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	script, err := findScript(c)
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("name", "string|max:255"),
		apiwrite.F("script", "string", apiwrite.RuleFunc(apiwrite.ValidCloudInitYaml)),
	).Extra(in, "name", "script")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	changes := in.Only("name", "script")
	if err := models.Update(c.Ctx, script, changes.Map); err != nil {
		return nil, err
	}
	fields := slices.DeleteFunc([]string{"name", "script"}, func(field string) bool { return !changes.Has(field) })
	context := scriptContext(c, script)
	context.Set("changed_fields", fields)
	if err := c.Audit("api.cloud_init_script.updated", context); err != nil {
		return nil, err
	}
	if err := models.Refresh(c.Ctx, script); err != nil {
		return nil, err
	}
	return scriptReply(c, 200, script)
}

func DeleteScript(c *apiwrite.Call) (*apiwrite.Response, error) {
	script, err := findScript(c)
	if err != nil {
		return nil, err
	}
	if err := models.Delete(c.Ctx, script); err != nil {
		return nil, err
	}
	if err := c.Audit("api.cloud_init_script.deleted", scriptContext(c, script)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Cloud-init script deleted.")
}
