package apiwriteconf

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/notify"
	"app/internal/projectconfig"
)

const sources = "public,github_app,gitlab_app,gitea_app,deploy_key"

// CreateLink connects an environment to coolify.json. It creates a missing project or environment.
func CreateLink(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	errs := in.Validate(nil,
		apiwrite.F("project", "required|string|max:255"),
		apiwrite.F("environment", "required|string|max:255"),
		apiwrite.F("mode", "required|in:api,git"),
		apiwrite.F("auto_apply", "boolean"),
		apiwrite.F("repository", "required_if:mode,git|string|max:500"),
		apiwrite.F("branch", "required_if:mode,git", "string", apiwrite.RuleFunc(apiwrite.GitBranch)),
		apiwrite.F("file_path", projectconfig.FilePathRules...),
		apiwrite.F("source_type", "required_if:mode,git|in:"+sources),
		apiwrite.F("source_uuid", "required_if:source_type,github_app,gitlab_app,gitea_app,deploy_key|nullable|string"),
		apiwrite.F("server_uuid", "required_if:mode,git|nullable|string"),
		apiwrite.F("destination_uuid", "nullable|string"),
	)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if !c.P.Allows("write", "", "", "") {
		return nil, apiwrite.FailMessage(403, "Linking coolify.json needs write access to the whole team.")
	}
	environment, err := findOrCreateEnvironment(c, in.Text("project"), in.Text("environment"))
	if err != nil {
		return nil, err
	}
	if linked, err := c.Exists("environment_config_links WHERE environment_id=$1", environment.ID()); err != nil {
		return nil, err
	} else if linked {
		return nil, apiwrite.FailMessage(409, "This environment already has a coolify.json link.")
	}
	attributes := apiwrite.M("environment_id", environment.ID(), "mode", in.Get("mode"), "auto_apply", in.Boolean("auto_apply", true), "created_by", c.P.UserID)
	place := projectconfig.Placement
	if in.Get("mode") == "git" {
		place = projectconfig.GitAttributes
	}
	more, err := place(c, in)
	if err != nil {
		return nil, err
	}
	for _, key := range more.Keys() {
		attributes.Set(key, more.Get(key))
	}
	record, err := c.Create("environment_config_link", attributes)
	if err != nil {
		return nil, err
	}
	body, err := projectconfig.LinkView(c.Unit, record)
	if err != nil {
		return nil, err
	}
	link, err := projectconfig.LinkOf(c.Unit, record)
	if err != nil {
		return nil, err
	}
	if link.IsGit() {
		link.QueuePlan(c.Unit, "link")
		settings, err := c.Load("instance_settings", "id=0")
		if err != nil {
			return nil, err
		}
		base, urls := strings.TrimRight(notify.BaseURL(settings), "/"), apiwrite.M()
		for _, provider := range []string{"github", "gitlab", "gitea", "bitbucket"} {
			urls.Set(provider, base+"/webhooks/source/"+provider+"/events/manual")
		}
		body.Set("webhook_secret", record.Get("webhook_secret"))
		body.Set("webhook_urls", urls)
	}
	return apiwrite.JSON(201, body)
}

// The caller has write access to the whole team, so it can create both.
func findOrCreateEnvironment(c *apiwrite.Call, projectName, name string) (*apiwrite.Record, error) {
	projects, err := c.List("project", "id", "team_id=$1 AND name=$2", c.P.TeamID, projectName)
	if err != nil {
		return nil, err
	}
	var project *apiwrite.Record
	if len(projects) > 0 {
		project = projects[0]
	} else if project, err = c.Create("project", apiwrite.M("name", projectName, "team_id", c.P.TeamID)); err != nil {
		return nil, err
	}
	environments, err := c.List("environment", "id", "project_id=$1 AND name=$2", project.ID(), name)
	if err != nil {
		return nil, err
	}
	if len(environments) > 0 {
		return environments[0], nil
	}
	return c.Create("environment", apiwrite.M("name", name, "project_id", project.ID()))
}

type linkRequest struct {
	*apiwrite.Call
	link        *projectconfig.Link
	environment *apiwrite.Resource
	revision    *apiwrite.Record
}

// open finds the environment of a link that the caller can see.
func (r *linkRequest) open(record *apiwrite.Record, label string) error {
	if record == nil {
		return apiwrite.NotFound(label)
	}
	var err error
	if r.link, err = projectconfig.LinkOf(r.Unit, record); err != nil {
		return err
	}
	if r.environment, err = r.Find("environment", r.link.Environment.UUID()); apiwrite.IsNotFound(err) {
		return apiwrite.NotFound(label)
	}
	return err
}

func links(handle func(*linkRequest) (*apiwrite.Response, error)) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		record, err := c.Load("environment_config_link", "uuid=$1", c.Param("uuid"))
		if err != nil {
			return nil, err
		}
		r := &linkRequest{Call: c}
		if err := r.open(record, "Link"); err != nil {
			return nil, err
		}
		return handle(r)
	}
}

func revisions(handle func(*linkRequest) (*apiwrite.Response, error)) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		revision, err := c.Load("environment_config_revision", "uuid=$1", c.Param("uuid"))
		if err != nil {
			return nil, err
		}
		if revision == nil {
			return nil, apiwrite.NotFound("Revision")
		}
		record, err := c.Load("environment_config_link", "id=$1", revision.Raw("link_id"))
		if err != nil {
			return nil, err
		}
		r := &linkRequest{Call: c, revision: revision}
		if err := r.open(record, "Revision"); err != nil {
			return nil, err
		}
		return handle(r)
	}
}

func (r *linkRequest) admin(message string) error {
	if r.P.Admin {
		return nil
	}
	return apiwrite.FailMessage(403, message)
}

func (r *linkRequest) showLink() (*apiwrite.Response, error) {
	body, err := projectconfig.LinkView(r.Unit, r.link.Record)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, body)
}

func (r *linkRequest) showRevision(status int) (*apiwrite.Response, error) {
	return apiwrite.JSON(status, projectconfig.RevisionView(r.revision, r.P.Sensitive))
}

const linkAdminMessage = "Only a team admin can change the coolify.json link."

// DeleteLink removes the link and keeps the resources. Deployments that waited for the file run now.
var DeleteLink = links(func(r *linkRequest) (*apiwrite.Response, error) {
	if err := r.admin(linkAdminMessage); err != nil {
		return nil, err
	}
	if err := r.link.Disconnect(r.Unit, r.P.UserID); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Disconnected.")
})

const suspendMessage = "Only a team admin can suspend or resume a link."

// SuspendLink lets people edit the resources again until the link resumes.
var SuspendLink = links(func(r *linkRequest) (*apiwrite.Response, error) {
	if err := r.admin(suspendMessage); err != nil {
		return nil, err
	}
	if err := r.link.Fill(apiwrite.M("suspended_at", r.Now(), "suspended_by", r.P.UserID)); err != nil {
		return nil, err
	}
	if err := r.Save(r.link.Record); err != nil {
		return nil, err
	}
	if err := r.link.Audit(r.Unit, "suspended", r.P.UserID); err != nil {
		return nil, err
	}
	return r.showLink()
})

// ReleaseRevision fails an apply that hangs.
var ReleaseRevision = revisions(func(r *linkRequest) (*apiwrite.Response, error) {
	if err := r.admin("Only a team admin can release an apply."); err != nil {
		return nil, err
	}
	if r.revision.Raw("status") == projectconfig.Applying {
		var name string
		if err := r.Tx.QueryRowContext(r.Ctx, "SELECT name FROM users WHERE id=$1", r.P.UserID).Scan(&name); err != nil {
			return nil, err
		}
		if err := r.link.Fail(r.Unit, r.revision, "Released by "+name+"."); err != nil {
			return nil, err
		}
	}
	return r.showRevision(200)
})

// ApproveRevision applies a plan that waits for approval.
var ApproveRevision = revisions(func(r *linkRequest) (*apiwrite.Response, error) {
	if !r.P.Allows("delete", r.environment.Project, r.environment.Environment, "") {
		return nil, apiwrite.FailMessage(403, "Approving needs delete access to the environment.")
	}
	if r.revision.Raw("status") != projectconfig.WaitingApproval {
		return nil, apiwrite.FailMessage(422, "This revision does not wait for approval.")
	}
	in, err := r.All()
	if err != nil {
		return nil, err
	}
	refused := apiwrite.InvalidField("delete_data", "Use only keys of resources that this plan removes.")
	if in.Validate(nil, apiwrite.F("delete_data", "array"), apiwrite.F("delete_data.*", "string")).Any() {
		return nil, refused
	}
	var removed []string
	if plan, ok := r.revision.Get("plan").(*apiwrite.Map); ok {
		changes, _ := plan.Get("changes").([]any)
		for _, change := range changes {
			if change, ok := change.(*apiwrite.Map); ok && change.Get("kind") == "remove" {
				removed = append(removed, apiwrite.String(change.Get("key")))
			}
		}
	}
	keys := values(in.Get("delete_data"))
	for _, key := range keys {
		if !slices.Contains(removed, apiwrite.String(key)) {
			return nil, refused
		}
	}
	if err := r.revision.Fill(apiwrite.M("status", projectconfig.Planned, "approved_by", r.P.UserID, "approved_at", r.Now(), "delete_data", keys)); err != nil {
		return nil, err
	}
	if err := r.Save(r.revision); err != nil {
		return nil, err
	}
	projectconfig.QueueApply(r.Unit, r.revision)
	return r.showRevision(200)
})

// values is array_values((array) $value).
func values(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	case *apiwrite.Map:
		list := []any{}
		for _, key := range v.Keys() {
			list = append(list, v.Get(key))
		}
		return list
	}
	return []any{}
}
