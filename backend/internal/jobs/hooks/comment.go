package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/gitsource"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/phpvalue"
	"app/models"
)

func init() {
	live.Register("ApplicationPullRequestUpdateJob", commentJob)
}

// comment is the comment of one preview on its pull request.
type comment struct {
	application, preview int64
	status               string // ProcessStatus
	deployment           string
}

func commentJob(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Application handoff.ModelRef `json:"application"`
		Preview     handoff.ModelRef `json:"preview"`
		Status      string           `json:"status"`
		Deployment  *string          `json:"deployment_uuid"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	c := comment{application: args.Application.ID, preview: args.Preview.ID, status: args.Status}
	if args.Deployment != nil {
		c.deployment = *args.Deployment
	}
	// A queued job also finds a model in the trash.
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		app, err := models.Exists[models.Application](models.WithTrashed(u.Ctx), "id=$1", c.application)
		if err != nil {
			return err
		}
		preview, err := models.Exists[models.ApplicationPreview](models.WithTrashed(u.Ctx), "id=$1", c.preview)
		if err == nil && !(app && preview) {
			err = live.ErrMissingModel
		}
		return err
	})
	if err != nil {
		return err
	}
	updateComment(ctx, d, c)
	return ctx.Err()
}

// updateComment is ApplicationPullRequestUpdateJob::handle(). Like PHP it hides
// every error, because a deployment does not depend on the comment.
func updateComment(ctx context.Context, d *live.Deps, c comment) { _ = c.send(ctx, d) }

var errNoReply = errors.New("GitHub gave no comment ID")

func (c comment) send(ctx context.Context, d *live.Deps) error {
	var app *models.Application
	var preview *models.ApplicationPreview
	var body string
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if app, err = models.Find[models.Application](models.WithTrashed(u.Ctx), c.application); err != nil || app == nil {
			return err
		}
		if preview, err = c.find(u); err != nil || preview == nil || c.status == "closed" {
			return err
		}
		body, err = c.body(u, app, preview)
		return err
	})
	if err != nil || app == nil || preview == nil || app.SourceID == nil || phpvalue.OrEmpty(app.SourceType) != `App\Models\GithubApp` {
		return err // The GitHub API needs a GitHub App.
	}
	client := gitsource.ForJob(d.Write, d.HTTP, d.Remote.Cache)
	source, err := client.Github(ctx, *app.SourceID)
	if err != nil || source.Public {
		return err
	}
	issues := "/repos/" + gitsource.Slug(app.GitRepository) + "/issues/"
	stored := phpvalue.OrEmpty(preview.PullRequestIssueCommentID)
	comments := issues + "comments/" + stored
	if c.status == "closed" {
		_, _, err = client.GithubAPI(ctx, source, comments, "DELETE", nil, true, 0)
		return err
	}
	content := apiwrite.M("body", body)
	if apiwrite.Bool(stored) {
		data, _, err := client.GithubAPI(ctx, source, comments, "PATCH", content, false, 0)
		if err != nil || phpvalue.At(data, "message") != "Not Found" {
			return err
		}
	}
	data, _, err := client.GithubAPI(ctx, source, issues+strconv.FormatInt(preview.PullRequestID, 10)+"/comments", "POST", content, true, 0)
	if err != nil {
		return err
	}
	reply, _ := data.(*apiwrite.Map)
	if reply == nil || !reply.Has("id") {
		return errNoReply
	}
	return d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		preview, err := c.find(u)
		if err != nil || preview == nil {
			return err
		}
		return models.Update(u.Ctx, preview, apiwrite.M("pull_request_issue_comment_id", reply.Get("id")))
	})
}

func (c comment) find(u *apiwrite.Unit) (*models.ApplicationPreview, error) {
	return models.Find[models.ApplicationPreview](models.WithTrashed(u.Ctx), c.preview)
}

func (c comment) body(u *apiwrite.Unit, app *models.Application, preview *models.ApplicationPreview) (string, error) {
	path, err := page(u.Ctx, u.Tx, app)
	if err != nil {
		return "", err
	}
	instance, err := models.Find[models.InstanceSettings](u.Ctx, 0)
	if err != nil {
		return "", err
	}
	path = notify.BaseURL(instance) + path
	logs := path + "/deployment/" + c.deployment

	state, links := "", ""
	switch c.status {
	case "queued":
		state = "is queued. ⏳"
	case "in_progress":
		state = "is in progress. 🟡"
	case "finished":
		state, links = "is ready. 🟢", previewLinks(app, preview)
	case "error":
		state = "failed. 🔴"
	case "killed":
		state = "was killed. ⚫"
	case "cancelled":
		state = "was cancelled. 🚫"
	case "waiting_for_approval":
		state = "waits for approval. This pull request comes from a fork, so an admin must approve each commit in Coolify before it deploys. ✋"
	default:
		return "", errors.New("unknown process status")
	}
	scan, err := c.scan(u, logs)
	return "The preview deployment for **" + app.Name + "** " + state + "\n\n" + links + scan +
		"[Open Build Logs](" + logs + ") | [Open Application Logs](" + path + "/logs)\n\n\n" +
		"Last updated at: " + u.Now().Format(time.DateTime) + " CET", err
}

// scan is imageScanLine(). A comment can be public, so it has no counts or vulnerability IDs.
func (c comment) scan(u *apiwrite.Unit, logs string) (string, error) {
	if c.deployment == "" || c.deployment == "0" {
		return "", nil
	}
	stored, err := models.Pluck[models.ApplicationDeploymentQueue, *models.JSON](u.Ctx, "scan_gate_result", "id LIMIT 1", "deployment_uuid=$1 AND application_id=$2", c.deployment, strconv.FormatInt(c.application, 10))
	if err != nil || len(stored) == 0 || stored[0] == nil {
		return "", err
	}
	result, _ := stored[0].Decode().(*apiwrite.Map)
	outcome := ""
	switch {
	case result == nil:
		return "", nil
	case apiwrite.Bool(result.Get("blocked")):
		outcome = "blocked"
	case result.Get("scan_ran") == true:
		outcome = "passed"
	default:
		return "", nil
	}
	return "Image scan: " + outcome + ". [Open in Coolify](" + logs + ")\n\n", nil
}

func previewLinks(app *models.Application, preview *models.ApplicationPreview) string {
	if app.BuildPack != "dockercompose" {
		if domain := phpvalue.OrEmpty(preview.FQDN); domain != "" && domain != "0" {
			return "[Open Preview](" + domain + ") | "
		}
		return ""
	}
	var links []string
	stored, _ := apiwrite.Decode([]byte(phpvalue.OrEmpty(preview.DockerComposeDomains)))
	if domains, _ := stored.(*apiwrite.Map); domains != nil {
		for _, service := range domains.Keys() {
			if domain := firstDomain(phpvalue.At(domains.Get(service), "domain")); domain != "" && domain != "0" {
				links = append(links, "[Open "+service+"]("+domain+")")
			}
		}
	}
	if len(links) == 0 {
		return ""
	}
	return strings.Join(links, " | ") + " | "
}

// firstDomain reads a comma-separated list of domains.
func firstDomain(list any) string {
	domain, _, _ := strings.Cut(apiwrite.String(list), ",")
	return phpvalue.Trim(domain)
}
