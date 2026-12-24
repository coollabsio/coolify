package deploy

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/gitclone"
	"app/internal/gitsource"
	"app/internal/outbound"
	"app/internal/remote"
)

// gitState holds the fields that only this part of the job uses.
type gitState struct {
	credentials *gitclone.Credentials
	// knownHosts replaces git_ssh_known_hosts of the application after this deployment saved new keys.
	knownHosts *string
}

// gitCredentials gives the keys and tokens for the repository. The whole deployment uses one token.
func (d *deployment) gitCredentials() *gitclone.Credentials {
	if d.credentials == nil {
		d.credentials = &gitclone.Credentials{DB: d.DB, Write: d.Write, Client: gitsource.ForJob(d.Write, d.HTTP, d.env.Cache)}
	}
	return d.credentials
}

// checkGitSource throws the error of a Git provider with the class that PHP gives it.
func (d *deployment) checkGitSource(err error) {
	if err == nil {
		return
	}
	if d.ctx.Err() != nil {
		d.throw(err)
	}
	e := runtimeError("%s", err.Error())
	e.cause = err
	if refused, ok := errors.AsType[*gitsource.Error](err); ok {
		e.class, e.code = "Exception", refused.Code
	} else if _, ok := errors.AsType[*gitsource.ClockError](err); ok {
		e.class = "Exception"
	} else if _, ok := errors.AsType[*outbound.ConnectionError](err); ok {
		e.class = `Illuminate\Http\Client\ConnectionException`
	}
	throw(e)
}

// gitURL is the customRepository() of the application (convertGitUrl()).
func (d *deployment) gitURL() (repository, port string) {
	place, err := d.gitCredentials().Locate(d.ctx, d.application)
	d.check(err)
	if place.Port == "" {
		throw(&exception{class: "TypeError", message: `Cannot assign null to property App\Jobs\ApplicationDeploymentJob::$customPort of type int`})
	}
	number, err := strconv.Atoi(place.Port)
	d.check(err)
	return place.Repository, strconv.Itoa(number)
}

// importPlan is generate_git_import_commands().
func (d *deployment) importPlan() []gitclone.Command {
	access, err := d.gitCredentials().Access(d.ctx, d.application)
	d.checkGitSource(err)
	plan := gitclone.Import{
		ID: d.uuid, Application: d.application, Access: access, PullRequest: d.pullRequest, Provider: d.gitType, Commit: d.commit,
		// Only the webhooks and the pull request list know that a branch is in the repository. Every other preview is untrusted.
		Untrusted: d.previewMayComeFromFork(),
		Shallow:   yes(d.setting, "is_git_shallow_clone_enabled"), Submodules: yes(d.setting, "is_git_submodules_enabled"), LFS: yes(d.setting, "is_git_lfs_enabled"),
	}.Plan()
	d.branch, d.fullRepoURL = plan.Branch, plan.Repository
	return plan.Commands
}

// needsHeadCommit is shouldResolveBranchHeadCommit().
func (d *deployment) needsHeadCommit() bool {
	commit := trim(d.commit)
	return commit == "" || commit == "HEAD"
}

// saveProjectID is update_repository_project_id().
func (d *deployment) saveProjectID() {
	place, err := d.gitCredentials().Locate(d.ctx, d.application)
	d.check(err)
	github, err := d.gitCredentials().Github(d.ctx, place.Source)
	d.checkGitSource(err)
	reply, _, err := d.gitCredentials().Client.GithubAPI(d.ctx, github, "repos/"+gitsource.Slug(d.customRepository), "get", nil, true, 0)
	d.checkGitSource(err)
	repository, _ := reply.(*apiwrite.Map)
	if repository == nil || repository.Get("id") == nil || apiwrite.String(repository.Get("id")) == d.application.Text("repository_project_id") {
		return
	}
	d.tx(func(u *apiwrite.Unit) error {
		if err := d.application.Set("repository_project_id", repository.Get("id")); err != nil {
			return err
		}
		return u.Save(d.application)
	})
}

var remoteCommit = regexp.MustCompile(`\b([0-9a-fA-F]{40})[\s\v]*\t`)

// checkGit is check_git_if_build_needed(): it finds the commit of the branch or of the pull request.
func (d *deployment) checkGit() {
	if d.githubApp() && d.source.Raw("is_public") != nil && !yes(d.source, "is_public") {
		d.saveProjectID()
	}
	d.findBitbucketCommit()
	d.importPlan()
	key, err := d.gitCredentials().ApplicationKey(d.ctx, d.application)
	d.check(err)
	d.withGitHints(func() { d.run(d.listRemote(key)...) })
	d.saveKnownHosts()
	if output, found := d.saved["git_commit_sha"]; found && !d.rollback && d.needsHeadCommit() {
		// A warning of git can be on the same line, before the commit.
		if match := remoteCommit.FindStringSubmatch(output); match != nil {
			d.commit = match[1]
			d.updateRow("commit", d.commit)
		}
	}
	d.reuseCommitMessage()
	d.setCoolifyVariables()
	if yes(d.setting, "use_build_secrets") && d.commit != "HEAD" {
		d.line("Restarting helper container with actual SOURCE_COMMIT value.")
		d.envArgs = nil
		d.prepareBuilder(false)
	}
}

// remoteRef is the exact ref, so that git ls-remote does not match branches with a similar name.
func (d *deployment) remoteRef() string {
	number := strconv.FormatInt(d.pullRequest, 10)
	switch {
	case d.pullRequest == 0:
		return "refs/heads/" + d.branch
	case d.gitType == "github" || d.gitType == "gitea":
		return "refs/pull/" + number + "/head"
	case d.gitType == "gitlab":
		return "refs/merge-requests/" + number + "/head"
	}
	return "pull/" + number + "/head"
}

func (d *deployment) listRemote(key *string) []command {
	git := "git"
	place, err := d.gitCredentials().Locate(d.ctx, d.application)
	d.check(err)
	if option := place.PasswordOption(); option != "" {
		git += " " + option
	}
	list := func(ssh string) command {
		return command{text: d.inHelper(ssh + " " + git + " ls-remote -- " + remote.Quote(d.fullRepoURL) + " " + remote.Quote(d.remoteRef())), hidden: true, save: "git_commit_sha"}
	}
	if key == nil || !php.Truthy(*key) {
		return []command{list(gitclone.SSH(d.uuid, d.customPort, ""))}
	}
	file := gitclone.KeyFile(d.uuid)
	return []command{
		{text: d.inHelper("mkdir -p /root/.ssh")},
		{text: d.inHelper(gitclone.Write(*key, file)), hidden: true, skipLog: true},
		{text: d.inHelper("chmod 600 " + file)},
		list(gitclone.SSHWithKey(d.uuid, d.customPort)),
	}
}

// findBitbucketCommit is resolve_bitbucket_pull_request_commit(). Bitbucket Cloud has no refs for pull requests, so a
// deployment without a commit builds the commit of the last deployment of the pull request.
func (d *deployment) findBitbucketCommit() {
	if d.pullRequest == 0 || d.gitType != "bitbucket" || !d.needsHeadCommit() {
		return
	}
	commit := d.pastDeployment("commit", "pull_request_id=$2 AND id<>$3 AND commit NOT IN ('HEAD','')", d.pullRequest, d.id)
	if php.Blank(commit) {
		throw(failure("Coolify cannot find the commit of Bitbucket pull request #%d, because Bitbucket Cloud has no pull request refs over git. Push a commit to the pull request to deploy it with the webhook, or deploy the preview with a commit SHA through the API.", d.pullRequest))
	}
	d.commit = commit
	d.updateRow("commit", commit)
	d.line("%s", "Using commit "+commit+" of the latest deployment of Bitbucket pull request #"+strconv.FormatInt(d.pullRequest, 10)+".")
}

// reuseCommitMessage is reuse_commit_message(): only a clone reads the message, and not every deployment clones.
func (d *deployment) reuseCommitMessage() {
	if !php.Blank(d.row.Text("commit_message")) || d.needsHeadCommit() {
		return
	}
	message := d.pastDeployment("commit_message", "commit=$2 AND status<>'skipped' AND commit_message IS NOT NULL AND commit_message<>''", d.commit)
	if !php.Blank(message) {
		d.updateRow("commit_message", message)
	}
}

// pastDeployment reads a column of the newest deployment of the application that matches, or "".
func (d *deployment) pastDeployment(column, where string, args ...any) string {
	var values []string
	d.tx(func(u *apiwrite.Unit) error {
		rows, err := u.List(queueKind, "id DESC LIMIT 1", "application_id=$1 AND "+where, append([]any{strconv.FormatInt(d.application.ID(), 10)}, args...)...)
		for _, row := range rows {
			values = append(values, row.Text(column))
		}
		return err
	})
	return strings.Join(values, "")
}

// cleanupGit is cleanup_git().
func (d *deployment) cleanupGit() { d.cmd(d.inHelper("rm -fr " + d.basedir + "/.git")) }
