package places

import (
	"app/internal/apiwrite"
	"app/internal/webauth"
	"app/models"
)

// WritesTeam is createAnyResource without an environment.
func WritesTeam(c *webauth.Context) (bool, error) {
	access, err := c.AccessTo(c.Team.ID)
	return err == nil && access.Allows("write", "", "", ""), err
}

// CreateProject is App\Actions\Project\CreateProject. It returns the path of the new project.
func CreateProject(c *webauth.Context) (path string, err error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return "", err
	}
	if !access.Allows("write", "", "", "") {
		return "", webauth.Forbidden
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		in := c.Form()
		if errs := in.Validate(apiwrite.MessagesOf("combinedMessages()"), apiwrite.F("name", apiwrite.RulesOf("nameRules()")...),
			apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...)); errs.Any() {
			return apiwrite.Invalid(errs)
		}
		description := in.Get("description")
		if description == nil {
			description = ""
		}
		created, err := models.Create[models.Project](u.Ctx, apiwrite.M("name", in.Get("name"), "description", description, "team_id", c.Team.ID))
		if err != nil {
			return err
		}
		production, err := models.Load[models.Environment](u.Ctx, "project_id=$1 AND name='production'", created.ID)
		if err == nil {
			path = c.Path("project.resource.index", "project_uuid", created.UUID, "environment_uuid", production.UUID)
		}
		return err
	})
	return path, err
}

// ValidateEnvironment validates the name and the description. ignore is the environment that keeps its name.
func ValidateEnvironment(u *apiwrite.Unit, in apiwrite.Input, project, ignore int64) error {
	messages := apiwrite.MessagesOf("combinedMessages()")
	errs := in.Validate(messages, apiwrite.F("name", apiwrite.RulesOf("nameRules()")...))
	if !errs.Any() {
		taken, err := models.Exists[models.Environment](u.Ctx, "name=$1 AND project_id=$2 AND id<>$3", in.Text("name"), project, ignore)
		if err != nil {
			return err
		}
		if taken {
			errs.Add("name", "Environment with this name already exists.")
		}
	}
	if errs.Merge(in.Validate(messages, apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...))).Any() {
		return apiwrite.Invalid(errs)
	}
	return nil
}

// CreateEnvironment is App\Actions\Project\CreateEnvironment with the policy `update` on the project.
func CreateEnvironment(c *webauth.Context, p *Place) (uuid string, err error) {
	if !p.Access.Allows("write", p.Project.UUID, "", "") {
		return "", webauth.Forbidden
	}
	err = c.Write(func(u *apiwrite.Unit) error {
		in := c.Form()
		if err := ValidateEnvironment(u, in, p.Project.ID, 0); err != nil {
			return err
		}
		created, err := models.Create[models.Environment](u.Ctx, apiwrite.M("name", in.Get("name"), "project_id", p.Project.ID))
		if err == nil {
			uuid = created.UUID
		}
		return err
	})
	return uuid, err
}
