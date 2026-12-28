package config

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/configlinks"
	"app/internal/notify"
	"app/internal/projectconfig"
	"app/models"
)

const autoApplyMessage = "A link with auto_apply needs the deploy ability. Send auto_apply=false to approve each change."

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
	if in.Boolean("auto_apply", true) && !c.P.HasAbility("deploy") {
		return nil, apiwrite.FailMessage(403, autoApplyMessage)
	}
	record, err := configlinks.Create(c, in)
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
		settings, err := models.Load[models.InstanceSettings](c.Ctx, "id=0")
		if err != nil {
			return nil, err
		}
		base, urls := strings.TrimRight(notify.BaseURL(settings), "/"), apiwrite.M()
		for _, provider := range []string{"github", "gitlab", "gitea", "bitbucket"} {
			urls.Set(provider, base+"/webhooks/source/"+provider+"/events/manual")
		}
		body.Set("webhook_secret", record.WebhookSecret.Text(c.Crypt))
		body.Set("webhook_urls", urls)
	}
	return apiwrite.JSON(201, body)
}

type linkRequest struct {
	*apiwrite.Call
	link        *projectconfig.Link
	environment *apiwrite.Resource
	revision    *models.EnvironmentConfigRevision
}

// open finds the environment of a link that the caller can see.
func (r *linkRequest) open(record *models.EnvironmentConfigLink, label string) error {
	if record == nil {
		return apiwrite.NotFound(label)
	}
	var err error
	if r.link, err = projectconfig.LinkOf(r.Unit, record); err != nil {
		return err
	}
	if r.environment, err = r.Find("environment", r.link.Environment.UUID); apiwrite.IsNotFound(err) {
		return apiwrite.NotFound(label)
	}
	return err
}

func links(handle func(*linkRequest) (*apiwrite.Response, error)) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		record, err := models.LoadOwned[models.EnvironmentConfigLink](c.Ctx, c.P.TeamID, "uuid=$2", c.Param("uuid"))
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
		revision, err := models.LoadOwned[models.EnvironmentConfigRevision](c.Ctx, c.P.TeamID, "uuid=$2", c.Param("uuid"))
		if err != nil {
			return nil, err
		}
		if revision == nil {
			return nil, apiwrite.NotFound("Revision")
		}
		record, err := models.Load[models.EnvironmentConfigLink](c.Ctx, "id=$1", revision.LinkID)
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
	body, err := projectconfig.LinkView(r.Unit, r.link.EnvironmentConfigLink)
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
	if err := configlinks.Suspend(r.Call, r.link); err != nil {
		return nil, err
	}
	return r.showLink()
})

// ReleaseRevision fails an apply that hangs.
var ReleaseRevision = revisions(func(r *linkRequest) (*apiwrite.Response, error) {
	if err := r.admin("Only a team admin can release an apply."); err != nil {
		return nil, err
	}
	if err := configlinks.Release(r.Call, r.link, r.revision); err != nil {
		return nil, err
	}
	return r.showRevision(200)
})

// ApproveRevision applies a plan that waits for approval.
var ApproveRevision = revisions(func(r *linkRequest) (*apiwrite.Response, error) {
	if !r.P.Allows("delete", r.environment.Project, r.environment.Environment, "") {
		return nil, apiwrite.FailMessage(403, "Approving needs delete access to the environment.")
	}
	if r.revision.Status != projectconfig.WaitingApproval {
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
	removed, keys := configlinks.Removed(r.revision), values(in.Get("delete_data"))
	for _, key := range keys {
		if !slices.Contains(removed, apiwrite.String(key)) {
			return nil, refused
		}
	}
	if err := configlinks.Approve(r.Call, r.revision, keys); err != nil {
		return nil, err
	}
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
