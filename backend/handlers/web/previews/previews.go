// Package previews serves the preview deployments of an application and their domains.
package previews

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/handlers/web/resourcepage"
	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/deployqueue"
	"app/internal/gitsource"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/previews"
	"app/internal/webauth"
	"app/internal/webshell"

	"app/models"
)

// PreviewDeployments is the section with the previews of an application.
var PreviewDeployments = resources.Section{Component: "PreviewDeployments", Props: previewsProps}

func auditPreview(u *apiwrite.Unit, app *apiwrite.Record, team int64, event string, pullRequest any, more ...any) error {
	return u.Audit(event, apiwrite.M(append([]any{"team_id", team, "application_uuid", app.UUID(), "application_name", app.Get("name"), "pull_request_id", pullRequest}, more...)...))
}

func previewsProps(p *resources.Page) (inertia.Props, error) {
	app := resourcepage.Of(p)
	allowed := map[string]bool{}
	for _, ability := range []string{"update", "deploy", "delete"} {
		can, err := p.Can(ability)
		if err != nil {
			return nil, err
		}
		allowed[ability] = can
	}
	settings, err := app.Settings(p.Unit)
	if err != nil {
		return nil, err
	}
	template := p.Record.Text("preview_url_template")
	if fqdn := p.Record.Text("fqdn"); apiwrite.Bool(fqdn) {
		first, _, _ := strings.Cut(fqdn, ",")
		url, err := php.NewURL(first)
		if err != nil {
			return nil, err
		}
		template = strings.ReplaceAll(template, "{{domain}}", url.Host)
	}
	list, err := models.List[models.ApplicationPreview](p.Unit.Ctx, "pull_request_id DESC", "application_id=$1", p.Record.ID())
	if err != nil {
		return nil, err
	}
	rows, many := []inertia.Props{}, false
	for _, preview := range list {
		row, err := previewProps(p, settings, preview)
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	if many, err = p.Unit.Exists("additional_destinations d JOIN servers s ON s.id=d.server_id WHERE d.application_id=$1 AND s.deleted_at IS NULL", p.Record.ID()); err != nil {
		return nil, err
	}
	var server any
	if many {
		primary, err := app.Server(p.Unit)
		if err != nil {
			return nil, err
		}
		server = primary.Name
	}
	urls := inertia.Props{}
	for _, pair := range [][2]string{{"settings", "settings"}, {"forkApproval", "fork-approval"}, {"approve", "approve"}, {"template", "template"}, {"pullRequests", "pull-requests"},
		{"add", "add"}, {"deploy", "deploy"}, {"manual", "manual"}, {"stop", "stop"}, {"delete", "delete"}, {"dockerTag", "docker-tag"}, {"domains", "domains"}} {
		urls = append(urls, inertia.P(pair[0], p.Link("preview-deployments."+pair[1]))...)
	}
	typed, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	return inertia.P("canUpdate", allowed["update"], "canDeploy", allowed["deploy"], "canDelete", allowed["delete"], "gitBased", gitsource.GitBased(typed),
		"isGithubAppSource", isGithubSource(typed), "buildPack", typed.BuildPack, "isPreviewDeploymentsEnabled", settings.IsPreviewDeploymentsEnabled,
		"isPrDeploymentsPublicEnabled", settings.IsPrDeploymentsPublicEnabled, "isPrDeploymentsPublicApprovalRequired", settings.IsPrDeploymentsPublicApprovalRequired,
		"useProductionValuesInPreviews", settings.UseProductionValuesInPreviews, "previewUrlTemplate", template, "previewServerName", server,
		"forceHttps", settings.IsForceHTTPSEnabled, "previews", rows, "urls", urls), nil
}

func isGithubSource(app *models.Application) bool {
	return phpvalue.OrEmpty(app.SourceType) == `App\Models\GithubApp` && app.SourceID != nil
}

func httpURL(text string) bool {
	return strings.HasPrefix(text, "https://") || strings.HasPrefix(text, "http://")
}

func previewProps(p *resources.Page, settings *models.ApplicationSetting, preview *models.ApplicationPreview) (inertia.Props, error) {
	editor, err := newPreviewEditor(p, preview)
	if err != nil {
		return nil, err
	}
	number, status := apiwrite.String(preview.PullRequestID), preview.Status
	var page, limit any
	if url := preview.PullRequestHTMLURL; httpURL(url) {
		page = url
	}
	stopped := strings.HasPrefix(status, "exited")
	if stopped && preview.RestartLimitReached {
		most := preview.MaxRestartCount
		if own := p.Record.Raw("max_restart_count"); own != nil {
			most = apiwrite.Int(own)
		}
		limit = max(preview.RestartCount, most)
	}
	services := []string{}
	if editor.isCompose() {
		if services, err = editor.shownServices(); err != nil {
			return nil, err
		}
	}
	rows, err := editor.rows()
	if err != nil {
		return nil, err
	}
	domains := []inertia.Props{}
	for _, row := range rows {
		domains = append(domains, row.props())
	}
	return inertia.P("id", preview.ID, "pullRequestId", preview.PullRequestID, "status", status, "isStopped", stopped, "fqdn", preview.FQDN,
		"pullRequestHtmlUrl", page, "restartLimitCount", limit, "dockerTag", preview.DockerRegistryImageTag,
		"deploymentLogsUrl", p.Link("deployment.index")+"?pull_request_id="+number, "runtimeLogsUrl", p.Link("logs")+"?pull_request_id="+number,
		"isCompose", editor.isCompose(), "composeServices", services, "domains", domains, "approval", approvalProps(p, settings, preview)), nil
}

func approvalProps(p *resources.Page, settings *models.ApplicationSetting, preview *models.ApplicationPreview) any {
	required := !settings.IsPrDeploymentsPublicEnabled || settings.IsPrDeploymentsPublicApprovalRequired
	switch pending, approved := phpvalue.OrEmpty(preview.PendingApprovalCommit), phpvalue.OrEmpty(preview.ApprovedCommit); {
	case !apiwrite.Blank(pending) && required:
		return inertia.P("state", "waiting", "commit", pending, "commitUrl", pendingURL(preview.PullRequestHTMLURL, pending),
			"isForkPullRequest", preview.IsForkPullRequest, "canApprove", p.CanIgnoringFile())
	case !apiwrite.Blank(pending):
		return inertia.P("state", "waited", "commit", pending)
	case !apiwrite.Blank(approved):
		return inertia.P("state", "approved", "commit", approved)
	}
	return nil
}

var (
	fullCommit   = regexp.MustCompile(`(?i)^[0-9a-f]{40}([0-9a-f]{24})?\n?$`)
	mergeRequest = regexp.MustCompile(`/-/merge_requests/\d+\n?$`)
	pullPage     = regexp.MustCompile(`/(pull|pulls)/\d+\n?$`)
)

// pendingURL is pendingApprovalCommitUrl().
func pendingURL(url, commit string) any {
	url = strings.TrimRight(url, "/")
	switch {
	case url == "":
		return nil
	case !fullCommit.MatchString(commit):
	case mergeRequest.MatchString(url):
		return url + "/diffs?commit_id=" + commit
	case pullPage.MatchString(url):
		return url + "/commits/" + commit
	}
	return url
}

func changeSettings(p *resources.Page, pairs ...any) (*webauth.Response, error) {
	settings, err := resourcepage.Of(p).Settings(p.Unit)
	if err != nil {
		return nil, err
	}
	if err := resourcepage.SaveSettings(p.Unit, resourcepage.Of(p), settings, apiwrite.M(pairs...)); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Settings saved.")
}

func SaveSettings(p *resources.Page) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("isPreviewDeploymentsEnabled", "required|boolean"), apiwrite.F("isPrDeploymentsPublicEnabled", "required|boolean"),
		apiwrite.F("useProductionValuesInPreviews", "required|boolean"))
	if err != nil {
		return nil, err
	}
	return changeSettings(p, "is_preview_deployments_enabled", in.Boolean("isPreviewDeploymentsEnabled", false),
		"is_pr_deployments_public_enabled", in.Boolean("isPrDeploymentsPublicEnabled", false), "use_production_values_in_previews", in.Boolean("useProductionValuesInPreviews", false))
}

func SaveForkApproval(p *resources.Page) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("isPrDeploymentsPublicApprovalRequired", "required|boolean"))
	if err != nil {
		return nil, err
	}
	return changeSettings(p, "is_pr_deployments_public_approval_required", in.Boolean("isPrDeploymentsPublicApprovalRequired", false))
}

// findPreview gives the preview of this application, or nil.
func findPreview(p *resources.Page, id int64) (*models.ApplicationPreview, error) {
	return models.First[models.ApplicationPreview](p.Unit.Ctx, "", "id=$1 AND application_id=$2", id, p.Record.ID())
}

func ApproveCommit(p *resources.Page) (*webauth.Response, error) {
	preview, err := findPreview(p, apiwrite.Int(p.Form().Get("previewId")))
	if err != nil {
		return nil, err
	}
	if preview == nil {
		return nil, webauth.Missing("ApplicationPreview")
	}
	if !p.CanIgnoringFile() {
		return nil, webauth.Translated(apiwrite.Denied("You need write access to this application to approve a fork pull request."))
	}
	in, err := resourcepage.Validate(p.Context, apiwrite.F("commit", "required|string"))
	if err != nil {
		return nil, err
	}
	commit := in.Text("commit")
	current, err := models.Load[models.ApplicationPreview](p.Unit.Ctx, "id=$1", preview.ID) // Locks the row.
	if err != nil {
		return nil, err
	}
	changed := func() (*webauth.Response, error) {
		return webshell.AnswerToast(p.Context, webshell.HtmlToast("error", "The pull request changed. Review the new commit and approve it again."))
	}
	if current == nil {
		return changed()
	}
	switch pending := phpvalue.OrEmpty(current.PendingApprovalCommit); {
	case !apiwrite.Blank(pending) && pending == commit:
		if err := models.Update(p.Unit.Ctx, current, apiwrite.M("approved_commit", commit, "approved_at", p.Unit.Now(), "pending_approval_commit", nil)); err != nil {
			return nil, err
		}
		if err := p.Unit.Audit("ui.application.preview_commit_approved", apiwrite.M("team_id", p.TeamID, "application_uuid", p.Record.UUID(),
			"pull_request_id", current.PullRequestID, "commit", commit)); err != nil {
			return nil, err
		}
	case !apiwrite.Blank(pending) || apiwrite.Blank(phpvalue.OrEmpty(current.ApprovedCommit)) || *current.ApprovedCommit != commit:
		return changed()
	}
	result, uuid, err := queuePreview(p, deployqueue.Request{PullRequest: current.PullRequestID, Commit: commit, GitType: current.GitType})
	if err != nil {
		text, ok := resourcepage.Refusal(err)
		if !ok {
			return nil, err
		}
		return webshell.AnswerToast(p.Context, webshell.Toast("error", text))
	}
	switch result.Status {
	case deployqueue.StatusFull:
		return webshell.AnswerToast(p.Context, webshell.TitledToast("error", "Deployment queue full", phpvalue.EscapeHTML(result.Message)))
	case deployqueue.StatusSkipped:
		return webshell.AnswerToast(p.Context, webshell.TitledToast("success", "Deployment skipped", phpvalue.EscapeHTML(result.Message)))
	}
	return p.JSON(http.StatusOK, inertia.P("redirect", resourcepage.DeploymentURL(p.Context, resourcepage.Of(p), uuid)))
}

func queuePreview(p *resources.Page, r deployqueue.Request) (deployqueue.Result, string, error) {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return deployqueue.Result{}, "", err
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return deployqueue.Result{}, "", err
	}
	r.Application, r.UUID = app, uuid
	result, err := deployqueue.Queue(p.Unit, r)
	return result, uuid, err
}

func SaveTemplate(p *resources.Page) (*webauth.Response, error) {
	template := "{{pr_id}}.{{domain}}"
	if !p.Form().Boolean("reset", false) {
		in, err := resourcepage.Validate(p.Context, apiwrite.F("previewUrlTemplate", "required|string"))
		if err != nil {
			return nil, err
		}
		template = strings.ReplaceAll(in.Text("previewUrlTemplate"), " ", "")
	}
	if err := p.Record.Set("preview_url_template", template); err != nil {
		return nil, err
	}
	if err := p.Unit.Save(p.Record); err != nil {
		return nil, err
	}
	return resourcepage.Answer(p.Context, inertia.P("saved", true), resourcepage.Success("Preview url template updated."))
}

// github calls the API of the GitHub App of the application. The open transaction ends first.
func github(p *resources.Page, endpoint string) (body any, remaining string, err error) {
	if err := p.Unit.Commit(); err != nil {
		return nil, "", err
	}
	client, err := gitsource.ForCall(resourcepage.CallOf(p))
	if err != nil {
		return nil, "", err
	}
	source, err := client.Github(p, apiwrite.Int(p.Record.Raw("source_id")))
	if err != nil {
		return nil, "", err
	}
	body, reply, err := client.GithubAPI(p, source, "/repos/"+gitsource.Slug(p.Record.Text("git_repository"))+endpoint, http.MethodGet, nil, true, 0*time.Second)
	if err != nil {
		return nil, "", err
	}
	return body, reply.Header.Get("X-RateLimit-Remaining"), nil
}

// githubMessage is the text of an exception of githubApi(). Other errors are internal.
func githubMessage(err error) (string, bool) {
	if failed, ok := errors.AsType[*gitsource.Error](err); ok {
		return failed.Message, true
	}
	if clock, ok := errors.AsType[*gitsource.ClockError](err); ok {
		return clock.Message, true
	}
	if refused, ok := errors.AsType[*outbound.ConnectionError](err); ok {
		return refused.Message, true
	}
	if app, ok := errors.AsType[*gitsource.AppError](err); ok {
		return app.Message, true
	}
	if refused, ok := errors.AsType[outbound.RefusedURL](err); ok {
		return refused.Error(), true
	}
	return resourcepage.Shown(err)
}

func LoadPullRequests(p *resources.Page) (*webauth.Response, error) {
	refused := func(message string) (*webauth.Response, error) {
		return resourcepage.Answer(p.Context, inertia.P("rateLimitRemaining", 0), resourcepage.Failure(phpvalue.EscapeHTML(message)))
	}
	if found, err := githubSource(p); err != nil {
		return nil, err
	} else if !found {
		return refused("Loading pull requests is only supported for GitHub App sources.")
	}
	body, remaining, err := github(p, "/pulls")
	if err != nil {
		if text, ok := githubMessage(err); ok {
			return refused(text)
		}
		return nil, err
	}
	var items []any
	switch body := body.(type) {
	case []any:
		items = body
	case *apiwrite.Map:
		for _, key := range body.Keys() {
			items = append(items, body.Get(key))
		}
	}
	number := func(item any) int64 {
		pull, _ := item.(*apiwrite.Map)
		return apiwrite.Int(pull.Get("number"))
	}
	slices.SortStableFunc(items, func(a, b any) int { return int(number(a) - number(b)) })
	list := []inertia.Props{}
	for _, item := range items {
		pull, _ := item.(*apiwrite.Map)
		raw := pull.Get("html_url")
		var url any
		if text, ok := raw.(string); ok && httpURL(text) {
			url = text
		}
		list = append(list, inertia.P("number", number(item), "title", apiwrite.String(pull.Get("title")), "htmlUrl", url, "rawHtmlUrl", raw))
	}
	return p.JSON(http.StatusOK, inertia.P("rateLimitRemaining", remaining, "pullRequests", list))
}

// githubSource is isGithubAppSource(): the source exists.
func githubSource(p *resources.Page) (bool, error) {
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return false, err
	}
	if !isGithubSource(app) {
		return false, nil
	}
	return models.Exists[models.GithubApp](p.Unit.Ctx, "id=$1", *app.SourceID)
}

// fromRepository tells whether the branch of the pull request is in the repository of the application. It is false when
// GitHub does not answer.
func fromRepository(p *resources.Page, number int64) (bool, error) {
	if found, err := githubSource(p); err != nil || !found {
		return false, err
	}
	body, _, err := github(p, "/pulls/"+apiwrite.String(number))
	if err != nil {
		if _, ok := githubMessage(err); ok {
			return false, nil
		}
		return false, err
	}
	pull, _ := body.(*apiwrite.Map)
	head, isNumber := pull.Child("head").Child("repo").Get("id").(int64)
	return isNumber && head == pull.Child("base").Child("repo").Get("id"), nil
}

// previewInput is the pull request that the browser names. url and tag are nil when it did not send them.
type previewInput struct {
	number   int64
	url, tag any
}

// checkNumber refuses number 0, which stands for the production deployment.
func checkNumber(number int64) error {
	if number < 1 {
		return &gitsource.Error{Message: "The pull request number must be at least 1."}
	}
	return nil
}

// check is AddApplicationPreview::validateInput(), with the number.
func (in previewInput) check() error {
	if err := checkNumber(in.number); err != nil {
		return err
	}
	form := apiwrite.Input{Map: apiwrite.M("pull_request_html_url", in.url, "docker_registry_image_tag", in.tag)}
	errs := form.Validate(nil, apiwrite.F("pull_request_html_url", "nullable", "url:http,https", "max:2048"),
		apiwrite.F("docker_registry_image_tag", apiwrite.RulesOf("dockerImageTagRules()")...))
	if errs.Any() {
		return &gitsource.Error{Message: errs.First()}
	}
	return nil
}

func (in previewInput) hasTag() bool { return in.tag != nil && in.tag != "" }

func Add(p *resources.Page) (*webauth.Response, error) {
	deploy := p.Form().Boolean("deploy", false)
	if deploy {
		if err := p.Authorize("deploy"); err != nil {
			return nil, err
		}
	}
	if err := p.Authorize("update"); err != nil {
		return nil, err
	}
	in, err := resourcepage.Validate(p.Context, apiwrite.F("pullRequestId", "required|integer"), apiwrite.F("htmlUrl", "nullable|string"), apiwrite.F("dockerTag", "nullable|string"))
	if err != nil {
		return nil, err
	}
	return addAndDeploy(p, previewInput{apiwrite.Int(in.Get("pullRequestId")), in.Get("htmlUrl"), in.Get("dockerTag")}, deploy)
}

func addAndDeploy(p *resources.Page, in previewInput, deploy bool) (*webauth.Response, error) {
	var toasts []resources.Toast
	if err := createPreview(p, in); err != nil {
		text, ok := githubMessage(err)
		if !ok {
			text, ok = resourcepage.Refusal(err)
		}
		if !ok {
			return nil, err
		}
		toasts = append(toasts, resourcepage.Failure(phpvalue.EscapeHTML(text)))
	} else if p.Record.Text("build_pack") != "dockercompose" {
		toasts = append(toasts, resourcepage.Success("Preview added."))
	}
	if !deploy {
		return resourcepage.Answer(p.Context, nil, toasts...)
	}
	return deployPullRequest(p, in, false, toasts)
}

// createPreview is AddApplicationPreview.
func createPreview(p *resources.Page, in previewInput) error {
	if err := in.check(); err != nil {
		return err
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return err
	}
	build := app.BuildPack
	preview, err := previews.Find(p.Unit, app, in.number)
	if err != nil {
		return err
	}
	isNew := preview == nil
	if isNew && (in.url != nil || build == "dockerimage" && in.hasTag()) {
		if preview, err = openPreview(p, in, build != "dockercompose"); err != nil {
			return err
		}
	}
	options := compose.PreviewDomains{WithoutApplicationDomain: true, KeepExisting: true}
	if build == "dockercompose" {
		if preview == nil {
			return &gitsource.Error{Message: "Call to a member function generate_preview_fqdn_compose() on null"}
		}
		if isNew {
			same, err := fromRepository(p, in.number)
			if err != nil {
				return err
			}
			if err := models.Update(p.Unit.Ctx, preview, apiwrite.M("is_same_repository", same)); err != nil {
				return err
			}
		}
		options = compose.PreviewDomains{KeepExisting: !isNew}
	} else {
		if preview != nil && build == "dockerimage" && in.hasTag() {
			if err := saveTag(p, preview, in.tag); err != nil {
				return err
			}
		}
		if preview == nil {
			return &gitsource.Error{Message: "Call to a member function generate_preview_fqdn() on null"}
		}
	}
	return previews.GenerateDomain(p.Unit, app, preview, options)
}

func openPreview(p *resources.Page, in previewInput, withTag bool) (*models.ApplicationPreview, error) {
	values := apiwrite.M("application_id", p.Record.ID(), "pull_request_id", in.number, "pull_request_html_url", apiwrite.String(in.url))
	if withTag {
		values.Set("docker_registry_image_tag", in.tag)
	}
	preview, err := models.Create[models.ApplicationPreview](p.Unit.Ctx, values)
	if err != nil {
		return nil, err
	}
	return preview, auditPreview(p.Unit, p.Record, p.TeamID, "ui.application.preview_created", in.number)
}

func saveTag(p *resources.Page, preview *models.ApplicationPreview, tag any) error {
	rec, err := models.Record(p.Unit.Ctx, preview)
	if err != nil {
		return err
	}
	if err := rec.Set("docker_registry_image_tag", tag); err != nil {
		return err
	}
	changed := slices.Contains(rec.Dirty(), "docker_registry_image_tag")
	if err := p.Unit.Save(rec); err != nil || !changed {
		return err
	}
	return auditPreview(p.Unit, p.Record, p.TeamID, "ui.application.preview_updated", preview.PullRequestID, "changed_fields", []any{"docker_registry_image_tag"})
}

func Deploy(p *resources.Page) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("pullRequestId", "required|integer"), apiwrite.F("forceRebuild", "boolean"))
	if err != nil {
		return nil, err
	}
	return deployPullRequest(p, previewInput{number: apiwrite.Int(in.Get("pullRequestId"))}, in.Boolean("forceRebuild", false), nil)
}

// deployPullRequest is DeployApplicationPreview. The caller checked the ability update when in has a URL or a tag.
func deployPullRequest(p *resources.Page, in previewInput, force bool, toasts []resources.Toast) (*webauth.Response, error) {
	refused := func(err error) (*webauth.Response, error) {
		text, ok := githubMessage(err)
		if !ok {
			if text, ok = resourcepage.Refusal(err); !ok {
				return nil, err
			}
		}
		return resourcepage.Answer(p.Context, nil, append(toasts, resourcepage.Failure(phpvalue.EscapeHTML(text)))...)
	}
	if err := in.check(); err != nil {
		return refused(err)
	}
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	isImage := app.BuildPack == "dockerimage"
	preview, err := previews.Find(p.Unit, app, in.number)
	if err != nil {
		return nil, err
	}
	if preview == nil && (in.url != nil || isImage && in.hasTag()) {
		if preview, err = openPreview(p, in, true); err != nil {
			return refused(err)
		}
	}
	if preview != nil && isImage && in.hasTag() && in.tag != phpvalue.Nullable(preview.DockerRegistryImageTag) {
		if err := saveTag(p, preview, in.tag); err != nil {
			return nil, err
		}
	}
	request := deployqueue.Request{PullRequest: in.number, Force: force}
	if preview != nil {
		if request.GitType = preview.GitType; isImage {
			request.ImageTag = preview.DockerRegistryImageTag
		}
	}
	result, uuid, err := queuePreview(p, request)
	if err != nil {
		return refused(err)
	}
	switch result.Status {
	case deployqueue.StatusFull:
		return resourcepage.Answer(p.Context, nil, append(toasts, resources.Toast{Type: "error", Title: "Deployment queue full", Text: phpvalue.EscapeHTML(result.Message)})...)
	case deployqueue.StatusSkipped:
		return resourcepage.Answer(p.Context, nil, append(toasts, resources.Toast{Type: "success", Title: "Deployment skipped", Text: phpvalue.EscapeHTML(result.Message)})...)
	}
	return resourcepage.Answer(p.Context, inertia.P("redirect", resourcepage.DeploymentURL(p.Context, resourcepage.Of(p), uuid)), toasts...)
}

func DeployManually(p *resources.Page) (*webauth.Response, error) {
	trimmed := func(field string) any {
		if value := p.Form().Get(field); !apiwrite.Blank(value) {
			return phpvalue.Trim(apiwrite.String(value))
		}
		return nil
	}
	number, tag := trimmed("manualPullRequestId"), trimmed("manualDockerTag")
	form := apiwrite.Input{Map: apiwrite.M("manualPullRequestId", number, "manualDockerTag", tag)}
	if errs := form.Validate(nil, apiwrite.F("manualPullRequestId", "integer|min:1|nullable"),
		apiwrite.F("manualDockerTag", apiwrite.RulesOf("dockerImageTagRules()")...)); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if p.Record.Text("build_pack") != "dockerimage" {
		return resources.Error(p.Context, "Manual Docker Image previews are only available for Docker Image applications.")
	}
	if number == nil || tag == nil {
		return resources.Error(p.Context, "Both pull request id and docker tag are required.")
	}
	if err := p.Authorize("update"); err != nil {
		return nil, err
	}
	return addAndDeploy(p, previewInput{number: apiwrite.Int(number), tag: tag}, true)
}

func Stop(p *resources.Page) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("pullRequestId", "required|integer"))
	if err != nil {
		return nil, err
	}
	number := apiwrite.Int(in.Get("pullRequestId"))
	if err := checkNumber(number); err != nil {
		return webshell.AnswerToast(p.Context, webshell.Toast("error", err.Error()))
	}
	if err := stopPullRequest(p, number); err != nil {
		text, ok := resourcepage.Shown(err)
		if !ok {
			return nil, err
		}
		return webshell.AnswerToast(p.Context, webshell.Toast("error", text))
	}
	return webshell.AnswerToast(p.Context, webshell.HtmlToast("success", "Preview Deployment stopped."))
}

// stopPullRequest is StopApplicationPreviewDeployment.
func stopPullRequest(p *resources.Page, number int64) error {
	env, err := resourcepage.Environment(p.Context)
	if err != nil {
		return err
	}
	if err := p.Unit.Commit(); err != nil {
		return err
	}
	if err := stopPreviewContainers(context.Context(p), env, p.Record.ID(), number); err != nil {
		return err
	}
	if _, err := p.Unit.Tx.ExecContext(p.Unit.Ctx, "UPDATE application_previews SET status='exited',updated_at=$1::timestamp WHERE application_id=$2 AND pull_request_id=$3 AND deleted_at IS NULL",
		p.Unit.Now().Format(time.DateTime), p.Record.ID(), number); err != nil {
		return err
	}
	if err := auditPreview(p.Unit, p.Record, p.TeamID, "ui.application.preview_stopped", number); err != nil {
		return err
	}
	p.Unit.Dispatch(handoff.Job{Class: `App\Events\ServiceStatusChanged`, Args: handoff.Args{"teamId": p.TeamID}})
	return resourcepage.RefreshPrimary(p, env)
}

func Delete(p *resources.Page) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("pullRequestId", "required|integer"))
	if err != nil {
		return nil, err
	}
	number := apiwrite.Int(in.Get("pullRequestId"))
	app, err := models.Of[models.Application](p.Record)
	if err != nil {
		return nil, err
	}
	preview, err := previews.Find(p.Unit, app, number)
	if err != nil {
		return nil, err
	}
	if preview == nil {
		return webshell.AnswerToast(p.Context, webshell.HtmlToast("error", "Preview not found."))
	}
	if err := models.Delete(p.Unit.Ctx, preview); err != nil {
		return nil, err
	}
	if err := auditPreview(p.Unit, p.Record, p.TeamID, "ui.application.preview_deleted", number); err != nil {
		return nil, err
	}
	p.Unit.Dispatch(handoff.Job{Class: `App\Jobs\DeleteResourceJob`, Args: handoff.Args{"resource": handoff.Model("ApplicationPreview", preview.ID)}})
	return webshell.AnswerToast(p.Context, webshell.HtmlToast("success", "Preview deletion started. It may take a few moments to complete."))
}

func SaveTag(p *resources.Page) (*webauth.Response, error) {
	in, err := resourcepage.Validate(p.Context, apiwrite.F("previewId", "required|integer"), apiwrite.F("dockerTag", apiwrite.RulesOf("dockerImageTagRules()")...))
	if err != nil {
		return nil, err
	}
	preview, err := findPreview(p, apiwrite.Int(in.Get("previewId")))
	if err != nil {
		return nil, err
	}
	if preview == nil {
		return resources.Error(p.Context, "Preview not found")
	}
	if err := saveTag(p, preview, in.Get("dockerTag")); err != nil {
		return nil, err
	}
	return resources.Success(p.Context, "Preview saved.<br><br>Do not forget to redeploy the preview to apply the changes.")
}
