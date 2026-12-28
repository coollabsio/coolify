package teams

import (
	"app/internal/apiwrite"
	"app/models"
)

// UpdateTeam is TeamController::update_current_team().
func UpdateTeam(c *apiwrite.Call) (*apiwrite.Response, error) {
	team, err := models.Load[models.Team](c.Ctx, "id=$1", c.P.TeamID)
	if err != nil {
		return nil, err
	}
	if team == nil {
		return nil, apiwrite.NotFound("Team")
	}
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(apiwrite.APIMessages(nil),
		apiwrite.F("is_build_server_fallback_enabled", "required_without:scan_images_on_new_servers|boolean"),
		apiwrite.F("scan_images_on_new_servers", "required_without:is_build_server_fallback_enabled|boolean"),
	).Extra(in, "is_build_server_fallback_enabled", "scan_images_on_new_servers")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	changes := apiwrite.M()
	for _, field := range []string{"is_build_server_fallback_enabled", "scan_images_on_new_servers"} {
		if in.Has(field) {
			changes.Set(field, in.Get(field))
		}
	}
	if err := models.Update(c.Ctx, team, changes); err != nil {
		return nil, err
	}
	body, err := TokenTeam(c.Ctx, c.Tx, c.P)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, body)
}
