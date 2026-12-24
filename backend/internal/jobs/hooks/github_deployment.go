package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/dns"
	"app/internal/gitsource"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/phpvalue"
)

const (
	githubTimeout = 10 * time.Second // A slow GitHub must not hold a queue worker.
	lockExpires   = 2 * time.Minute
)

func init() {
	live.Register("SyncGithubDeploymentJob", syncDeployment, live.Options{
		MaxExceptions: 3, Backoff: []time.Duration{10 * time.Second}, Timeout: 100 * time.Second,
		// Waits for the lock are not counted as attempts.
		RetryUntil: lockExpires + time.Minute,
		Overlap: &live.Overlap{ExpireAfter: lockExpires, Release: true, ReleaseAfter: 5 * time.Second, Key: func(_ context.Context, _ *live.Deps, raw json.RawMessage) (string, error) {
			var args syncArgs
			err := json.Unmarshal(raw, &args)
			return "github-deployment:" + strconv.FormatInt(args.Deployment, 10), err
		}},
		Failed: func(_ context.Context, _ *live.Deps, raw json.RawMessage, _ error) error {
			var args syncArgs
			err := json.Unmarshal(raw, &args)
			log.Printf("cannot sync the GitHub deployment of deployment %d", args.Deployment)
			return err
		},
	})
}

type syncArgs struct {
	Deployment int64 `json:"deploymentQueueId"`
	Deactivate bool  `json:"deactivate"`
}

// githubDeployment mirrors one deployment to a GitHub Deployment.
type githubDeployment struct {
	*live.Deps
	client          *gitsource.Client
	source          *gitsource.Github
	deployment, app *apiwrite.Record
	repository      string
}

var githubStates = map[string]string{"in_progress": "in_progress", "finished": "success", "failed": "failure", "cancelled-by-user": "error"}

var stateTexts = map[string]string{
	"in_progress": "Deploying with Coolify.", "success": "Deployed with Coolify.", "failure": "The Coolify deployment failed.",
	"error": "The Coolify deployment was cancelled.", "inactive": "The pull request was closed.",
}

func syncDeployment(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args syncArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	g := githubDeployment{Deps: d, client: gitsource.ForJob(d.Write, d.HTTP, d.Remote.Cache)}
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if g.deployment, err = first(u.List("application_deployment_queue", "id", "id=$1", args.Deployment)); err != nil || g.deployment == nil {
			return err
		}
		// A deleted application still needs its last status on GitHub.
		g.app, err = first(u.ListTrashed("application", "id", "id=$1", apiwrite.Int(g.deployment.Raw("application_id"))))
		return err
	})
	if err != nil || g.app == nil || g.app.Raw("source_id") == nil || g.app.Text("source_type") != `App\Models\GithubApp` {
		return err
	}
	if g.source, err = g.client.Github(ctx, apiwrite.Int(g.app.Raw("source_id"))); err != nil {
		if gitsource.ErrNotFound(err) {
			return nil
		}
		return err
	}
	if g.source.Public || g.source.Deployments != "write" {
		return nil
	}
	// Inactive is the end state: a closed pull request must not show as deployed again.
	current := g.deployment.Text("github_deployment_state")
	state := githubStates[g.deployment.Text("status")]
	if args.Deactivate {
		state = "inactive"
	}
	if current == "inactive" || state == "" || state == current {
		return nil
	}

	g.repository = gitsource.Slug(g.app.Text("git_repository"))
	id := apiwrite.Int(g.deployment.Raw("github_deployment_id"))
	if id == 0 {
		if state == "inactive" {
			// Keep the marker, so that a late sync does not create a GitHub Deployment.
			return g.save(ctx, "github_deployment_state", state)
		}
		// A failure without a worker never started, so GitHub does not know it.
		if state == "error" || state == "failure" && apiwrite.Blank(g.deployment.Raw("horizon_job_worker")) {
			return nil
		}
		if id, err = g.create(ctx); err != nil {
			return err
		}
		if err := g.save(ctx, "github_deployment_id", id); err != nil {
			return err
		}
	}
	status, err := g.status(ctx, state)
	if err != nil {
		return err
	}
	if _, err := g.call(ctx, fmt.Sprintf("deployments/%d/statuses", id), "POST", status); err != nil {
		return err
	}
	return g.save(ctx, "github_deployment_state", state)
}

// save updates the row without model events.
func (g githubDeployment) save(ctx context.Context, column string, value any) error {
	_, err := g.DB.ExecContext(ctx, "UPDATE application_deployment_queues SET "+column+"=$2,updated_at=$3 WHERE id=$1", g.deployment.ID(), value, g.Now().UTC().Format(time.DateTime))
	return err
}

func (g githubDeployment) call(ctx context.Context, endpoint, method string, data any) (any, error) {
	reply, _, err := g.client.GithubAPI(ctx, g.source, "repos/"+g.repository+"/"+endpoint, method, data, true, githubTimeout)
	return reply, err
}

func (g githubDeployment) pullRequest() int64 {
	return apiwrite.Int(g.deployment.Raw("pull_request_id"))
}

func (g githubDeployment) create(ctx context.Context) (int64, error) {
	ref, err := g.ref(ctx)
	if err != nil {
		return 0, err
	}
	pr, environment, description := g.pullRequest(), g.app.Text("name"), "Coolify deployment"
	if pr != 0 {
		environment += " (preview)"
		description = fmt.Sprintf("Coolify preview for PR #%d", pr)
	}
	reply, err := g.call(ctx, "deployments", "POST", apiwrite.M(
		"ref", ref, "environment", phpvalue.Limit(environment, 255), "description", phpvalue.Limit(description, 140),
		// GitHub would merge the default branch into the ref, or wait for all commit checks.
		"auto_merge", false, "required_contexts", []any{},
		"transient_environment", pr != 0, "production_environment", pr == 0,
	))
	return apiwrite.Int(member(reply, "id")), err
}

// ref is the head branch of a pull request only while it points to the deployed
// commit, because GitHub links a deployment to a pull request by the branch. A
// fork branch is not in the repository.
func (g githubDeployment) ref(ctx context.Context) (string, error) {
	commit := g.deployment.Text("commit")
	if commit == "HEAD" || apiwrite.Blank(commit) {
		commit = ""
	}
	pr := g.pullRequest()
	if pr == 0 {
		if commit == "" {
			commit = g.app.Text("git_branch")
		}
		return commit, nil
	}
	reply, err := g.call(ctx, fmt.Sprintf("pulls/%d", pr), "GET", nil)
	if err != nil {
		return "", err
	}
	branch, head := apiwrite.String(member(reply, "head", "ref")), apiwrite.String(member(reply, "head", "sha"))
	base := g.repository
	if name := member(reply, "base", "repo", "full_name"); name != nil {
		base = apiwrite.String(name)
	}
	if !apiwrite.Blank(branch) && strings.EqualFold(apiwrite.String(member(reply, "head", "repo", "full_name")), base) && (commit == "" || strings.EqualFold(commit, head)) {
		return branch, nil
	}
	if commit == "" {
		commit = head
	}
	return commit, nil
}

func (g githubDeployment) status(ctx context.Context, state string) (*apiwrite.Map, error) {
	status := apiwrite.M("state", state, "description", stateTexts[state])
	err := g.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		path, err := page(ctx, u.Tx, g.app)
		if err != nil {
			return err
		}
		instance, err := first(u.List("instance_settings", "id", "id=0"))
		if err != nil {
			return err
		}
		status.Set("log_url", notify.BaseURL(instance)+path+"/deployment/"+g.deployment.Text("deployment_uuid"))
		if state != "success" {
			return nil
		}
		address, err := g.address(u)
		if strings.HasPrefix(address, "http://") || strings.HasPrefix(address, "https://") {
			status.Set("environment_url", address)
		}
		return err
	})
	return status, err
}

// address is the first public URL of the deployed application or preview.
func (g githubDeployment) address(u *apiwrite.Unit) (string, error) {
	owner := g.app
	if pr := g.pullRequest(); pr != 0 {
		preview, err := first(u.List("application_preview", "id", "application_id=$1 AND pull_request_id=$2", g.app.ID(), pr))
		if err != nil || preview == nil {
			return "", err
		}
		owner = preview
	}
	if g.app.Raw("build_pack") == "dockercompose" {
		return composeAddress(owner.Text("docker_compose_domains")), nil
	}
	if owner == g.app && !apiwrite.Blank(g.app.Raw("custom_labels")) {
		settings, err := first(u.List("application_setting", "id", "application_id=$1", g.app.ID()))
		if err != nil {
			return "", err
		}
		if settings != nil && settings.Get("is_container_label_readonly_enabled") == false {
			if urls := dns.LabelURLs(g.app.Text("custom_labels")); len(urls) > 0 {
				return urls[0], nil
			}
		}
	}
	if owner != g.app {
		return firstDomain(owner.Raw("fqdn")), nil
	}
	for address := range strings.SplitSeq(g.app.Text("fqdn"), ",") {
		if address = phpvalue.Trim(address); address != "" && address != "0" {
			return address, nil
		}
	}
	return "", nil
}

func composeAddress(stored string) string {
	decoded, _ := apiwrite.Decode([]byte(stored))
	domains, _ := decoded.(*apiwrite.Map)
	if domains == nil {
		return ""
	}
	for _, service := range domains.Keys() {
		if domain := member(domains.Get(service), "domain"); apiwrite.Bool(domain) {
			return firstDomain(domain)
		}
	}
	return ""
}
