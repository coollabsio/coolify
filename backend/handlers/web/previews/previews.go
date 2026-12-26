package previews

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"app/handlers/web/support"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/deployqueue"
	"app/internal/gitsource"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/outbound"
	"app/internal/previews"
	"app/internal/webauth"
	"app/internal/webplace"
	"app/internal/webresource"
)

func init() {
	webresource.AddSection(webresource.Section{Routes: []string{"project.application.preview-deployments"}, Component: "PreviewDeployments", Props: previewsProps})
	for name, action := range map[string]struct {
		ability string
		run     func(*webresource.Page) (*webauth.Response, error)
	}{
		"settings": {"update", SaveSettings}, "fork-approval": {"update", SaveForkApproval}, "approve": {"", ApproveCommit},
		"template": {"update", SaveTemplate}, "pull-requests": {"update", LoadPullRequests}, "add": {"", Add},
		"deploy": {"deploy", Deploy}, "manual": {"deploy", DeployManually}, "stop": {"deploy", Stop}, "delete": {"delete", Delete},
		"docker-tag": {"update", SaveTag}, "domains": {"", ChangeDomains},
	} {
		webresource.AddAction(support.OnlyApplication, "preview-deployments."+name, webresource.Action(action.ability, action.run))
	}
}

func auditPreview(u *apiwrite.Unit, app *apiwrite.Record, team int64, event string, pullRequest any, more ...any) error {
	return u.Audit(event, apiwrite.M(append([]any{"team_id", team, "application_uuid", app.UUID(), "application_name", app.Get("name"), "pull_request_id", pullRequest}, more...)...))
}

func previewsProps(p *webresource.Page) (inertia.Props, error) {
	app := support.Of(p)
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
	or := func(field string, fallback bool) bool {
		if settings.Raw(field) == nil {
			return fallback
		}
		return apiwrite.Bool(settings.Raw(field))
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
	list, err := p.Unit.List("application_preview", "pull_request_id DESC", "application_id=$1", p.Record.ID())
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
		server = primary.Text("name")
	}
	urls := inertia.Props{}
	for _, pair := range [][2]string{{"settings", "settings"}, {"forkApproval", "fork-approval"}, {"approve", "approve"}, {"template", "template"}, {"pullRequests", "pull-requests"},
		{"add", "add"}, {"deploy", "deploy"}, {"manual", "manual"}, {"stop", "stop"}, {"delete", "delete"}, {"dockerTag", "docker-tag"}, {"domains", "domains"}} {
		urls = append(urls, inertia.P(pair[0], p.Link("preview-deployments."+pair[1]))...)
	}
	return inertia.P("canUpdate", allowed["update"], "canDeploy", allowed["deploy"], "canDelete", allowed["delete"], "gitBased", gitsource.GitBased(p.Record),
		"isGithubAppSource", isGithubSource(p.Record), "buildPack", p.Record.Get("build_pack"), "isPreviewDeploymentsEnabled", or("is_preview_deployments_enabled", false),
		"isPrDeploymentsPublicEnabled", or("is_pr_deployments_public_enabled", false), "isPrDeploymentsPublicApprovalRequired", or("is_pr_deployments_public_approval_required", true),
		"useProductionValuesInPreviews", or("use_production_values_in_previews", true), "previewUrlTemplate", template, "previewServerName", server,
		"forceHttps", settings.Get("is_force_https_enabled"), "previews", rows, "urls", urls), nil
}

func isGithubSource(app *apiwrite.Record) bool {
	return app.Text("source_type") == `App\Models\GithubApp` && app.Raw("source_id") != nil
}

func httpURL(text string) bool {
	return strings.HasPrefix(text, "https://") || strings.HasPrefix(text, "http://")
}

func previewProps(p *webresource.Page, settings, preview *apiwrite.Record) (inertia.Props, error) {
	editor, err := newPreviewEditor(p, preview)
	if err != nil {
		return nil, err
	}
	number, status := apiwrite.String(preview.Raw("pull_request_id")), preview.Text("status")
	var page, limit any
	if url := preview.Text("pull_request_html_url"); httpURL(url) {
		page = url
	}
	stopped := strings.HasPrefix(status, "exited")
	if stopped && preview.Raw("restart_limit_reached") == true {
		most := preview.Raw("max_restart_count")
		if own := p.Record.Raw("max_restart_count"); own != nil {
			most = own
		}
		limit = max(apiwrite.Int(preview.Raw("restart_count")), apiwrite.Int(most))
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
	approval, err := approvalProps(p, settings, preview)
	if err != nil {
		return nil, err
	}
	return inertia.P("id", preview.ID(), "pullRequestId", preview.Get("pull_request_id"), "status", status, "isStopped", stopped, "fqdn", preview.Get("fqdn"),
		"pullRequestHtmlUrl", page, "restartLimitCount", limit, "dockerTag", preview.Get("docker_registry_image_tag"),
		"deploymentLogsUrl", p.Link("deployment.index")+"?pull_request_id="+number, "runtimeLogsUrl", p.Link("logs")+"?pull_request_id="+number,
		"isCompose", editor.isCompose(), "composeServices", services, "domains", domains, "approval", approval), nil
}

func approvalProps(p *webresource.Page, settings, preview *apiwrite.Record) (any, error) {
	required := !apiwrite.Bool(settings.Raw("is_pr_deployments_public_enabled")) || apiwrite.Bool(settings.Raw("is_pr_deployments_public_approval_required"))
	switch pending := preview.Text("pending_approval_commit"); {
	case !apiwrite.Blank(pending) && required:
		return inertia.P("state", "waiting", "commit", pending, "commitUrl", pendingURL(preview.Text("pull_request_html_url"), pending),
			"isForkPullRequest", preview.Get("is_fork_pull_request"), "canApprove", p.CanIgnoringFile()), nil
	case !apiwrite.Blank(pending):
		return inertia.P("state", "waited", "commit", pending), nil
	case support.Filled(preview, "approved_commit"):
		return inertia.P("state", "approved", "commit", preview.Text("approved_commit")), nil
	}
	return nil, nil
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

func changeSettings(p *webresource.Page, pairs ...any) (*webauth.Response, error) {
	settings, err := support.Of(p).Settings(p.Unit)
	if err != nil {
		return nil, err
	}
	for i := 0; i < len(pairs); i += 2 {
		if err := settings.Set(pairs[i].(string), pairs[i+1]); err != nil {
			return nil, err
		}
	}
	if err := support.SaveSettings(p.Unit, support.Of(p), settings); err != nil {
		return nil, err
	}
	return webresource.Success(p.Context, "Settings saved.")
}

func SaveSettings(p *webresource.Page) (*webauth.Response, error) {
	in, err := support.Validate(p.Context, apiwrite.F("isPreviewDeploymentsEnabled", "required|boolean"), apiwrite.F("isPrDeploymentsPublicEnabled", "required|boolean"),
		apiwrite.F("useProductionValuesInPreviews", "required|boolean"))
	if err != nil {
		return nil, err
	}
	return changeSettings(p, "is_preview_deployments_enabled", in.Boolean("isPreviewDeploymentsEnabled", false),
		"is_pr_deployments_public_enabled", in.Boolean("isPrDeploymentsPublicEnabled", false), "use_production_values_in_previews", in.Boolean("useProductionValuesInPreviews", false))
}

func SaveForkApproval(p *webresource.Page) (*webauth.Response, error) {
	in, err := support.Validate(p.Context, apiwrite.F("isPrDeploymentsPublicApprovalRequired", "required|boolean"))
	if err != nil {
		return nil, err
	}
	return changeSettings(p, "is_pr_deployments_public_approval_required", in.Boolean("isPrDeploymentsPublicApprovalRequired", false))
}

func confirmation(p *webresource.Page, kind, title, description string) (*webauth.Response, error) {
	return p.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", kind, "title", title, "description", description)))
}

// findPreview gives the preview of this application, or nil.
func findPreview(p *webresource.Page, id int64) (*apiwrite.Record, error) {
	return webplace.First(p.Unit, "application_preview", "id", "id=$1 AND application_id=$2", id, p.Record.ID())
}

func ApproveCommit(p *webresource.Page) (*webauth.Response, error) {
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
	in, err := support.Validate(p.Context, apiwrite.F("commit", "required|string"))
	if err != nil {
		return nil, err
	}
	commit := in.Text("commit")
	current, err := p.Unit.Load("application_preview", "id=$1", preview.ID()) // Locks the row.
	if err != nil {
		return nil, err
	}
	changed := func() (*webauth.Response, error) {
		return confirmation(p, "error", "Error", "The pull request changed. Review the new commit and approve it again.")
	}
	if current == nil {
		return changed()
	}
	switch pending := current.Text("pending_approval_commit"); {
	case !apiwrite.Blank(pending) && pending == commit:
		for _, pair := range [][2]any{{"approved_commit", commit}, {"approved_at", p.Unit.Now()}, {"pending_approval_commit", nil}} {
			if err := current.Set(pair[0].(string), pair[1]); err != nil {
				return nil, err
			}
		}
		if err := p.Unit.Save(current); err != nil {
			return nil, err
		}
		if err := p.Unit.Audit("ui.application.preview_commit_approved", apiwrite.M("team_id", p.TeamID, "application_uuid", p.Record.UUID(),
			"pull_request_id", current.Get("pull_request_id"), "commit", commit)); err != nil {
			return nil, err
		}
	case !apiwrite.Blank(pending) || apiwrite.Blank(current.Text("approved_commit")) || current.Text("approved_commit") != commit:
		return changed()
	}
	result, uuid, err := queuePreview(p, deployqueue.Request{PullRequest: apiwrite.Int(current.Raw("pull_request_id")), Commit: commit, GitType: current.Get("git_type")})
	if err != nil {
		text, ok := support.Refusal(err)
		if !ok {
			return nil, err
		}
		return confirmation(p, "error", "Error", support.E(text))
	}
	switch result.Status {
	case deployqueue.StatusFull:
		return confirmation(p, "error", "Deployment queue full", support.E(result.Message))
	case deployqueue.StatusSkipped:
		return confirmation(p, "success", "Deployment skipped", support.E(result.Message))
	}
	return p.JSON(http.StatusOK, inertia.P("redirect", support.DeploymentURL(p.Context, support.Of(p), uuid)))
}

func queuePreview(p *webresource.Page, r deployqueue.Request) (deployqueue.Result, string, error) {
	uuid, err := apiwrite.NewPublicID()
	if err != nil {
		return deployqueue.Result{}, "", err
	}
	r.Application, r.UUID = p.Record, uuid
	result, err := deployqueue.Queue(p.Unit, r)
	return result, uuid, err
}

func SaveTemplate(p *webresource.Page) (*webauth.Response, error) {
	template := "{{pr_id}}.{{domain}}"
	if !p.Form().Boolean("reset", false) {
		in, err := support.Validate(p.Context, apiwrite.F("previewUrlTemplate", "required|string"))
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
	return support.Answer(p.Context, inertia.P("saved", true), support.Success("Preview url template updated."))
}

// github calls the API of the GitHub App of the application. The open transaction ends first.
func github(p *webresource.Page, endpoint string) (body any, remaining string, err error) {
	if err := p.Unit.Commit(); err != nil {
		return nil, "", err
	}
	client, err := gitsource.ForCall(support.CallOf(p))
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
	return support.Shown(err)
}

func LoadPullRequests(p *webresource.Page) (*webauth.Response, error) {
	refused := func(message string) (*webauth.Response, error) {
		return support.Answer(p.Context, inertia.P("rateLimitRemaining", 0), support.Failure(support.E(message)))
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
func githubSource(p *webresource.Page) (bool, error) {
	if !isGithubSource(p.Record) {
		return false, nil
	}
	return p.Unit.Exists("github_apps WHERE id=$1", p.Record.Raw("source_id"))
}

// fromRepository tells whether the branch of the pull request is in the repository of the application. It is false when
// GitHub does not answer.
func fromRepository(p *webresource.Page, number int64) (bool, error) {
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

// check is AddApplicationPreview::validateInput().
func (in previewInput) check() error {
	form := apiwrite.Input{Map: apiwrite.M("pull_request_html_url", in.url, "docker_registry_image_tag", in.tag)}
	errs := form.Validate(nil, apiwrite.F("pull_request_html_url", "nullable", "url:http,https", "max:2048"),
		apiwrite.F("docker_registry_image_tag", apiwrite.RulesOf("dockerImageTagRules()")...))
	if errs.Any() {
		return &gitsource.Error{Message: errs.First()}
	}
	return nil
}

func (in previewInput) hasTag() bool { return in.tag != nil && in.tag != "" }

func Add(p *webresource.Page) (*webauth.Response, error) {
	deploy := p.Form().Boolean("deploy", false)
	if deploy {
		if err := p.Authorize("deploy"); err != nil {
			return nil, err
		}
	}
	if err := p.Authorize("update"); err != nil {
		return nil, err
	}
	in, err := support.Validate(p.Context, apiwrite.F("pullRequestId", "required|integer"), apiwrite.F("htmlUrl", "nullable|string"), apiwrite.F("dockerTag", "nullable|string"))
	if err != nil {
		return nil, err
	}
	return addAndDeploy(p, previewInput{apiwrite.Int(in.Get("pullRequestId")), in.Get("htmlUrl"), in.Get("dockerTag")}, deploy)
}

func addAndDeploy(p *webresource.Page, in previewInput, deploy bool) (*webauth.Response, error) {
	var toasts []support.Toast
	if err := createPreview(p, in); err != nil {
		text, ok := githubMessage(err)
		if !ok {
			text, ok = support.Refusal(err)
		}
		if !ok {
			return nil, err
		}
		toasts = append(toasts, support.Failure(support.E(text)))
	} else if p.Record.Text("build_pack") != "dockercompose" {
		toasts = append(toasts, support.Success("Preview added."))
	}
	if !deploy {
		return support.Answer(p.Context, nil, toasts...)
	}
	return deployPullRequest(p, in, false, toasts)
}

// createPreview is AddApplicationPreview.
func createPreview(p *webresource.Page, in previewInput) error {
	if err := in.check(); err != nil {
		return err
	}
	build := p.Record.Text("build_pack")
	preview, err := previews.Find(p.Unit, p.Record, in.number)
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
			if err := preview.Set("is_same_repository", same); err != nil {
				return err
			}
			if err := p.Unit.Save(preview); err != nil {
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
	return previews.GenerateDomain(p.Unit, p.Record, preview, options)
}

func openPreview(p *webresource.Page, in previewInput, withTag bool) (*apiwrite.Record, error) {
	values := apiwrite.M("application_id", p.Record.ID(), "pull_request_id", in.number, "pull_request_html_url", apiwrite.String(in.url))
	if withTag {
		values.Set("docker_registry_image_tag", in.tag)
	}
	preview, err := p.Unit.Create("application_preview", values)
	if err != nil {
		return nil, err
	}
	return preview, auditPreview(p.Unit, p.Record, p.TeamID, "ui.application.preview_created", in.number)
}

func saveTag(p *webresource.Page, preview *apiwrite.Record, tag any) error {
	if err := preview.Set("docker_registry_image_tag", tag); err != nil {
		return err
	}
	changed := slices.Contains(preview.Dirty(), "docker_registry_image_tag")
	if err := p.Unit.Save(preview); err != nil || !changed {
		return err
	}
	return auditPreview(p.Unit, p.Record, p.TeamID, "ui.application.preview_updated", preview.Get("pull_request_id"), "changed_fields", []any{"docker_registry_image_tag"})
}

func Deploy(p *webresource.Page) (*webauth.Response, error) {
	in, err := support.Validate(p.Context, apiwrite.F("pullRequestId", "required|integer"), apiwrite.F("forceRebuild", "boolean"))
	if err != nil {
		return nil, err
	}
	return deployPullRequest(p, previewInput{number: apiwrite.Int(in.Get("pullRequestId"))}, in.Boolean("forceRebuild", false), nil)
}

// deployPullRequest is DeployApplicationPreview. The caller checked the ability update when in has a URL or a tag.
func deployPullRequest(p *webresource.Page, in previewInput, force bool, toasts []support.Toast) (*webauth.Response, error) {
	refused := func(err error) (*webauth.Response, error) {
		text, ok := githubMessage(err)
		if !ok {
			if text, ok = support.Refusal(err); !ok {
				return nil, err
			}
		}
		return support.Answer(p.Context, nil, append(toasts, support.Failure(support.E(text)))...)
	}
	if err := in.check(); err != nil {
		return refused(err)
	}
	isImage := p.Record.Text("build_pack") == "dockerimage"
	preview, err := previews.Find(p.Unit, p.Record, in.number)
	if err != nil {
		return nil, err
	}
	if preview == nil && (in.url != nil || isImage && in.hasTag()) {
		if preview, err = openPreview(p, in, true); err != nil {
			return refused(err)
		}
	}
	if preview != nil && isImage && in.hasTag() && in.tag != preview.Get("docker_registry_image_tag") {
		if err := saveTag(p, preview, in.tag); err != nil {
			return nil, err
		}
	}
	request := deployqueue.Request{PullRequest: in.number, Force: force}
	if preview != nil {
		if request.GitType = preview.Get("git_type"); isImage {
			request.ImageTag = preview.Get("docker_registry_image_tag")
		}
	}
	result, uuid, err := queuePreview(p, request)
	if err != nil {
		return refused(err)
	}
	switch result.Status {
	case deployqueue.StatusFull:
		return support.Answer(p.Context, nil, append(toasts, support.Toast{Type: "error", Title: "Deployment queue full", Text: support.E(result.Message)})...)
	case deployqueue.StatusSkipped:
		return support.Answer(p.Context, nil, append(toasts, support.Toast{Type: "success", Title: "Deployment skipped", Text: support.E(result.Message)})...)
	}
	return support.Answer(p.Context, inertia.P("redirect", support.DeploymentURL(p.Context, support.Of(p), uuid)), toasts...)
}

func DeployManually(p *webresource.Page) (*webauth.Response, error) {
	trimmed := func(field string) any {
		if value := p.Form().Get(field); !apiwrite.Blank(value) {
			return php.TrimSpace(apiwrite.String(value))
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
		return webresource.Error(p.Context, "Manual Docker Image previews are only available for Docker Image applications.")
	}
	if number == nil || tag == nil {
		return webresource.Error(p.Context, "Both pull request id and docker tag are required.")
	}
	if err := p.Authorize("update"); err != nil {
		return nil, err
	}
	return addAndDeploy(p, previewInput{number: apiwrite.Int(number), tag: tag}, true)
}

func Stop(p *webresource.Page) (*webauth.Response, error) {
	in, err := support.Validate(p.Context, apiwrite.F("pullRequestId", "required|integer"))
	if err != nil {
		return nil, err
	}
	number := apiwrite.Int(in.Get("pullRequestId"))
	if err := stopPullRequest(p, number); err != nil {
		text, ok := support.Shown(err)
		if !ok {
			return nil, err
		}
		return confirmation(p, "error", "Error", text)
	}
	return confirmation(p, "success", "Success", "Preview Deployment stopped.")
}

// stopPullRequest is StopApplicationPreviewDeployment.
func stopPullRequest(p *webresource.Page, number int64) error {
	env, err := support.Environment(p.Context)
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
	return support.RefreshPrimary(p, env)
}

func Delete(p *webresource.Page) (*webauth.Response, error) {
	in, err := support.Validate(p.Context, apiwrite.F("pullRequestId", "required|integer"))
	if err != nil {
		return nil, err
	}
	number := apiwrite.Int(in.Get("pullRequestId"))
	preview, err := previews.Find(p.Unit, p.Record, number)
	if err != nil {
		return nil, err
	}
	if preview == nil {
		return confirmation(p, "error", "Error", "Preview not found.")
	}
	if err := p.Unit.Delete(preview); err != nil {
		return nil, err
	}
	if err := auditPreview(p.Unit, p.Record, p.TeamID, "ui.application.preview_deleted", number); err != nil {
		return nil, err
	}
	p.Unit.Dispatch(handoff.Job{Class: `App\Jobs\DeleteResourceJob`, Args: handoff.Args{"resource": handoff.Model("ApplicationPreview", preview.ID())}})
	return confirmation(p, "success", "Success", "Preview deletion started. It may take a few moments to complete.")
}

func SaveTag(p *webresource.Page) (*webauth.Response, error) {
	in, err := support.Validate(p.Context, apiwrite.F("previewId", "required|integer"), apiwrite.F("dockerTag", apiwrite.RulesOf("dockerImageTagRules()")...))
	if err != nil {
		return nil, err
	}
	preview, err := findPreview(p, apiwrite.Int(in.Get("previewId")))
	if err != nil {
		return nil, err
	}
	if preview == nil {
		return webresource.Error(p.Context, "Preview not found")
	}
	if err := saveTag(p, preview, in.Get("dockerTag")); err != nil {
		return nil, err
	}
	return webresource.Success(p.Context, "Preview saved.<br><br>Do not forget to redeploy the preview to apply the changes.")
}
