package projectconfig

import (
	"errors"

	"app/internal/apiwrite"
)

// Refused is a reason of ConfigTemplate that the user can read.
type Refused struct{ Reason string }

func (e Refused) Error() string { return e.Reason }

// UnsavedGitLink is ConfigLinks::unsavedGitLink(): a link that only reads the file of a repository.
func UnsavedGitLink(c *apiwrite.Call, environment *apiwrite.Record, data apiwrite.Input) (*Link, error) {
	if data.Get("source_type") != "public" && !c.P.CanUseTeamCredentials() {
		return nil, apiwrite.FailMessage(403, "You need write access on the whole team to use team credentials, such as private keys and git sources.")
	}
	attributes, err := GitAttributes(c, data)
	if err != nil {
		return nil, err
	}
	attributes.Set("environment_id", environment.ID())
	attributes.Set("mode", "git")
	record := c.New(linkKind)
	if err := record.Fill(attributes); err != nil {
		return nil, err
	}
	return LinkOf(c.Unit, record)
}

// Template is a planned file that a user adds as new resources.
type Template struct {
	Plan   *Plan
	Commit string

	context     *Context
	environment *Environment
}

// PlanTemplate is ConfigTemplate::planAt(): it plans the file as the default settings of new resources.
func PlanTemplate(c *apiwrite.Call, link *Link, commit string) (*Template, error) {
	if linked, err := c.Exists("environment_config_links WHERE environment_id=$1", link.Environment.ID()); err != nil {
		return nil, err
	} else if linked {
		return nil, Refused{"This environment follows coolify.json. Add the resources to its file instead."}
	}
	file, err := link.ReadRepository(c.Unit, commit)
	if err != nil {
		return nil, err
	}
	if file.Missing {
		return nil, Refused{link.Text("file_path") + " was not found on branch " + link.Text("branch") + "."}
	}
	document, err := Parse(file.Contents, true)
	if err != nil {
		return nil, err
	}
	environment, err := document.ForTemplate(link.Text("branch"), link.Environment.Text("name"))
	if err != nil {
		return nil, err
	}
	place, err := link.placement(c.Unit)
	if err != nil {
		return nil, err
	}
	source, err := link.templateSource(c.Unit)
	if err != nil {
		return nil, err
	}
	environment.place(place)
	environment.asTemplate(source)
	context := ForActor(c, link)
	context.Template = true
	plan, err := context.Plan(environment)
	return &Template{plan, file.Commit, context, environment}, err
}

func (l *Link) templateSource(u *apiwrite.Unit) (Source, error) {
	source := Source{Repository: l.Text("repository"), Branch: l.Text("branch")}
	kind, id := "", l.Raw("source_id")
	switch l.Raw("source_type") {
	case `App\Models\GithubApp`:
		if apiwrite.Int(id) != 0 {
			kind = "github_app"
		}
	case `App\Models\GitlabApp`:
		kind = "gitlab_app"
	case `App\Models\GiteaApp`:
		kind = "gitea_app"
	}
	record := kind
	if key := l.Raw("private_key_id"); key != nil {
		kind, record, id = "deploy_key", "private_key", key
	}
	if kind == "" {
		return source, nil
	}
	credential, err := u.Load(record, "id=$1", id)
	if err != nil {
		return source, err
	}
	if credential == nil {
		return source, errors.New("the credential of the template does not exist")
	}
	source.Kind, source.Name = kind, credential.Text("name")
	return source, nil
}
