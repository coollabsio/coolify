package apiwritelife

import (
	"math"
	"net/http"
	"regexp"
	"strconv"

	"app/internal/apideploys"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/deployqueue"
	"app/internal/previews"
)

func preview(c *apiwrite.Call, app *apiwrite.Resource) (*apiwrite.Record, error) {
	id, err := pullRequest(c.Param("pull_request_id"))
	if err != nil {
		return nil, err
	}
	found, err := previews.Find(c.Unit, app.Record, id)
	if err == nil && found == nil {
		err = apiwrite.NotFound("Preview")
	}
	return found, err
}

var digits = regexp.MustCompile(`\A[0-9]+\z`)

func pullRequest(raw string) (int64, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if !digits.MatchString(raw) || err != nil || id < 1 || id > math.MaxInt32 {
		return 0, apiwrite.FailMessage(422, "Invalid pull_request_id.")
	}
	return id, nil
}

func previewJSON(c *apiwrite.Call, preview *apiwrite.Record) (any, error) {
	raw, err := apideploys.PreviewJSON(c.Ctx, c.Tx, preview.ID())
	if err != nil {
		return nil, err
	}
	return apiwrite.Decode(raw)
}

// queueFull is the 429 of the preview and deploy routes.
func queueFull(message string) *apiwrite.Response {
	return &apiwrite.Response{Status: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"60"}}, Body: apiwrite.M("message", message)}
}

func CreatePreview(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	app, err := application(c, "deploy")
	if err != nil {
		return nil, err
	}
	isImage := app.Text("build_pack") == "dockerimage"
	if !isImage && (apiwrite.Bool(app.Raw("dockerfile")) || apiwrite.Bool(app.Get("is_archive_source"))) {
		return nil, apiwrite.FailMessage(400, "Preview deployments need a Git based or Docker Image application.")
	}
	rules := []apiwrite.FieldRules{
		apiwrite.F("pull_request_id", "required|integer|min:1|max:2147483647"), apiwrite.F("pull_request_html_url", "nullable|url|max:2048"),
		apiwrite.F("force", "boolean"), apiwrite.F("instant_deploy", "boolean"),
	}
	if isImage {
		rules = append(rules, apiwrite.F("git_type", "missing"), apiwrite.F("commit", "missing"),
			apiwrite.F("docker_tag", "nullable", "string", `regex:/^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$/`))
	} else {
		rules = append(rules, apiwrite.F("git_type", "nullable", "string", "in:github,gitlab,bitbucket,gitea"),
			apiwrite.F("commit", "nullable", "string", `regex:/^[0-9a-fA-F]{7,40}$/`, "required_if:git_type,bitbucket"), apiwrite.F("docker_tag", "missing"))
	}
	if errs := in.Validate(nil, rules...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}

	id := apiwrite.Int(in.Get("pull_request_id"))
	var tag any
	if text := apiwrite.Trim(in.Text("docker_tag")); apiwrite.Bool(text) {
		tag = text
	}
	preview, err := previews.Find(c.Unit, app.Record, id)
	if err != nil {
		return nil, err
	}
	old := func(field string) any {
		if preview == nil {
			return nil
		}
		return preview.Get(field)
	}
	gitType := in.Get("git_type")
	if gitType == nil {
		gitType = old("git_type")
	}
	if gitType == nil {
		if gitType, err = sourceGitType(c, app); err != nil {
			return nil, err
		}
	}
	if !isImage && gitType == nil {
		return nil, apiwrite.InvalidField("git_type", "The git type field is required for applications without a GitHub, GitLab, or Gitea App source.")
	}
	if isImage && tag == nil && apiwrite.Blank(old("docker_registry_image_tag")) {
		return nil, apiwrite.InvalidField("docker_tag", "The docker tag field is required for a new Docker Image preview.")
	}
	url := in.Get("pull_request_html_url")
	changes := func(value any, field string) bool { return value != nil && value != old(field) }
	if preview == nil || changes(url, "pull_request_html_url") || changes(in.Get("git_type"), "git_type") || changes(tag, "docker_registry_image_tag") || in.Filled("commit") {
		// Only a token that can write may choose what a preview runs.
		if !c.P.HasAbility("write") {
			return nil, apiwrite.FailMessage(403, "Missing required permissions: write. Opening a preview, changing its pull request URL, git type, or docker tag, or choosing a commit needs the write permission. The deploy permission only redeploys an existing preview.")
		}
		if err := c.Authorize("update", app); err != nil {
			return nil, err
		}
	}
	if isImage {
		gitType = nil
	}
	status, message := http.StatusOK, "Preview updated."
	if preview == nil {
		status, message = http.StatusCreated, "Preview created."
		if preview, err = c.Create("application_preview", apiwrite.M("application_id", app.ID(), "pull_request_id", id,
			"pull_request_html_url", apiwrite.String(url), "git_type", gitType, "docker_registry_image_tag", tag)); err != nil {
			return nil, err
		}
		if err := previews.GenerateDomain(c.Unit, app.Record, preview, compose.PreviewDomains{}); err != nil {
			return nil, err
		}
		if err := c.Audit("api.application.preview_created", apiwrite.M("team_id", c.P.TeamID, "application_uuid", app.UUID(), "pull_request_id", id)); err != nil {
			return nil, err
		}
	} else {
		changed := apiwrite.M()
		for field, value := range map[string]any{"pull_request_html_url": url, "git_type": gitType, "docker_registry_image_tag": tag} {
			if value != nil {
				changed.Set(field, value)
			}
		}
		if err := preview.Fill(changed); err != nil {
			return nil, err
		}
		if err := c.Save(preview); err != nil {
			return nil, err
		}
	}
	reply := func(message string, deployment any) (*apiwrite.Response, error) {
		shown, err := previewJSON(c, preview)
		if err != nil {
			return nil, err
		}
		return apiwrite.JSON(status, apiwrite.M("message", message, "deployment_uuid", deployment, "preview", shown))
	}
	if !in.Boolean("instant_deploy", true) {
		return reply(message, nil)
	}
	force := in.Boolean("force", false)
	result, uuid, err := queue(c, deployqueue.Request{
		Application: app.Record, PullRequest: id, Commit: in.Text("commit"), Force: force, GitType: preview.Get("git_type"), ImageTag: preview.Get("docker_registry_image_tag"),
	})
	if err != nil {
		return nil, err
	}
	switch result.Status {
	case deployqueue.StatusFull:
		return queueFull(result.Message), nil
	case deployqueue.StatusSkipped:
		return reply(result.Message, nil)
	}
	if err := c.Audit("api.deployment.triggered", apiwrite.M("resource_type", "application", "application_uuid", app.UUID(), "application_name", app.Get("name"),
		"deployment_uuid", uuid, "force_rebuild", force, "pull_request_id", id)); err != nil {
		return nil, err
	}
	return reply("Preview deployment queued.", uuid)
}

func sourceGitType(c *apiwrite.Call, app *apiwrite.Resource) (any, error) {
	var kind, table string
	switch app.Text("source_type") {
	case `App\Models\GithubApp`:
		kind, table = "github", "github_apps"
	case `App\Models\GitlabApp`:
		kind, table = "gitlab", "gitlab_apps"
	case `App\Models\GiteaApp`:
		kind, table = "gitea", "gitea_apps"
	default:
		return nil, nil
	}
	found, err := c.Exists(table+" WHERE id=$1", app.Raw("source_id"))
	if err != nil || !found {
		return nil, err
	}
	return kind, nil
}

// ApprovePreview is ApproveForkPreviewCommit. The approval is saved before the
// deployment is queued. When the queue is full, the same request can be sent
// again: it deploys the approved commit without a second approval.
func ApprovePreview(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	app, err := c.Find("application", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	preview, err := preview(c, app)
	if err != nil {
		return nil, err
	}
	if !c.P.Allows("write", app.Project, app.Environment, app.UUID()) {
		return nil, apiwrite.Denied("You need write access to this application to approve a fork pull request.")
	}
	if errs := in.Validate(nil, apiwrite.F("commit", "required", "string", `regex:/^([0-9a-fA-F]{40}|[0-9a-fA-F]{64})$/`)); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	commit := apiwrite.Lower(in.Text("commit"))
	current, err := c.Load("application_preview", "id=$1", preview.ID())
	if err != nil {
		return nil, err
	}
	conflict := apiwrite.FailMessage(409, "The pull request changed. Review the new commit and approve it again.")
	if current == nil {
		return nil, conflict
	}
	switch pending := current.Text("pending_approval_commit"); {
	case !apiwrite.Blank(pending) && pending == commit:
		for field, value := range map[string]any{"approved_commit": commit, "approved_at": c.Now(), "pending_approval_commit": nil} {
			if err := current.Set(field, value); err != nil {
				return nil, err
			}
		}
		if err := c.Save(current); err != nil {
			return nil, err
		}
		if err := c.Audit("api.application.preview_commit_approved", apiwrite.M("team_id", c.P.TeamID, "application_uuid", app.UUID(), "pull_request_id", current.Get("pull_request_id"), "commit", commit)); err != nil {
			return nil, err
		}
	case !apiwrite.Blank(pending) || current.Text("approved_commit") != commit:
		return nil, conflict
	}
	result, _, err := queue(c, deployqueue.Request{Application: app.Record, PullRequest: apiwrite.Int(current.Raw("pull_request_id")), Commit: commit, GitType: current.Get("git_type")})
	if err != nil {
		return nil, err
	}
	message := result.Message
	switch result.Status {
	case deployqueue.StatusFull:
		return queueFull(message), nil
	case deployqueue.StatusQueued:
		message = "Commit approved. Preview deployment queued."
	}
	return apiwrite.JSON(200, apiwrite.M("message", message, "deployment_uuid", nullable(result.UUID)))
}

// namedApplication is $request->uuid, where a field of the body replaces the
// route parameter.
func namedApplication(c *apiwrite.Call, in apiwrite.Input, ability string) (*apiwrite.Resource, error) {
	uuid := c.Param("uuid")
	if in.Has("uuid") {
		uuid = in.Text("uuid")
	}
	app, err := c.Find("application", uuid)
	if err != nil {
		return nil, err
	}
	return app, c.Authorize(ability, app)
}

func DeletePreview(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	app, err := namedApplication(c, in, "delete")
	if err != nil {
		return nil, err
	}
	preview, err := preview(c, app)
	if err != nil {
		return nil, err
	}
	id := apiwrite.Int(preview.Raw("pull_request_id"))
	if err := c.Delete(preview); err != nil {
		return nil, err
	}
	// The preview is gone now. Its containers must go also when the client disconnects.
	if err := c.Detach(); err != nil {
		return nil, err
	}
	if _, err := previews.Close(c.Unit, app.Record, preview, id); err != nil {
		return nil, err
	}
	if err := c.Audit("api.application.preview_deleted", apiwrite.M("team_id", c.P.TeamID, "application_uuid", app.UUID(), "pull_request_id", id)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Preview deletion request queued.")
}
