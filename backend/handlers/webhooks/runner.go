package webhooks

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/gitevents"
	"app/internal/gitsource"
	"app/internal/handoff"
	"app/internal/phpvalue"
	"app/models"
)

// ProvisionGithubRunnerJob::MAX_ATTEMPTS.
const maxProvisionAttempts = 3

var (
	occupying = []string{"provisioning", "idle", "running"}
	// GithubRunnerContainer::PULL_REQUEST_EVENTS.
	pullRequestEvents = []string{"pull_request", "pull_request_target", "pull_request_review", "pull_request_review_comment"}
	// GithubRunnerConfig::DEFAULT_LABELS.
	defaultLabels = []string{"self-hosted", "linux"}
)

// limited is limitRunnerColumn(): the text for a varchar(255) column.
func limited(value any) any {
	if value == nil || phpvalue.IsArray(value) {
		return nil
	}
	runes := []rune(apiwrite.String(value))
	return string(runes[:min(len(runes), 255)])
}

// workflowJob is handleWorkflowJob(): GitHub asks for Actions runners. It can
// give a job to any idle runner with matching labels, so progress is matched by
// the name of the runner.
func (d *delivery) workflowJob(source *models.GithubApp) (*apiwrite.Response, error) {
	p := d.payload
	job := apiwrite.Int(p.get("workflow_job.id"))
	if job <= 0 {
		return say("Nothing to do. No workflow job found.")
	}
	// Other accounts can install a public app. Only its own installation may use the runners.
	own, installation := source.InstallationID, p.get("installation.id")
	if own == nil || !gitevents.IsNumeric(installation) || apiwrite.Int(installation) != *own {
		return say("Nothing to do. The job belongs to another installation of the GitHub App.")
	}
	details := apiwrite.M("workflow_job_id", job)
	set := func(column string, value any) {
		if !apiwrite.Blank(value) {
			details.Set(column, value)
		}
	}
	// A cut URL would be a broken link.
	if link := gitevents.Text(p.get("workflow_job.html_url")); len([]rune(link)) <= 255 {
		set("workflow_job_html_url", link)
	}
	set("workflow_name", limited(p.get("workflow_job.workflow_name")))
	set("job_name", limited(p.get("workflow_job.name")))
	set("repository_full_name", limited(p.get("repository.full_name")))

	action := p.get("action")
	if action == "queued" {
		return d.queueRunner(source, job, details)
	}
	var execution *models.GithubRunnerExecution
	if name := apiwrite.String(p.get("workflow_job.runner_name")); !apiwrite.Blank(name) {
		found, err := models.List[models.GithubRunnerExecution](d.Ctx, "id", "github_app_id=$1 AND runner_name=$2", source.ID, name)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			execution = found[0]
		}
	}
	// The completed hook can arrive before the in_progress hook.
	if (action == "in_progress" || action == "completed") && execution != nil && waitsForJob(execution) {
		replacement, err := d.assignJob(execution, job, details)
		if err != nil {
			return nil, err
		}
		if replacement != nil {
			d.provision(replacement)
		}
		if action == "in_progress" {
			return say("Runner marked running.")
		}
	}
	if action != "completed" {
		return say("Nothing to do.")
	}
	if execution == nil {
		// The job ended without a Coolify runner, so its queued runner is not needed anymore.
		waiting, err := models.List[models.GithubRunnerExecution](d.Ctx, "id", "github_app_id=$1 AND trigger_workflow_job_id=$2 AND status='queued'", source.ID, job)
		if err != nil {
			return nil, err
		}
		if len(waiting) > 0 {
			if err := d.finishRunner(waiting[0], "cancelled", "The job ended before a runner started."); err != nil {
				return nil, err
			}
		}
		return say("Queued runner cancelled.")
	}
	changes := merged(details, apiwrite.M("conclusion", limited(p.get("workflow_job.conclusion"))))
	if err := models.Update(d.Ctx, execution, changes); err != nil {
		return nil, err
	}
	// A run that Coolify cancelled after the runner container failed stays failed.
	status := execution.Status
	if status == "queued" || slices.Contains(occupying, status) || status == "failed" && (execution.Conclusion == nil || *execution.Conclusion != "cancelled") {
		if err := d.finishRunner(execution, "completed", nil); err != nil {
			return nil, err
		}
		d.Dispatch(handoff.Job{Class: `App\Jobs\CleanupGithubRunnerJob`, Args: handoff.Args{"executionId": execution.ID}})
	}
	return say("Runner cleanup queued.")
}

func waitsForJob(execution *models.GithubRunnerExecution) bool {
	return execution.Status == "provisioning" || execution.Status == "idle"
}

func merged(maps ...*apiwrite.Map) *apiwrite.Map {
	out := apiwrite.M()
	for _, m := range maps {
		for _, key := range m.Keys() {
			out.Set(key, m.Get(key))
		}
	}
	return out
}

func (d *delivery) provision(execution *models.GithubRunnerExecution) {
	d.Dispatch(handoff.Job{Class: `App\Jobs\ProvisionGithubRunnerJob`, Args: handoff.Args{"executionId": execution.ID}})
}

func (d *delivery) finishRunner(execution *models.GithubRunnerExecution, status string, message any) error {
	changes := apiwrite.M("status", status, "error_message", message)
	if execution.CompletedAt == nil {
		changes.Set("completed_at", d.Now())
	}
	return models.Update(d.Ctx, execution, changes)
}

// configsFor lists the enabled runner configurations that match the labels of a job.
func (d *delivery) configsFor(source any, labels []any) ([]*models.GithubRunnerConfig, error) {
	configs, err := models.List[models.GithubRunnerConfig](d.Ctx, "id", "github_app_id=$1 AND is_enabled", source)
	if err != nil {
		return nil, err
	}
	matched := configs[:0]
	for _, cfg := range configs {
		server, err := models.Find[models.Server](d.Ctx, cfg.ServerID)
		if err != nil {
			return nil, err
		}
		if server != nil && matchesLabels(cfg, labels, models.RunnerArchitecture(server.ServerMetadata)) {
			matched = append(matched, cfg)
		}
	}
	return matched, nil
}

// matchesLabels tells whether a job asks for one custom label, and for no label
// that the runner does not have.
func matchesLabels(config *models.GithubRunnerConfig, requested []any, arch string) bool {
	custom := []string{}
	for _, label := range gitevents.Entries(config.Labels.Decode()) {
		custom = append(custom, strings.ToLower(apiwrite.String(label.Value)))
	}
	found := false
	for _, label := range requested {
		name := strings.ToLower(apiwrite.String(label))
		if slices.Contains(custom, name) {
			found = true
		} else if !slices.Contains(defaultLabels, name) && (arch == "" || name != arch) {
			return false
		}
	}
	return found
}

func allowsPullRequests(config *models.GithubRunnerConfig) bool { return config.AllowPullRequests }

func (d *delivery) queueRunner(source *models.GithubApp, job int64, details *apiwrite.Map) (*apiwrite.Response, error) {
	labels := []any{}
	wanted := d.payload.get("workflow_job.labels")
	if one, ok := wanted.(string); ok {
		labels = append(labels, one)
	}
	for _, label := range gitevents.Entries(wanted) {
		if name, ok := label.Value.(string); ok {
			labels = append(labels, name)
		}
	}
	configs, err := d.configsFor(source.ID, labels)
	if err != nil {
		return nil, err
	}
	if len(configs) == 0 {
		return say("Nothing to do. No runner configuration matches the job labels.")
	}
	isPullRequest := false
	if slices.ContainsFunc(configs, func(c *models.GithubRunnerConfig) bool { return !allowsPullRequests(c) }) {
		if isPullRequest, err = d.startedByPullRequest(source.ID); err != nil {
			return nil, err
		}
	}
	if isPullRequest && !slices.ContainsFunc(configs, allowsPullRequests) {
		return say("Nothing to do. The runner configuration does not allow pull request jobs.")
	}

	// GitHub can send a delivery twice. The unique index keeps one runner for each job.
	var execution *models.GithubRunnerExecution
	attributes := merged(apiwrite.M("github_app_id", source.ID, "trigger_workflow_job_id", job), details,
		apiwrite.M("labels", labels, "is_pull_request", isPullRequest, "status", "queued", "queued_at", d.Now()))
	failure := d.Savepoint(func() (err error) {
		execution, err = models.Create[models.GithubRunnerExecution](d.Ctx, attributes)
		return err
	})
	if failure != nil {
		exists, err := models.Exists[models.GithubRunnerExecution](d.Ctx, "github_app_id=$1 AND trigger_workflow_job_id=$2", source.ID, job)
		if err != nil || !exists {
			return nil, failure
		}
		return say("Runner queued.")
	}
	d.provision(execution)
	return say("Runner queued.")
}

// startedByPullRequest is isPullRequestWorkflowJob(). The payload does not name
// the event, so GitHub is asked. The runner itself still refuses the job when
// GitHub does not answer.
func (d *delivery) startedByPullRequest(source int64) (bool, error) {
	run, repository := apiwrite.Int(d.payload.get("workflow_job.run_id")), apiwrite.String(d.payload.get("repository.full_name"))
	owner, name, ok := strings.Cut(repository, "/")
	if run <= 0 || !ok {
		return false, nil
	}
	client, err := gitsource.ForCall(d.Call)
	if err != nil {
		return false, err
	}
	app, err := client.Github(d.Ctx, source)
	if err != nil {
		return false, nil
	}
	response, err := client.GithubDo(d.Ctx, app, "/repos/"+phpvalue.RawURLEncode(owner)+"/"+phpvalue.RawURLEncode(name)+"/actions/runs/"+apiwrite.String(run), gitsource.GithubRequest{Timeout: 5 * time.Second})
	if err != nil || response.Status < http.StatusOK || response.Status >= http.StatusMultipleChoices {
		return false, nil
	}
	body, _ := apiwrite.Decode(response.Body)
	return slices.Contains(pullRequestEvents, gitevents.Text(gitevents.Get(body, "event"))), nil
}

// assignJob is GithubRunnerExecution::assignJob(): it marks the runner running.
// When it took a job that did not start it, the original job gets a new runner.
func (d *delivery) assignJob(seen *models.GithubRunnerExecution, job int64, details *apiwrite.Map) (*models.GithubRunnerExecution, error) {
	replacement, err := d.takeJob(seen.ID, job, details)
	if err != nil {
		return nil, err
	}
	return replacement, models.Refresh(d.Ctx, seen)
}

func (d *delivery) takeJob(id, job int64, details *apiwrite.Map) (*models.GithubRunnerExecution, error) {
	execution, err := models.Load[models.GithubRunnerExecution](d.Ctx, "id=$1", id)
	if err != nil || execution == nil || !waitsForJob(execution) {
		return nil, err
	}
	running := merged(details, apiwrite.M("workflow_job_id", job, "status", "running", "started_at", d.Now()))
	save := func() error { return models.Update(d.Ctx, execution, running) }
	owner := execution
	if execution.TriggerWorkflowJobID != job {
		if owner, err = models.Load[models.GithubRunnerExecution](d.Ctx, "github_app_id=$1 AND trigger_workflow_job_id=$2", execution.GitHubAppID, job); err != nil {
			return nil, err
		}
	}
	if owner != nil && slices.Contains(occupying, owner.Status) {
		return nil, save()
	}
	// The demand of a job that Coolify knows moves to the original job. The attempt
	// limit only stops runners that unknown jobs keep taking.
	known := owner != nil
	taken, err := models.Record(d.Ctx, execution)
	if err != nil {
		return nil, err
	}
	attributes := apiwrite.M()
	for _, column := range []string{"github_app_id", "trigger_workflow_job_id", "workflow_job_html_url", "workflow_name", "job_name", "repository_full_name", "labels", "is_pull_request", "provision_attempts"} {
		attributes.Set(column, taken.Get(column))
	}
	attributes.Set("workflow_job_id", execution.TriggerWorkflowJobID)
	attributes.Set("status", "queued")
	attributes.Set("queued_at", d.Now())
	if known {
		if err := models.Delete(d.Ctx, owner); err != nil {
			return nil, err
		}
	}
	running.Set("trigger_workflow_job_id", job)
	if err := save(); err != nil {
		return nil, err
	}
	if !known && apiwrite.Int(attributes.Get("provision_attempts")) >= maxProvisionAttempts {
		// PHP writes a warning to its log.
		return nil, nil
	}
	labels := []any{}
	for _, label := range gitevents.Entries(attributes.Get("labels")) {
		labels = append(labels, label.Value)
	}
	configs, err := d.configsFor(attributes.Get("github_app_id"), labels)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(configs, func(c *models.GithubRunnerConfig) bool {
		return allowsPullRequests(c) || !apiwrite.Bool(attributes.Get("is_pull_request"))
	}) {
		return nil, nil
	}
	return models.Create[models.GithubRunnerExecution](d.Ctx, attributes)
}
