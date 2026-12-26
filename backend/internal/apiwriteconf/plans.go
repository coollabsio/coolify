package apiwriteconf

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/projectconfig"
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
	link, err := projectconfig.LinkFor(c.Unit, environment.Record)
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
	if r.revision.Raw("file_contents") == nil {
		return nil, apiwrite.FailMessage(422, "This revision has no file.")
	}
	var err error
	if r.revision, err = Retry(r.Call, r.link, r.revision); err != nil {
		return nil, err
	}
	return r.showRevision(202)
})

// Retry is ConfigLinks::retry(). It returns the new revision.
func Retry(c *apiwrite.Call, link *projectconfig.Link, revision *apiwrite.Record) (*apiwrite.Record, error) {
	return record(c, link, projectconfig.File{Raw: revision.Text("file_contents"), Trigger: "retry", Commit: revision.Raw("commit_sha"), Held: projectconfig.HeldOf(revision)})
}

// record plans a file, and queues its apply when the plan is safe.
func record(c *apiwrite.Call, link *projectconfig.Link, f projectconfig.File) (*apiwrite.Record, error) {
	revision, err := projectconfig.ForActor(c, link).Record(f)
	if err != nil {
		return nil, err
	}
	return revision, link.Settle(c.Unit, revision)
}

func (r *linkRequest) record(f projectconfig.File) (err error) {
	r.revision, err = record(r.Call, r.link, f)
	return err
}

// Resume is ConfigLinks::resume() with a confirmation. The new revision is nil without a file.
func Resume(c *apiwrite.Call, link *projectconfig.Link) (*apiwrite.Record, error) {
	raw, found, err := link.LatestFile(c.Unit)
	if err != nil {
		return nil, err
	}
	if err := link.Fill(apiwrite.M("suspended_at", nil, "suspended_by", nil)); err != nil {
		return nil, err
	}
	if err := c.Save(link.Record); err != nil {
		return nil, err
	}
	if err := link.Audit(c.Unit, "resumed", c.P.UserID); err != nil || !found {
		return nil, err
	}
	commit, err := link.LatestCommit(c.Unit)
	if err != nil {
		return nil, err
	}
	return record(c, link, projectconfig.File{Raw: raw, Trigger: "retry", Commit: commit})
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
		if r.revision, err = Resume(r.Call, r.link); err != nil {
			return nil, err
		}
		if r.revision != nil {
			body.Set("revision", projectconfig.RevisionView(r.revision, r.P.Sensitive))
		}
	}
	view, err := projectconfig.LinkView(r.Unit, r.link.Record)
	if err != nil {
		return nil, err
	}
	body.Set("link", view)
	return apiwrite.JSON(200, body)
})

// UpdateLink changes the automatic apply and the server of a link.
var UpdateLink = links(func(r *linkRequest) (*apiwrite.Response, error) {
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
	if in.Boolean("auto_apply", false) && !apiwrite.Bool(r.link.Get("auto_apply")) && !r.P.HasAbility("deploy") {
		return nil, apiwrite.FailMessage(403, autoApplyMessage)
	}
	if in.Has("auto_apply") {
		if err := r.link.Set("auto_apply", in.Boolean("auto_apply", false)); err != nil {
			return nil, err
		}
		if err := r.Save(r.link.Record); err != nil {
			return nil, err
		}
		// A wrong server does not undo this change.
		if err := r.Commit(); err != nil {
			return nil, err
		}
	}
	if changesServer {
		if err := ChangeServer(r.Call, r.link, in); err != nil {
			return nil, err
		}
	}
	return r.showLink()
})

// ChangeServer is ConfigLinks::changeServer().
func ChangeServer(c *apiwrite.Call, link *projectconfig.Link, in apiwrite.Input) error {
	if err := PlaceOn(c, link, in); err != nil {
		return err
	}
	if err := c.Save(link.Record); err != nil {
		return err
	}
	if err := link.Audit(c.Unit, "server_changed", c.P.UserID, "server_uuid", in.Text("server_uuid")); err != nil {
		return err
	}
	if link.IsGit() {
		link.QueuePlan(c.Unit, "link")
		return nil
	}
	raw, found, err := link.LatestFile(c.Unit)
	if err != nil || !found {
		return err
	}
	revision, err := projectconfig.ForActor(c, link).Record(projectconfig.File{Raw: raw, Trigger: "retry"})
	if err != nil {
		return err
	}
	if err := projectconfig.SupersedeOlder(c.Unit, revision); err != nil {
		return err
	}
	return link.Settle(c.Unit, revision)
}

// PlaceOn gives the link another server, without a save. Like PHP, the link loses its destination, and a destination in
// the request is only checked.
func PlaceOn(c *apiwrite.Call, link *projectconfig.Link, in apiwrite.Input) error {
	place, err := projectconfig.Placement(c, in)
	if err != nil {
		return err
	}
	return link.Fill(apiwrite.M("destination_type", nil, "destination_id", nil, "read_server_id", place.Get("read_server_id")))
}
