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
	"app/internal/sqltext"
	"app/models"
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
	client     *gitsource.Client
	source     *gitsource.Github
	deployment *models.ApplicationDeploymentQueue
	app        *models.Application
	repository string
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
		if g.deployment, err = models.Find[models.ApplicationDeploymentQueue](u.Ctx, args.Deployment); err != nil || g.deployment == nil {
			return err
		}
		// A deleted application still needs its last status on GitHub.
		g.app, err = models.Find[models.Application](models.WithTrashed(u.Ctx), apiwrite.Int(g.deployment.ApplicationID))
		return err
	})
	if err != nil || g.app == nil || g.app.SourceID == nil || phpvalue.OrEmpty(g.app.SourceType) != `App\Models\GithubApp` {
		return err
	}
	if g.source, err = g.client.Github(ctx, *g.app.SourceID); err != nil {
		if gitsource.ErrNotFound(err) {
			return nil
		}
		return err
	}
	if g.source.Public || g.source.Deployments != "write" {
		return nil
	}
	// Inactive is the end state: a closed pull request must not show as deployed again.
	current := phpvalue.OrEmpty(g.deployment.GitHubDeploymentState)
	state := githubStates[g.deployment.Status]
	if args.Deactivate {
		state = "inactive"
	}
	if current == "inactive" || state == "" || state == current {
		return nil
	}

	g.repository = gitsource.Slug(g.app.GitRepository)
	id := int64(0)
	if stored := g.deployment.GitHubDeploymentID; stored != nil {
		id = *stored
	}
	if id == 0 {
		if state == "inactive" {
			// Keep the marker, so that a late sync does not create a GitHub Deployment.
			return g.save(ctx, "github_deployment_state", state)
		}
		// A failure without a worker never started, so GitHub does not know it.
		if state == "error" || state == "failure" && apiwrite.Blank(phpvalue.OrEmpty(g.deployment.HorizonJobWorker)) {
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
func (g githubDeployment) save(ctx context.Context, column sqltext.SQL, value any) error {
	_, err := g.DB.ExecContext(ctx, "UPDATE application_deployment_queues SET "+column+"=$2,updated_at=$3 WHERE id=$1", g.deployment.ID, value, g.Now().UTC().Format(time.DateTime))
	return err
}

func (g githubDeployment) call(ctx context.Context, endpoint, method string, data any) (any, error) {
	reply, _, err := g.client.GithubAPI(ctx, g.source, "repos/"+g.repository+"/"+endpoint, method, data, true, githubTimeout)
	return reply, err
}

func (g githubDeployment) create(ctx context.Context) (int64, error) {
	ref, err := g.ref(ctx)
	if err != nil {
		return 0, err
	}
	pr, environment, description := g.deployment.PullRequestID, g.app.Name, "Coolify deployment"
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
	return apiwrite.Int(phpvalue.At(reply, "id")), err
}

// ref is the head branch of a pull request only while it points to the deployed
// commit, because GitHub links a deployment to a pull request by the branch. A
// fork branch is not in the repository.
func (g githubDeployment) ref(ctx context.Context) (string, error) {
	commit := g.deployment.Commit
	if commit == "HEAD" || apiwrite.Blank(commit) {
		commit = ""
	}
	pr := g.deployment.PullRequestID
	if pr == 0 {
		if commit == "" {
			commit = g.app.GitBranch
		}
		return commit, nil
	}
	reply, err := g.call(ctx, fmt.Sprintf("pulls/%d", pr), "GET", nil)
	if err != nil {
		return "", err
	}
	branch, head := apiwrite.String(phpvalue.At(reply, "head", "ref")), apiwrite.String(phpvalue.At(reply, "head", "sha"))
	base := g.repository
	if name := phpvalue.At(reply, "base", "repo", "full_name"); name != nil {
		base = apiwrite.String(name)
	}
	if !apiwrite.Blank(branch) && strings.EqualFold(apiwrite.String(phpvalue.At(reply, "head", "repo", "full_name")), base) && (commit == "" || strings.EqualFold(commit, head)) {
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
		instance, err := models.Find[models.InstanceSettings](u.Ctx, 0)
		if err != nil {
			return err
		}
		status.Set("log_url", notify.BaseURL(instance)+path+"/deployment/"+g.deployment.DeploymentUUID)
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
	compose := g.app.BuildPack == "dockercompose"
	if pr := g.deployment.PullRequestID; pr != 0 {
		preview, err := models.First[models.ApplicationPreview](u.Ctx, "id", "application_id=$1 AND pull_request_id=$2", g.app.ID, pr)
		if err != nil || preview == nil {
			return "", err
		}
		if compose {
			return composeAddress(phpvalue.OrEmpty(preview.DockerComposeDomains)), nil
		}
		return firstDomain(phpvalue.OrEmpty(preview.FQDN)), nil
	}
	if compose {
		return composeAddress(phpvalue.OrEmpty(g.app.DockerComposeDomains)), nil
	}
	if labels := phpvalue.OrEmpty(g.app.CustomLabels); !apiwrite.Blank(labels) {
		settings, err := settingsOf(u, g.app.ID)
		if err != nil {
			return "", err
		}
		if settings != nil && !settings.IsContainerLabelReadonlyEnabled {
			if urls := dns.LabelURLs(labels); len(urls) > 0 {
				return urls[0], nil
			}
		}
	}
	for address := range strings.SplitSeq(phpvalue.OrEmpty(g.app.FQDN), ",") {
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
		if domain := phpvalue.At(domains.Get(service), "domain"); apiwrite.Bool(domain) {
			return firstDomain(domain)
		}
	}
	return ""
}
