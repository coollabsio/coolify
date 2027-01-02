package config

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/configlinks"
	"app/internal/projectconfig"
	"app/models"
)

const changeMessage = "You cannot change this environment."

// file reads the "file" of a request.
func file(c *apiwrite.Call) (string, error) {
	in, err := c.All()
	if err != nil {
		return "", err
	}
	if errs := in.Validate(nil, apiwrite.F("file", "present|string")); errs.Any() {
		return "", apiwrite.Invalid(errs)
	}
	return in.Text("file"), nil
}

func invalidFile(err error) error {
	var problems projectconfig.Problems
	if errors.As(err, &problems) {
		return apiwrite.Fail(422, apiwrite.M("message", "The file is not valid.", "errors", problems.View()))
	}
	return err
}

// PlanEnvironment compares a file with an environment. Nothing changes.
func PlanEnvironment(c *apiwrite.Call) (*apiwrite.Response, error) {
	environment, err := c.Find("environment", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	raw, err := file(c)
	if err != nil {
		return nil, err
	}
	link, err := projectconfig.LinkFor(c.Unit, environment.ID())
	if err != nil {
		return nil, err
	}
	desired, err := link.Resolve(c.Unit, raw)
	if err != nil {
		return nil, invalidFile(err)
	}
	plan, err := projectconfig.ForActor(c, link).Plan(desired)
	if err != nil {
		return nil, err
	}
	view := plan.View()
	if !c.P.Sensitive {
		view = projectconfig.WithoutValues(view)
	}
	return apiwrite.JSON(200, view)
}

func (r *linkRequest) canChange() error {
	if r.P.Allows("write", r.environment.Project, r.environment.Environment, "") {
		return nil
	}
	return apiwrite.FailMessage(403, changeMessage)
}

// RetryRevision plans the file of a revision again.
var RetryRevision = revisions(func(r *linkRequest) (*apiwrite.Response, error) {
	if err := r.canChange(); err != nil {
		return nil, err
	}
	if r.revision.FileContents == nil {
		return nil, apiwrite.FailMessage(422, "This revision has no file.")
	}
	var err error
	if r.revision, err = configlinks.Retry(r.Call, r.link, r.revision); err != nil {
		return nil, err
	}
	return r.showRevision(202)
})

func (r *linkRequest) record(f projectconfig.File) (err error) {
	r.revision, err = configlinks.Record(r.Call, r.link, f)
	return err
}

// ResumeLink shows the plan of the newest file. With "confirm" it resumes the link and applies the plan.
var ResumeLink = links(func(r *linkRequest) (*apiwrite.Response, error) {
	if err := r.admin(suspendMessage); err != nil {
		return nil, err
	}
	in, err := r.All()
	if err != nil {
		return nil, err
	}
	confirm := in.Boolean("confirm", false)
	if confirm && !r.P.HasAbility("deploy") {
		return nil, apiwrite.FailMessage(403, "Resuming with confirm=1 needs the deploy ability.")
	}
	raw, found, err := r.link.LatestFile(r.Unit)
	if err != nil {
		return nil, err
	}
	if !confirm && found {
		desired, err := r.link.Resolve(r.Unit, raw)
		if err != nil {
			return nil, invalidFile(err)
		}
		plan, err := projectconfig.ForActor(r.Call, r.link).Plan(desired)
		if err != nil {
			return nil, err
		}
		view := plan.View()
		if !r.P.Sensitive {
			view = projectconfig.WithoutValues(view)
		}
		return apiwrite.JSON(200, view)
	}
	body := apiwrite.M("link", nil)
	if confirm {
		if r.revision, err = configlinks.Resume(r.Call, r.link); err != nil {
			return nil, err
		}
		if r.revision != nil {
			body.Set("revision", projectconfig.RevisionView(r.revision, r.P.Sensitive))
		}
	}
	view, err := projectconfig.LinkView(r.Unit, r.link.EnvironmentConfigLink)
	if err != nil {
		return nil, err
	}
	body.Set("link", view)
	return apiwrite.JSON(200, body)
})

// UpdateLink changes the automatic apply and the server of a link.
var UpdateLink = links(updateLink)

func updateLink(r *linkRequest) (*apiwrite.Response, error) {
	in, err := r.All()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(nil,
		apiwrite.F("auto_apply", "required_without:server_uuid|boolean"),
		apiwrite.F("server_uuid", "nullable|string"),
		apiwrite.F("destination_uuid", "nullable|string"))
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	changesServer := in.Filled("server_uuid")
	if changesServer && !r.P.HasAbility("deploy") {
		return nil, apiwrite.FailMessage(403, "Changing the server needs the deploy ability.")
	}
	if err := r.admin(linkAdminMessage); err != nil {
		return nil, err
	}
	if in.Boolean("auto_apply", false) && !r.link.AutoApply && !r.P.HasAbility("deploy") {
		return nil, apiwrite.FailMessage(403, autoApplyMessage)
	}
	if changesServer && in.Has("auto_apply") {
		// Validate both placement fields before the first write.
		if _, err := projectconfig.Placement(r.Call, in); err != nil {
			return nil, err
		}
	}
	if in.Has("auto_apply") {
		if err := models.Update(r.Ctx, r.link.EnvironmentConfigLink, apiwrite.M("auto_apply", in.Boolean("auto_apply", false))); err != nil {
			return nil, err
		}
	}
	if changesServer {
		if err := configlinks.ChangeServer(r.Call, r.link, in); err != nil {
			return nil, err
		}
	}
	return r.showLink()
}
