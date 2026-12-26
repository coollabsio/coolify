package gitclone

import (
	"regexp"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/remote"
)

// Import is the clone of an application into the helper container of a deployment.
type Import struct {
	ID          string // Of the deployment and its helper container.
	Application *apiwrite.Record
	Access      Access
	PullRequest int64
	Provider    string // git_type of the deployment: github, gitea, gitlab or bitbucket.
	Commit      string
	// Untrusted is a pull request that can come from a fork. Its content gets the credential only for the repository
	// of the application: an HTTPS credential goes only to the path of the repository, and a key only to the fetch.
	Untrusted bool

	Shallow, Submodules, LFS bool
}

// Command is a command for the server. Secret means that no log can show it.
type Command struct {
	Text   string
	Secret bool
}

// Plan is the result of generateGitImportCommands().
type Plan struct {
	Commands []Command
	Branch   string
	// Repository is the full address, which can have a token.
	Repository string
}

// Directory is generateBaseDir().
func (i Import) Directory() string { return "/artifacts/" + i.ID }

func (i Import) inHelper(command string) string {
	return "docker exec " + i.ID + " bash -c " + remote.Quote(command)
}

func gitWith(options string) string {
	if options == "" {
		return "git"
	}
	return "git " + options
}

// withoutKey is the SSH command for the steps that read the content of an untrusted source.
func (i Import) withoutKey() string {
	return SSH(i.ID, "", " -o IdentityFile=none -o IdentitiesOnly=yes")
}

// Plan is generateGitImportCommands() for a deployment.
func (i Import) Plan() Plan {
	a, app := i.Access, i.Application
	commit := i.Commit
	if !php.Truthy(commit) {
		if commit = app.Text("git_commit_sha"); !php.Truthy(commit) {
			commit = "HEAD"
		}
	}
	plan := Plan{Branch: app.Text("git_branch"), Repository: a.Repository}
	origin, options, key, ssh := a.Repository, "", "", ""
	public := false // Submodules with an SSH address change to HTTPS.
	merge := false  // The provider names a pull request merge-requests/N.
	fromSource := a.Source != nil && !a.DeployKey
	if fromSource {
		merge = a.Source.Class == GitlabApp
	} else {
		merge = i.Provider == "gitlab"
	}
	switch {
	case a.Public:
		origin = a.Source.HTMLURL + "/" + a.Repository
		plan.Repository, public = origin, true
	case a.Connected():
		plan.Repository = a.TokenURL() + a.Repository + ".git"
		if i.Untrusted {
			// The origin has no token, so relative submodule addresses do not get it.
			origin = a.webURL() + a.Repository + ".git"
			options = repositoryOptions(origin, a.User, a.Token)
		} else {
			origin, options = plan.Repository, a.TokenOptions()
		}
	case a.Key != nil:
		key = SSHWithKey(i.ID, a.KeyPort)
		ssh = key
	case fromSource:
		public = true
	default:
		public, options = true, a.PasswordOption()
		if i.Untrusted && webAddress.MatchString(origin) {
			origin, options = i.withoutUser(origin)
		}
		// The clone checks the host key like the ls-remote before it.
		if a.UsesSSH() {
			ssh = SSH(i.ID, a.Port, OwnKey)
		}
	}
	clone := i.clone(key, ssh, gitWith(options), origin, commit, public)
	if i.PullRequest != 0 {
		clone = i.pullRequest(&plan, clone, commit, key, options, merge, fromSource)
	}
	// PHP joins the commands to one, except after the setup of a key.
	if key != "" {
		file := KeyFile(i.ID)
		plan.Commands = append([]Command{
			{Text: i.inHelper("mkdir -p /root/.ssh")},
			{Text: i.inHelper(Write(*a.Key, file)), Secret: true},
			{Text: i.inHelper("chmod 600 " + file)},
		}, plan.Commands...)
		if clone != "" {
			plan.Commands = append(plan.Commands, Command{Text: i.inHelper(clone)})
		}
		return plan
	}
	var texts []string
	for _, command := range plan.Commands {
		texts = append(texts, command.Text)
	}
	if clone != "" {
		texts = append(texts, i.inHelper(clone))
	}
	plan.Commands = []Command{{Text: strings.Join(texts, " && ")}}
	return plan
}

// pullRequest adds the checkout of the pull request. It returns the rest of the clone, which still has to run.
func (i Import) pullRequest(plan *Plan, clone, commit, key, options string, merge, fromSource bool) string {
	a, git := i.Access, gitWith(options)
	number := strconv.FormatInt(i.PullRequest, 10)
	branch := "pr-" + number + "-coolify"
	// A deployment of a commit stays on it when the pull request gets new commits before the clone.
	target := branch
	if commit != "HEAD" {
		target = commit
	}
	ref := "pull/" + number + "/head:" + branch
	if merge {
		ref = "merge-requests/" + number + "/head:" + branch
	}
	enter := "cd " + remote.Quote(i.Directory()) + " && "
	say := func() {
		plan.Commands = append(plan.Commands, Command{Text: i.inHelper("echo 'Checking out " + plan.Branch + "'")})
	}
	switch {
	case fromSource && a.Source.Class == GithubApp:
		plan.Branch = ref
		fetch := "git fetch"
		if i.Untrusted {
			fetch = git + " fetch"
		}
		plan.Commands = append(plan.Commands, Command{Text: i.inHelper(clone)}, Command{Text: i.inHelper(i.skipLFS() + enter + fetch + " origin " + remote.Quote(ref) + " && " + i.checkout(target, SSH(i.ID, "", ""), git))})
		return ""
	case a.Connected():
		plan.Branch = ref
		say()
		return clone + " && " + enter + git + " fetch origin " + remote.Quote(ref) + " && " + i.checkout(target, SSH(i.ID, "", ""), git)
	case fromSource && key == "":
		// PHP clones only the branch of a source without any credential.
		return clone
	}
	ssh := key
	if ssh == "" {
		ssh = SSH(i.ID, a.Port, OwnKey)
	}
	switch {
	case fromSource, i.Provider == "gitlab", i.Provider == "github", i.Provider == "gitea":
		plan.Branch = ref
		say()
		return clone + " && " + enter + ssh + " " + git + " fetch origin " + ref + " && " + i.checkout(target, ssh, git)
	case i.Provider == "bitbucket":
		say()
		return clone + " && " + enter + ssh + " " + i.checkout(commit, ssh, git)
	}
	return clone
}

func (i Import) skipLFS() string {
	if i.LFS {
		return ""
	}
	return "export GIT_LFS_SKIP_SMUDGE=1 && "
}

// clone is the clone with setGitImportSettings(). cloneSSH is the SSH command of the clone itself.
func (i Import) clone(key, cloneSSH, git, origin, commit string, public bool) string {
	directory := remote.Quote(i.Directory())
	depth, flags := "", ""
	if i.Shallow {
		depth = " --depth=1"
	}
	// An untrusted source fetches its submodules after the checkout of its own commit.
	if flags = depth; i.Submodules && !i.Untrusted {
		flags += " --recurse-submodules"
		if i.Shallow {
			flags += " --shallow-submodules"
		}
	}
	command := i.skipLFS()
	ssh := SSH(i.ID, "", "")
	if key != "" {
		ssh = key
	}
	if cloneSSH != "" {
		command += cloneSSH + " "
	}
	content := ssh
	if i.Untrusted {
		content = i.withoutKey()
	}
	command += git + " clone" + flags + " -b " + remote.Quote(i.Application.Text("git_branch")) + " -- " + remote.Quote(origin) + " " + directory
	enter := " && cd " + directory + " && "
	if commit != "HEAD" {
		checkout := ""
		if i.Untrusted {
			checkout = content + " "
		}
		command += enter + SelectCommit(commit, ssh, git, checkout, i.Shallow)
	}
	if i.Submodules && !i.Untrusted {
		command += enter + "if [ -f .gitmodules ]; then"
		if public {
			command += ` sed -i "s#[A-Za-z0-9._-]*@\(.*\):#https://\1/#g" ` + directory + "/.gitmodules || true &&"
		}
		command += " echo 'Updating submodules.' && " + git + " submodule sync && " + content + " " + git + " submodule update --init --recursive " + strings.TrimSpace(depth) + "; fi"
	}
	// "git lfs pull" opens an SSH session also without LFS files, which can hang. "git lfs ls-files" is offline.
	if i.LFS {
		command += enter + "if " + git + " lfs ls-files -n | grep -q .; then echo 'Downloading Git LFS objects.' && " + content + " " + git + " lfs pull; fi"
	}
	return command
}

var shortCommit = regexp.MustCompile(`\A[0-9a-fA-F]{7,39}\z`)

// SelectCommit is the part of setGitImportSettings() that selects a commit in the clone. checkout goes before each
// checkout command.
func SelectCommit(commit, ssh, git, checkout string, shallow bool) string {
	quoted := remote.Quote(commit)
	checkout += git + " -c advice.detachedHead=false checkout " + quoted + " >/dev/null 2>&1"
	fetch := ssh + " " + git + " fetch "
	const branches = "'+refs/heads/*:refs/remotes/origin/*'"
	switch {
	case !shallow:
		return "(" + checkout + " || (" + fetch + "origin " + quoted + " && " + checkout + "))"
	case shortCommit.MatchString(commit):
		// A server cannot fetch a short commit. The tips of the branches usually have it.
		return "echo 'Fetching the commit.' && " + fetch + "--depth=1 origin " + branches + " && (" + checkout +
			" || (echo 'The commit is not a branch tip. Fetching the full history.' && " + fetch + "--unshallow origin " + branches + " && " + checkout + "))"
	}
	return "echo 'Fetching the commit.' && " + fetch + "--depth=1 origin " + quoted + " && " + checkout
}

// checkout is buildGitCheckoutCommand().
func (i Import) checkout(target, ssh, git string) string {
	command := git + " checkout " + remote.Quote(target)
	if i.Untrusted {
		ssh = i.withoutKey()
		command = ssh + " " + command
	}
	if i.Submodules {
		command += " && " + ssh + " " + git + " submodule update --init --recursive"
	}
	return command
}

// withoutUser moves the credential out of the address, which git saves as the origin, to a header for the repository.
func (i Import) withoutUser(address string) (origin, options string) {
	scheme, rest, _ := strings.Cut(address, "://")
	authority, path := rest, ""
	if at := strings.IndexAny(rest, "/?#"); at >= 0 {
		authority, path = rest[:at], rest[at:]
	}
	user, password := "", ""
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		user, password, _ = strings.Cut(authority[:at], ":")
		authority = authority[at+1:]
	}
	if path == "/" {
		path = ""
	}
	origin = strings.ToLower(scheme) + "://" + authority + path
	if i.Access.PasswordOption() != "" {
		user, password = i.Application.Text("git_https_username"), i.Application.Text("git_https_password")
	}
	if php.Blank(user) && php.Blank(password) {
		return origin, ""
	}
	return origin, repositoryOptions(origin, user, password)
}
