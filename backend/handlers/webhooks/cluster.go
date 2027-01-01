package webhooks

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/gitevents"
	"app/internal/nodebuild"
	"app/internal/nodestack"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
)

// clusterPushChangedFiles is clusterPushChangedFiles(): the changed files of a
// manual push, or known false when the payload does not list all of them.
func clusterPushChangedFiles(provider string, p payload) ([]string, bool) {
	commits := p.get("commits")
	before, beforeText := p.get("before").(string)
	unknown := provider == "bitbucket" || !phpvalue.IsArray(commits) || !beforeText || zeros.MatchString(before)
	if provider == "github" && (p.get("forced") == true || p.get("created") == true) {
		unknown = true
	}
	if provider == "gitlab" || provider == "gitea" {
		key := "total_commits"
		if provider == "gitlab" {
			key = "total_commits_count"
		}
		total, ok := p.get(key).(int64)
		if !ok || total > int64(len(gitevents.Entries(commits))) {
			unknown = true
		}
	}
	if unknown {
		return nil, false
	}
	files, known := p.changedFiles()
	return files, known
}

// clusterPushOrder is clusterPushOrder(): the head before the push and the time
// of the pushed commit. The time is zero when the payload has none.
func clusterPushOrder(p payload, commit string) (string, time.Time) {
	beforeValue := p.get("before")
	if beforeValue == nil {
		beforeValue = p.get("push.changes.0.old.target.hash")
	}
	before := ""
	if value, ok := beforeValue.(string); ok && commitPattern.MatchString(value) && !zeros.MatchString(value) {
		before = value
	}
	timeValue := p.get("head_commit.timestamp")
	if timeValue == nil && phpvalue.IsArray(p.get("commits")) {
		for _, entry := range gitevents.Entries(p.get("commits")) {
			if gitevents.Text(gitevents.Get(entry.Value, "id")) == commit {
				timeValue = gitevents.Get(entry.Value, "timestamp")
				break
			}
		}
	}
	if timeValue == nil {
		timeValue = p.get("push.changes.0.new.target.date")
	}
	var at time.Time
	if text, ok := timeValue.(string); ok && text != "" {
		if parsed, ok := phptime.Parse(text); ok {
			at = parsed
		}
	}
	return before, at
}

func repositoryPatterns(name string) []string {
	like := strings.ReplaceAll(strings.ToLower(name), "_", `\_`)
	patterns := []string{}
	for _, before := range []string{"", "%/", "%:"} {
		for _, after := range []string{"", ".git"} {
			patterns = append(patterns, before+like+after)
		}
	}
	return patterns
}

func urlOrigin(parts phpvalue.URL) string {
	origin := strings.ToLower(parts.Host)
	if parts.HasPort {
		origin += ":" + strconv.Itoa(parts.Port)
	}
	return origin
}

// sourceRepositoryPath is CreateClusterGitWorkload::sourceRepositoryPath().
func sourceRepositoryPath(sourceURL, repository string) string {
	target, ok := phpvalue.ParseURL(repository)
	if !ok {
		return ""
	}
	source, ok := phpvalue.ParseURL(sourceURL)
	if !ok || urlOrigin(target) != urlOrigin(source) {
		return ""
	}
	sourcePath := strings.Trim(source.Path, "/")
	path := strings.Trim(target.Path, "/")
	if sourcePath != "" {
		if !strings.HasPrefix(strings.ToLower(path)+"/", strings.ToLower(sourcePath)+"/") {
			return ""
		}
		path = path[len(sourcePath)+1:]
	}
	path = gitSuffix.ReplaceAllString(path, "")
	segments := strings.Split(path, "/")
	if path == "" {
		return ""
	}
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return ""
		}
	}
	return path
}

// clusterWorkloads are the cluster applications of one repository and branch.
// A webhook has no user, so the query crosses teams; the secret or the App
// decides. sourceColumn limits it to one Git App. Without a branch, each branch matches.
func (d *delivery) clusterWorkloads(name, branch, sourceColumn string, sourceID int64, sourceURL string) ([]*models.NodeWorkload, error) {
	if name == "" {
		return nil, nil
	}
	enabled, err := clusternode.Enabled(d.Ctx)
	if err != nil || !enabled {
		return nil, err
	}
	args := []any{}
	condition := "database_type IS NULL AND preview_of_id IS NULL"
	if branch != "" {
		args = append(args, branch)
		condition += " AND git_branch=$1"
	}
	if sourceColumn != "" {
		args = append(args, sourceID)
		condition += " AND " + sourceColumn + "=$" + strconv.Itoa(len(args))
	}
	patterns := repositoryPatterns(name)
	likes := make([]string, 0, len(patterns))
	for _, pattern := range patterns {
		args = append(args, pattern)
		likes = append(likes, "RTRIM(LOWER(git_repository),'/') LIKE $"+strconv.Itoa(len(args))+` ESCAPE '\'`)
	}
	condition += " AND (" + strings.Join(likes, " OR ") + ")"
	found, err := models.List[models.NodeWorkload](d.Ctx, "id", condition, args...)
	if err != nil {
		return nil, err
	}
	out := []*models.NodeWorkload{}
	for _, workload := range found {
		repository := phpvalue.OrEmpty(workload.GitRepository)
		if !nodebuild.UsesGit(workload.SourceType) || !repositoryMatches(repository, name) {
			continue
		}
		if sourceColumn != "" {
			path := sourceRepositoryPath(sourceURL, repository)
			if path == "" || !strings.EqualFold(path, name) {
				continue
			}
		}
		out = append(out, workload)
	}
	return out, nil
}

// startManualClusterBuilds starts the matching cluster builds of a manual push.
func (d *delivery) startManualClusterBuilds(provider, name, branch, commit string, skip bool, check func(secret string) string) error {
	name = fullName(name)
	if name == "" || branch == "" {
		return nil
	}
	workloads, err := d.clusterWorkloads(name, branch, "", 0, "")
	if err != nil {
		return err
	}
	files, known := clusterPushChangedFiles(provider, d.payload)
	changed := func() ([]string, bool, error) { return files, known, nil }
	for _, workload := range workloads {
		ok, err := d.checkSecret(provider, workload, apiwrite.M("repository", name, "mode", "manual"), check)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err := d.startClusterBuild(workload, commit, skip, provider, "manual", changed); err != nil {
			return err
		}
	}
	return nil
}

// startGithubAppClusterBuilds starts the cluster builds of a GitHub App push.
func (d *delivery) startGithubAppClusterBuilds(source *models.GithubApp, name, branch, commit string, skip bool, changed func() ([]string, bool, error)) error {
	name = fullName(name)
	if name == "" || branch == "" {
		return nil
	}
	workloads, err := d.clusterWorkloads(name, branch, "github_app_id", source.ID, source.HTMLURL)
	if err != nil {
		return err
	}
	for _, workload := range workloads {
		if err := d.startClusterBuild(workload, commit, skip, "github", "app", changed); err != nil {
			return err
		}
	}
	return nil
}

// startSourceAppClusterBuilds starts the cluster builds of a GitLab or Gitea App push.
func (d *delivery) startSourceAppClusterBuilds(provider string, sourceID int64, sourceURL, name, branch, commit string, skip bool, files []string, known bool) error {
	name = fullName(name)
	if name == "" || branch == "" {
		return nil
	}
	column := "gitlab_app_id"
	if provider == "gitea" {
		column = "gitea_app_id"
	}
	workloads, err := d.clusterWorkloads(name, branch, column, sourceID, sourceURL)
	if err != nil {
		return err
	}
	changed := func() ([]string, bool, error) { return files, known, nil }
	for _, workload := range workloads {
		if err := d.startClusterBuild(workload, commit, skip, provider, "app", changed); err != nil {
			return err
		}
	}
	return nil
}

// startClusterBuild is startClusterWebhookBuild(). A service of a stack deploys its stack.
func (d *delivery) startClusterBuild(w *models.NodeWorkload, commit string, skip bool, provider, mode string, changed func() ([]string, bool, error)) error {
	if skip {
		d.replyCluster(w, "skipped", "All commits contain [skip cd] or [skip ci]. Skipping deployment.", "")
		return nil
	}
	placed, err := d.Exists("node_workload_nodes WHERE node_workload_id=$1", w.ID)
	if err != nil {
		return err
	}
	if !placed {
		d.replyCluster(w, "failed", "This application is not placed on any server.", "")
		return nil
	}
	if commit != "" && (!commitPattern.MatchString(commit) || zeros.MatchString(commit)) {
		commit = ""
	}
	if w.NodeStackID != nil {
		return d.deployClusterStack(w, *w.NodeStackID, commit, provider, mode)
	}
	if !w.IsAutoDeployEnabled {
		d.replyCluster(w, "skipped", "Deployments disabled.", "")
		return nil
	}
	if stored := phpvalue.OrEmpty(w.WatchPaths); !apiwrite.Blank(stored) {
		files, known, err := changed()
		if err != nil {
			return err
		}
		normalized := gitevents.NormalizeWatchPaths(stored)
		if normalized != "" && known && !gitevents.MatchesWatchPaths(files, normalized) {
			d.replyCluster(w, "skipped", "Changed files do not match watch paths.", "")
			return nil
		}
	}
	before, at := clusterPushOrder(d.payload, commit)
	if err := d.Commit(); err != nil {
		return err
	}
	build, created, err := nodebuild.StartPush(d.Ctx, d.Acting(), w.ID, nodebuild.Push{Commit: commit, Before: before, At: at})
	if err != nil {
		var refusal *workload.Refusal
		if errors.As(err, &refusal) {
			status := "failed"
			if errors.Is(err, nodebuild.ErrOlder) {
				status = "skipped"
			}
			d.replyCluster(w, status, refusal.Message, "")
			return nil
		}
		return err
	}
	if !created {
		d.replyCluster(w, "skipped", "A build of this commit is already queued or running.", build.UUID)
		return nil
	}
	context := apiwrite.M("team_id", w.TeamID, "provider", provider, "mode", mode, "workload_uuid", w.UUID, "workload_name", w.Name,
		"build_uuid", build.UUID, "commit", phpvalue.OrNil(commit))
	if err := d.Audit("webhook.build.queued", context); err != nil {
		return err
	}
	message := "Build queued."
	if build.IsWaiting {
		message = "Build queued. It starts when the running build ends."
	}
	d.replyCluster(w, "success", message, build.UUID)
	return nil
}

// deployClusterStack is startClusterWebhookStackDeploy(). It deploys the stack one time for all its services that the push matches.
func (d *delivery) deployClusterStack(w *models.NodeWorkload, id int64, commit, provider, mode string) error {
	if slices.Contains(d.stacks, id) {
		d.replyCluster(w, "skipped", "This push deploys the stack once.", "")
		return nil
	}
	d.stacks = append(d.stacks, id)
	stack, push, err := nodestack.DeployPush(d.Unit, id, commit)
	if err != nil {
		return err
	}
	if stack == nil {
		d.replyCluster(w, "failed", "The stack of this application does not exist.", "")
		return nil
	}
	reply := func(status, message string) {
		d.reply("stack_uuid", stack.UUID, "stack_name", stack.Name, "status", status, "message", message)
	}
	switch push {
	case nodestack.PushActive:
		reply("skipped", "A deployment of this stack is already queued or running.")
		return nil
	case nodestack.PushWaits:
		reply("queued", "Deploys after the running deployment.")
		return nil
	}
	reply("success", "Stack deployment queued. Each service with build: builds first.")
	return d.Audit("webhook.stack_deploy.queued", apiwrite.M("team_id", stack.TeamID, "provider", provider, "mode", mode, "stack_uuid", stack.UUID, "stack_name", stack.Name,
		"workload_uuid", w.UUID, "commit", phpvalue.OrNil(commit)))
}

func (d *delivery) replyCluster(workload *models.NodeWorkload, status, message, buildUUID string) {
	pairs := []any{"application_uuid", workload.UUID, "application_name", workload.Name, "status", status, "message", message}
	if buildUUID != "" {
		pairs = append(pairs, "build_uuid", buildUUID)
	}
	d.reply(pairs...)
}

// clusterOnlyManualResponse is clusterOnlyManualWebhookResponse().
func (d *delivery) clusterOnlyManualResponse(attempt string) (*apiwrite.Response, error) {
	if len(d.replies) == 0 {
		return refuseManual()
	}
	return d.manualReply(attempt)
}
