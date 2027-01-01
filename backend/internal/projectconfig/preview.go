package projectconfig

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
)

// PlanLink is ConfigLinkPreview::plan(): it plans the file of a link that is not saved. commit is the head of the branch.
func PlanLink(c *apiwrite.Call, link *Link) (plan *Plan, commit string, err error) {
	file, err := link.ReadRepository(c.Unit, "")
	if err != nil {
		return nil, "", err
	}
	if file.Missing {
		return nil, "", Refused{link.FilePath + " was not found on branch " + phpvalue.OrEmpty(link.Branch) + "."}
	}
	environment, err := link.Resolve(c.Unit, file.Contents)
	if err != nil {
		return nil, "", err
	}
	plan, err = ForActor(c, link).Plan(environment)
	return plan, file.Commit, err
}

// Reason is the text of an error of a plan that the user can read. ok is false for an error of Coolify itself.
func Reason(err error) (text string, ok bool) {
	var refused Refused
	var unreadable Unreadable
	var problems Problems
	switch {
	case errors.As(err, &refused):
		return refused.Reason, true
	case errors.As(err, &unreadable):
		return unreadable.Reason, true
	case errors.As(err, &problems):
		return problems.Error(), true
	}
	return "", false
}
