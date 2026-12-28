package applications

import (
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/deployqueue"
	"app/internal/deployresource"
	"app/models"
)

func RollbackImages(c *apiwrite.Call) (*apiwrite.Response, error) {
	app, err := findApplication(c, "view")
	if err != nil {
		return nil, err
	}
	model, err := models.Of[models.Application](app.Record)
	if err != nil {
		return nil, err
	}
	current, images, err := application.RollbackImages(c.Unit, model)
	if err != nil {
		current, images = nil, []any{}
	}
	return apiwrite.JSON(200, apiwrite.M("current", current, "images", images))
}

func Rollback(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), apiwrite.F("commit", "required", "string")).Extra(in, "commit"); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	app, err := findApplication(c, "deploy")
	if err != nil {
		return nil, err
	}
	commit, err := deployqueue.GitRef(in.Text("commit"), "rollback commit")
	if err != nil {
		return nil, apiwrite.InvalidField("commit", err.Error())
	}
	model, err := models.Of[models.Application](app.Record)
	if err != nil {
		return nil, err
	}
	if allowed, err := application.AllowsRollbackTo(c.Unit, model, commit); err != nil {
		return nil, err
	} else if !allowed {
		return nil, apiwrite.InvalidField("commit", "The commit is not a rollback image or a successful deployment of this application.")
	}
	result, uuid, err := deployresource.Queue(c, deployqueue.Request{Application: model, Commit: commit, Rollback: true})
	if err != nil {
		return nil, err
	}
	switch result.Status {
	case deployqueue.StatusFull:
		return apiwrite.Message(400, result.Message)
	case deployqueue.StatusSkipped:
		return apiwrite.Message(200, result.Message)
	}
	return apiwrite.JSON(200, apiwrite.M("message", "Rollback deployment queued.", "deployment_uuid", uuid))
}
