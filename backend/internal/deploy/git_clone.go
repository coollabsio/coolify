package deploy

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/remote"
)

// cloneRepository is clone_repository().
func (d *deployment) cloneRepository() {
	d.line("\n----------------------------------------")
	d.line("%s", "Importing "+d.customRepository+":"+d.application.Text("git_branch")+" (commit sha "+d.commit+") to "+d.basedir+".")
	if d.pullRequest != 0 {
		d.line("Checking out tag pull/%d/head.", d.pullRequest)
	}
	d.withGitHints(d.importRepository)
	d.saveKnownHosts()
	d.ensureForkCommitIsApproved()
	d.ensureWorkdirIsInsideRepository()
	d.createWorkdir()
	// The commit belongs to the root repository, which is not the base directory when it is a submodule.
	d.run(command{text: d.inHelper("cd " + d.basedir + " && git log -1 " + remote.Quote(d.commit) + " --pretty=%B"), hidden: true, save: "commit_message", ignoreErrors: true})
	if _, found := d.saved["commit_message"]; found {
		_, err := d.DB.ExecContext(d.ctx, "UPDATE application_deployment_queues SET commit_message=$1,updated_at=$2 WHERE commit=$3 AND application_id=$4 AND status<>'skipped'",
			d.savedText("commit_message"), stamp(d.Now()), d.commit, strconv.FormatInt(d.application.ID(), 10))
		d.check(err)
	}
	d.findUnlinkedConfigFile()
}

// importRepository is import_repository(). SSH exits with 255 when the connection drops, which can happen during a long
// clone. Git has other codes for its own errors. The interrupted clone can still run in the helper container.
func (d *deployment) importRepository() {
	config := remote.ConfigFromEnv()
	for attempts := 1; ; attempts++ {
		e := attempt(func() {
			var commands []command
			for _, step := range d.importPlan() {
				commands = append(commands, command{text: step.Text, hidden: true, skipLog: step.Secret})
			}
			d.run(commands...)
		})
		if e == nil {
			return
		}
		if e.class != deploymentException || e.code != 255 || attempts >= config.MaxRetries {
			throw(e)
		}
		delay := int64(config.RetryDelay(attempts-1) / time.Second)
		d.warn("Lost the SSH connection while importing the repository. Retrying in %ds (attempt %d/%d).", delay, attempts+1, config.MaxRetries)
		d.sleep(delay)
		d.run(command{text: d.inHelper("pkill git; rm -rf " + remote.Quote(d.basedir)), hidden: true, ignoreErrors: true})
	}
}

var fullCommit = regexp.MustCompile(`\A[0-9a-f]{40}([0-9a-f]{24})?\z`)

// ensureForkCommitIsApproved is ensureForkPreviewCommitIsApproved(). A pull request of a fork can change everything that
// the build and the containers run, and it can get new commits after the webhook. So the check uses the commit that the
// clone checked out.
func (d *deployment) ensureForkCommitIsApproved() {
	if d.pullRequest == 0 || d.preview == nil {
		return
	}
	d.tx(func(u *apiwrite.Unit) error { return u.Refresh(d.preview) })
	fork := d.preview.Raw("is_fork_pull_request")
	if fork != nil && !apiwrite.Bool(fork) {
		return
	}
	d.run(command{text: d.inHelper("git -C " + remote.Quote(d.basedir) + " rev-parse HEAD"), hidden: true, save: "checked_out_commit"})
	commit := d.savedText("checked_out_commit")
	if !fullCommit.MatchString(commit) {
		throw(failure("Coolify cannot read the commit of this fork pull request, so it cannot check the approval."))
	}
	var isOpen bool // Fork pull requests need no approval.
	d.check(d.DB.QueryRowContext(d.ctx, `SELECT EXISTS(SELECT 1 FROM application_settings WHERE application_id=$1 AND is_pr_deployments_public_enabled AND is_pr_deployments_public_approval_required IS NOT TRUE)`,
		d.application.ID()).Scan(&isOpen))
	approved := d.preview.Text("approved_commit") == commit
	if approved {
		d.line("%s", "An admin approved commit "+commit+" of this fork pull request.")
	}
	if approved || isOpen {
		return
	}
	// One transaction: an approval that sees the pending commit also sees that this deployment stops, so it queues a
	// new deployment.
	d.tx(func(u *apiwrite.Unit) error {
		if err := u.Refresh(d.row); err != nil {
			return err
		}
		if err := d.preview.Set("pending_approval_commit", commit); err != nil {
			return err
		}
		if err := u.Save(d.preview); err != nil {
			return err
		}
		if err := d.row.Fill(apiwrite.M("commit", commit, "finished_at", u.Now())); err != nil {
			return err
		}
		return u.Save(d.row)
	})
	d.commit = commit
	origin := "has an unknown origin (Coolify got no webhook event of it yet), so Coolify handles it as a fork"
	if apiwrite.Bool(fork) {
		origin = "comes from a fork"
	}
	d.warn("%s", "Commit "+commit+" of this pull request "+origin+". An admin must approve it on the Preview Deployments page before Coolify deploys it.")
	if e := attempt(func() { d.notify("PreviewApprovalRequired", d.uuid, 0) }); e != nil {
		d.sideEffectFailed("Sending the approval notification failed", e)
	}
	if d.githubApp() {
		if e := attempt(func() { d.updatePullRequest("waiting_for_approval") }); e != nil {
			d.sideEffectFailed("Queueing the GitHub approval status failed", e)
		}
	}
	throw(&exception{class: approvalException, message: "The commit of this fork pull request waits for an admin approval."})
}

// ensureWorkdirIsInsideRepository stops when the base directory is a symbolic link out of the repository. A directory
// that does not exist yet counts as its first parent that exists.
func (d *deployment) ensureWorkdirIsInsideRepository() {
	if d.workdir == d.basedir {
		return
	}
	d.run(command{text: d.inHelper("root=$(realpath " + d.basedir + ") && dir=" + d.workdir + " && " +
		`while [ ! -e "$dir" ] && [ ! -L "$dir" ]; do dir=$(dirname "$dir"); done && ` +
		`real=$(realpath "$dir") && case "$real/" in "$root"/*) echo inside ;; *) echo outside ;; esac`), hidden: true, save: "workdir_location", ignoreErrors: true})
	if d.savedText("workdir_location") == "inside" {
		return
	}
	d.workdirOutsideRepository = true
	message := fmt.Sprintf("Deployment stopped: the Base Directory %s is a symbolic link to a folder outside of the repository, or it cannot be resolved. Coolify builds only from folders inside the repository.", d.application.Text("base_directory"))
	d.warn("%s", message)
	throw(loggedFailure(message))
}

// findUnlinkedConfigFile is detectUnlinkedConfigFile(): it remembers whether the repository has a coolify.json that no
// environment uses.
func (d *deployment) findUnlinkedConfigFile() {
	if d.pullRequest != 0 || d.application.Raw("config_key") != nil {
		return
	}
	var linked bool
	d.check(d.DB.QueryRowContext(d.ctx, "SELECT EXISTS(SELECT 1 FROM environment_config_links WHERE environment_id=$1)", d.application.Raw("environment_id")).Scan(&linked))
	if linked {
		return
	}
	d.run(command{text: d.inHelper("test -f " + remote.Quote(strings.TrimRight(d.basedir, "/")+"/coolify.json") + " && echo 'exists' || echo 'missing'"), hidden: true, save: "coolify_json_file"})
	found := d.savedText("coolify_json_file") == "exists"
	if found {
		d.line("coolify.json found, not linked. Export this environment and link it to start using the file.")
	}
	if yes(d.setting, "has_unlinked_config_file") == found {
		return
	}
	d.tx(func(u *apiwrite.Unit) error {
		if err := d.setting.Set("has_unlinked_config_file", found); err != nil {
			return err
		}
		return u.SaveQuietly(d.setting)
	})
}
