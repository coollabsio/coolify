package apiwriteconf

import (
	"errors"
	"log"
	"strings"

	"app/internal/apiwrite"
	"app/internal/projectconfig"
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
	if err := projectconfig.PlanPush(r.Unit, r.link.ID(), projectconfig.Push{Trigger: "api"}); err != nil {
		return nil, err
	}
	revisions, err := r.List("environment_config_revision", "id DESC", "link_id=$1", r.link.ID())
	if err != nil {
		return nil, err
	}
	if len(revisions) == 0 {
		return nil, errors.New("the plan has no revision")
	}
	r.revision = revisions[0]
	return r.showRevision(applyStatus(r.revision, 202))
}

func applyStatus(revision *apiwrite.Record, waiting int) int {
	switch revision.Raw("status") {
	case projectconfig.Failed:
		return 422
	case projectconfig.WaitingApproval:
		return waiting
	}
	return 202
}

// templateLink is the unsaved link of a template request.
func templateLink(c *apiwrite.Call, more ...apiwrite.FieldRules) (*projectconfig.Link, error) {
	environment, err := c.Find("environment", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(nil, append([]apiwrite.FieldRules{
		apiwrite.F("repository", "required|string|max:500"),
		apiwrite.F("branch", "required", "string", apiwrite.RuleFunc(apiwrite.GitBranch)),
		apiwrite.F("file_path", projectconfig.FilePathRules...),
		apiwrite.F("source_type", "required|in:"+sources),
		apiwrite.F("source_uuid", "required_unless:source_type,public|nullable|string"),
		apiwrite.F("server_uuid", "required|string"),
		apiwrite.F("destination_uuid", "nullable|string"),
	}, more...)...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	return projectconfig.UnsavedGitLink(c, environment.Record, in)
}

// PlanTemplate shows what the file of a repository would create one time in an environment.
func PlanTemplate(c *apiwrite.Call) (*apiwrite.Response, error) {
	link, err := templateLink(c)
	if err != nil {
		return nil, err
	}
	refused := func(message string, errors any) (*apiwrite.Response, error) {
		return nil, apiwrite.Fail(422, apiwrite.M("message", message, "errors", errors))
	}
	environment, err := c.Find("environment", link.Environment.UUID())
	if err != nil {
		return nil, err
	}
	if !c.P.Allows("write", environment.Project, environment.Environment, "") {
		return refused("You cannot create resources in this environment.", []any{})
	}
	template, err := projectconfig.PlanTemplate(c, link, "")
	var problems projectconfig.Problems
	var unreadable projectconfig.Unreadable
	var reason projectconfig.Refused
	switch {
	case errors.As(err, &problems):
		return refused(problems.Error(), problems.View())
	case errors.As(err, &unreadable), errors.As(err, &reason):
		return refused(err.Error(), []any{})
	case err != nil:
		log.Printf("config template: cannot plan environment %d", link.Environment.ID())
		return refused("Coolify could not read coolify.json.", []any{})
	}
	view := template.Plan.View()
	if !c.P.Sensitive {
		view = projectconfig.WithoutValues(view)
	}
	view.Set("commit", template.Commit)
	return apiwrite.JSON(200, view)
}

// CreateTemplate creates the resources of the file of a repository one time. They do not follow the file.
func CreateTemplate(c *apiwrite.Call) (*apiwrite.Response, error) {
	link, err := templateLink(c, apiwrite.F("commit", "nullable", "string", `regex:/^[0-9a-f]{40,64}\z/`))
	if err != nil {
		return nil, err
	}
	environment, err := c.Find("environment", link.Environment.UUID())
	if err != nil {
		return nil, err
	}
	if !c.P.Allows("write", environment.Project, environment.Environment, "") {
		return nil, apiwrite.FailMessage(403, "You cannot create resources in this environment.")
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	template, err := projectconfig.PlanTemplate(c, link, in.Text("commit"))
	if err != nil {
		return nil, templateFailure(err)
	}
	if len(template.Plan.Errors) > 0 {
		return nil, apiwrite.FailMessage(422, "The file has errors. Scan again to see them.")
	}
	var created []*apiwrite.Record
	if err := c.InTransaction(func() (err error) {
		created, err = template.Create()
		return err
	}); err != nil {
		return nil, templateFailure(err)
	}
	resources := []any{}
	for _, rec := range created {
		resources = append(resources, apiwrite.M("uuid", rec.UUID(), "type", strings.TrimPrefix(rec.Model.Type, "standalone_"), "name", rec.Get("name")))
	}
	return apiwrite.JSON(201, apiwrite.M("resources", resources))
}

// templateFailure is the reply for the errors that the user can solve. Any other error stays a server error.
func templateFailure(err error) error {
	if problems, ok := errors.AsType[projectconfig.Problems](err); ok {
		return apiwrite.Fail(422, apiwrite.M("message", "The file is not valid.", "errors", problems.View()))
	}
	unreadable, reason := projectconfig.Unreadable{}, projectconfig.Refused{}
	if errors.As(err, &unreadable) || errors.As(err, &reason) {
		return apiwrite.FailMessage(422, err.Error())
	}
	return err
}
