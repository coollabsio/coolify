package loadcompose

import (
	"context"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/gitclone"
	"app/internal/gitsource"
	"app/internal/remote"
)

// repository holds how the server reaches the Git repository of an application, with the credentials.
type repository struct {
	app      *apiwrite.Record
	id       string // Of the checkout, in the names of its files.
	location string // The argument of git clone and git ls-remote.
	git      string // git with the -c options of a credential.
	// probeGit is git for git ls-remote, whose address can have the credential already.
	probeGit string
	ssh      string // GIT_SSH_COMMAND="..." of a clone, with a key or the saved host keys.
	probeSSH string // The same for git ls-remote.
	keySetup string // Commands that write the private key.
	hosts    string // Commands that write the SSH configuration.
	// deployKey tells that the application clones with its own private key.
	deployKey bool
}

// newRepository collects the credentials as Application::generateGitImportCommands() does. It can ask the Git provider
// for a token.
func newRepository(ctx context.Context, d *Deps, app *apiwrite.Record, id string) (*repository, error) {
	credentials := d.Credentials
	if credentials == nil {
		credentials = &gitclone.Credentials{DB: d.DB, Write: d.Write, Client: gitsource.ForJob(d.Write, d.HTTP, d.Remote.Cache)}
	}
	a, err := credentials.Access(ctx, app)
	if err != nil {
		return nil, err
	}
	r := &repository{app: app, id: id, location: a.Repository, git: "git", probeGit: "git", deployKey: a.DeployKey}
	switch {
	case a.Public:
		r.location = a.Source.HTMLURL + "/" + a.Repository
	case a.Connected():
		r.location = a.TokenURL() + a.Repository
		if a.Source.Class != gitclone.GithubApp {
			r.location += ".git"
		}
		r.git += " " + a.TokenOptions()
	case a.Key != nil:
		r.useKey(*a.Key, a.KeyPort)
	case a.Source == nil:
		if option := a.PasswordOption(); option != "" {
			r.git += " " + option
			r.probeGit = r.git
		}
	}
	if a.UsesSSH() {
		// The clone checks the host key like the ls-remote before it. A port here would replace the ports of the
		// submodules, so it is set only when address() removed it from the repository address.
		clonePort := ""
		if a.Repository != app.Text("git_repository") {
			clonePort = a.Port
		}
		// A source without a key that it can use gets no SSH command, as in a deployment.
		if a.Key == nil && a.Source == nil {
			r.probeSSH = gitclone.SSH(id, a.Port, gitclone.OwnKey) + " "
			r.ssh = gitclone.SSH(id, clonePort, gitclone.OwnKey) + " "
		}
	}
	if !a.UsesSSH() {
		return r, nil
	}
	provider, err := gitclone.ProviderHostKeys(ctx, d.Cache)
	r.hosts = "trap 'rm -f " + gitclone.ConfigFile(id) + " " + gitclone.KnownHostsFile(id) + "' EXIT && " +
		gitclone.SetupServer(id, provider, gitclone.SavedHostKeys(app.Text("git_ssh_known_hosts"))) + " && "
	return r, err
}

// useKey is gitSshKeySetupCommands(). The key exists until the script exits.
func (r *repository) useKey(key, port string) {
	file := gitclone.KeyFile(r.id)
	r.ssh = gitclone.SSHWithKey(r.id, port) + " "
	r.probeSSH = r.ssh
	r.keySetup = "trap 'rm -f " + file + " " + gitclone.ConfigFile(r.id) + " " + gitclone.KnownHostsFile(r.id) + "' EXIT && mkdir -p /root/.ssh && " +
		gitclone.Write(key, file) + " && chmod 600 " + file + " && "
}

// probe is the command of getGitRemoteStatus(): it fails when the server cannot read the branch of the repository.
func (r *repository) probe() string {
	return r.hosts + r.keySetup + r.probeSSH + r.probeGit + " ls-remote -- " + remote.Quote(r.location) + " " + remote.Quote("refs/heads/"+r.app.Text("git_branch"))
}

// gitCommand is the git command with the credentials, for later steps in the script of the clone.
func (r *repository) gitCommand() string { return r.ssh + r.git }

// clone is serverCheckout(): it clones the repository without a checkout. Without file contents, git downloads the
// content of a file when a later step reads it.
func (r *repository) clone(directory string, shallow, submodules, withContents bool) string {
	flags := ""
	if shallow {
		flags = " --depth=1"
	}
	if submodules {
		flags += " --recurse-submodules"
		if shallow {
			flags += " --shallow-submodules"
		}
	}
	command := "export GIT_LFS_SKIP_SMUDGE=1 && " + r.gitCommand() + " clone" + flags + " --no-checkout -b " + remote.Quote(r.app.Text("git_branch")) + " -- " +
		remote.Quote(r.location) + " " + remote.Quote(directory)
	if commit := r.app.Text("git_commit_sha"); php.Truthy(commit) && commit != "HEAD" {
		// Only the clone uses the key of root.
		ssh := gitclone.SSH(r.id, "", "")
		if r.keySetup != "" {
			ssh = strings.TrimSuffix(r.ssh, " ")
		}
		command += " && cd " + remote.Quote(directory) + " && " + gitclone.SelectCommit(commit, ssh, r.git, "", shallow)
	}
	quiet := " clone --quiet "
	if !withContents {
		quiet = " clone --quiet --filter=blob:none "
	}
	return "exec >&2 && " + r.hosts + strings.ReplaceAll(r.keySetup+command, " clone ", quiet)
}
