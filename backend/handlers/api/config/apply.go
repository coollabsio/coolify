package config

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/projectconfig"
	"app/models"
)

// ApplyLink plans a new file and applies it when the plan is safe. A git link reads the file of its branch.
var ApplyLink = links(func(r *linkRequest) (*apiwrite.Response, error) {
	if err := r.canChange(); err != nil {
		return nil, err
	}
	in, err := r.All()
	if err != nil {
		return nil, err
	}
	if r.link.IsGit() {
		if in.Has("file") {
			return nil, apiwrite.FailMessage(422, "This environment follows its branch. Push the file instead.")
		}
		return r.applyBranch()
	}
	if r.link.Suspended() {
		return nil, apiwrite.FailMessage(409, "This link is suspended. Resume it first.")
	}
	raw, err := file(r.Call)
	if err != nil {
		return nil, err
	}
	if err := r.record(projectconfig.File{Raw: raw, Trigger: "api"}); err != nil {
		return nil, err
	}
	return r.showRevision(applyStatus(r.revision, 200))
})

func (r *linkRequest) applyBranch() (*apiwrite.Response, error) {
	if err := projectconfig.PlanPush(r.Unit, r.link.ID, projectconfig.Push{Trigger: "api"}); err != nil {
		return nil, err
	}
	revision, err := models.First[models.EnvironmentConfigRevision](r.Ctx, "id DESC", "link_id=$1", r.link.ID)
	if err != nil {
		return nil, err
	}
	if revision == nil {
		return nil, errors.New("the plan has no revision")
	}
	r.revision = revision
	return r.showRevision(applyStatus(r.revision, 202))
}

func applyStatus(revision *models.EnvironmentConfigRevision, waiting int) int {
	switch revision.Status {
	case projectconfig.Failed:
		return 422
	case projectconfig.WaitingApproval:
		return waiting
	}
	return 202
}
