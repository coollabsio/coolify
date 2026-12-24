package loadcompose

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/gitsource"
	"app/internal/phpvalue"
	"app/internal/remote"
)

// repository holds how the server reaches the Git repository of an application, with the credentials.
type repository struct {
	app      *apiwrite.Record
	id       string // Of the checkout, in the names of its files.
	location string // The argument of git clone and git ls-remote.
	options  string // git -c options with a credential.
	// probeOptions are the options of git ls-remote, whose address can have the credential already.
	probeOptions string
	ssh          string // GIT_SSH_COMMAND="..." of a clone with a key.
	probeSSH     string // The same for git ls-remote.
	keySetup     string // Commands that write the private key.
	hosts        string // Commands that write the SSH configuration.
	// deployKey tells that the application clones with its own private key.
	deployKey bool
}

var (
	sshAddress = regexp.MustCompile(`.*@.*:.*`)
	scpAddress = regexp.MustCompile(`^([A-Za-z0-9._-]+)@(\[[0-9A-Fa-f:.]+\]|[^:\[\]]+):(?:(\d+)/)?(.+)$`)
	webAddress = regexp.MustCompile(`(?i)\Ahttps?://`)
)

const (
	githubApp = `App\Models\GithubApp`
	gitlabApp = `App\Models\GitlabApp`
	giteaApp  = `App\Models\GiteaApp`
)

// source is the row of the GitHub, GitLab or Gitea source.
type source struct {
	class, htmlURL string
	user           string // custom_user
	port           sql.NullInt64
	team           int64
	key            sql.NullInt64
	id             int64
}

func loadSource(ctx context.Context, db *sql.DB, app *apiwrite.Record) (*source, error) {
	s := &source{class: app.Text("source_type"), id: apiwrite.Int(app.Raw("source_id"))}
	table := map[string]string{githubApp: "github_apps", gitlabApp: "gitlab_apps", giteaApp: "gitea_apps"}[s.class]
	if table == "" || app.Raw("source_id") == nil {
		return nil, nil
	}
	err := db.QueryRowContext(ctx, "SELECT html_url,coalesce(custom_user,''),custom_port,team_id,private_key_id FROM "+table+" WHERE id=$1", s.id).
		Scan(&s.htmlURL, &s.user, &s.port, &s.team, &s.key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return s, err
}

// address is convertGitUrl(): the repository and the SSH port of git. The port is empty without one.
func address(text string, deployKey bool, src *source) (location, port string) {
	location, port = text, "22"
	if deployKey && src != nil && !sshAddress.MatchString(text) {
		// The user gave an HTTP URL or a path where a key needs an SSH address.
		host, _ := phpvalue.ParseURL(src.htmlURL)
		port = ""
		if src.port.Valid {
			port = strconv.FormatInt(src.port.Int64, 10)
		}
		if host.Host != "" {
			location = "ssh://" + src.user + "@" + host.Host + ":" + port + "/" + text
			if port == "22" {
				location = src.user + "@" + host.Host + ":" + text
			}
		}
	}
	if strings.Contains(location, "://") {
		if parsed, ok := phpvalue.ParseURL(location); ok && parsed.HasPort {
			port = strconv.Itoa(parsed.Port)
		}
		return location, port
	}
	if parts := scpAddress.FindStringSubmatch(location); parts != nil && parts[3] != "" {
		host, path := php.TrimSpace(parts[2]), strings.TrimLeft(parts[4], "/")
		if host != "" && path != "" {
			return parts[1] + "@" + host + ":" + path, parts[3]
		}
	}
	return location, port
}

// newRepository collects the credentials as Application::generateGitImportCommands() does. It can ask the Git provider
// for a token.
func newRepository(ctx context.Context, d *Deps, app *apiwrite.Record, id string) (*repository, error) {
	r := &repository{app: app, id: id}
	src, err := loadSource(ctx, d.DB, app)
	if err != nil {
		return nil, err
	}
	keyID := app.Raw("private_key_id")
	// The key of localhost (id 0) counts only without a source.
	r.deployKey = keyID != nil && (apiwrite.Int(keyID) > 0 || src == nil && apiwrite.Int(keyID) == 0)
	if src == nil && !r.deployKey && !apiwrite.Blank(app.Raw("source_type")) && app.Raw("source_id") != nil {
		class := app.Text("source_type")
		name, known := map[string]string{githubApp: "GitHub App", gitlabApp: "GitLab App", giteaApp: "Gitea App"}[class]
		if !known {
			name = class[strings.LastIndex(class, `\`)+1:]
		}
		return nil, fmt.Errorf("The Git source of this application (%s with ID %d) does not exist. Select a Git source on the Source page of the application, then deploy again.", name, apiwrite.Int(app.Raw("source_id")))
	}
	location, port := address(app.Text("git_repository"), r.deployKey, src)
	r.location = location
	usesSSH := !webAddress.MatchString(app.Text("git_repository"))
	switch {
	case r.deployKey:
		usesSSH = true
		key, err := privateKey(ctx, d, "id=$1", apiwrite.Int(keyID))
		if err != nil {
			return nil, err
		}
		if key == nil {
			return nil, errors.New("Private key not found. Please add a private key to the application and try again.")
		}
		r.useKey(*key, port)
	case src == nil:
		r.options = basicAuth(app)
		r.probeOptions = r.options
		if usesSSH {
			r.probeSSH = r.sshCommand(port) + ` -i /root/.ssh/id_rsa" `
		}
	case src.class == githubApp:
		usesSSH = false
		err = r.useGithub(ctx, d, src)
	default:
		connected, tokenErr := r.useOAuth(ctx, d, src)
		if err = tokenErr; connected {
			usesSSH = false
		}
	}
	if err != nil || !usesSSH {
		return r, err
	}
	provider, err := providerHostKeys(ctx, d.Cache)
	r.hosts = "trap 'rm -f " + configFile(id) + " " + knownHostsFile(id) + "' EXIT && " + sshSetup(id, provider, savedHostKeys(app.Text("git_ssh_known_hosts"))) + " && "
	return r, err
}

func privateKey(ctx context.Context, d *Deps, where string, args ...any) (key *string, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		rows, err := u.List("private_key", "id", where, args...)
		if len(rows) > 0 {
			key = new(rows[0].Text("private_key"))
		}
		return err
	})
	return key, err
}

// sshCommand is the start of gitSshCommand() in GIT_SSH_COMMAND, without the closing quote.
func (r *repository) sshCommand(port string) string {
	command := `GIT_SSH_COMMAND="ssh -F ` + configFile(r.id) + " -o ConnectTimeout=30 -o ServerAliveInterval=15 -o ServerAliveCountMax=4"
	if port != "" {
		command += " -p " + port + " -o Port=" + port
	}
	return command + " -o LogLevel=ERROR"
}

// useKey is gitSshKeySetupCommands(). The key exists until the script exits.
func (r *repository) useKey(key, port string) {
	file := "/root/.ssh/id_rsa_coolify_" + r.id
	r.ssh = r.sshCommand(port) + " -i " + file + ` -o IdentitiesOnly=yes" `
	r.probeSSH = r.ssh
	r.keySetup = "trap 'rm -f " + file + " " + configFile(r.id) + " " + knownHostsFile(r.id) + "' EXIT && mkdir -p /root/.ssh && echo '" + encoded(key) +
		"' | base64 -d | tee " + file + " > /dev/null && chmod 600 " + file + " && "
}

func (r *repository) useGithub(ctx context.Context, d *Deps, src *source) error {
	client := gitsource.ForJob(d.Write, d.HTTP, d.Remote.Cache)
	github, err := client.Github(ctx, src.id)
	if err != nil {
		return err
	}
	if github.Public {
		r.location = src.htmlURL + "/" + r.location
		return nil
	}
	token, err := client.InstallationToken(ctx, github, 0)
	if err != nil {
		return err
	}
	base, _ := phpvalue.ParseURL(sanitizedURL(src.htmlURL))
	r.useToken("x-access-token", token, base.Scheme, base.Host, base.Host, "/", src.user)
	return nil
}

// useOAuth uses the token of a connected GitLab or Gitea source, or else its private key.
func (r *repository) useOAuth(ctx context.Context, d *Deps, src *source) (connected bool, err error) {
	client := gitsource.ForJob(d.Write, d.HTTP, d.Remote.Cache)
	load := client.Gitlab
	if src.class == giteaApp {
		load = client.Gitea
	}
	app, err := load(ctx, src.id)
	if err != nil {
		return false, err
	}
	if app.Connected() {
		token, err := client.AccessToken(ctx, app)
		if err != nil {
			return true, err
		}
		base, _ := phpvalue.ParseURL(sanitizedURL(src.htmlURL))
		host := base.Host
		if base.HasPort {
			host += ":" + strconv.Itoa(base.Port)
		}
		r.useToken("oauth2", token, base.Scheme, host, base.Host, strings.TrimRight(base.Path, "/")+"/", src.user)
		r.location += ".git"
		return true, nil
	}
	if !src.key.Valid {
		return false, nil
	}
	// A key of another team does not count.
	key, err := privateKey(ctx, d, "id=$1 AND team_id=$2", src.key.Int64, src.team)
	if key != nil && *key != "" {
		port := "22"
		if src.port.Valid {
			port = strconv.FormatInt(src.port.Int64, 10)
		}
		r.useKey(*key, port)
	}
	return false, err
}

// useToken sends the token with each git command, also for submodules on the same host. A submodule with an SSH
// address changes to HTTPS, because the token works only there.
func (r *repository) useToken(user, token, scheme, host, sshHost, path, sshUser string) {
	if php.Blank(sshUser) {
		sshUser = "git"
	}
	base := scheme + "://" + user + ":" + strings.ReplaceAll(url.QueryEscape(token), "+", "%20") + "@" + host + path
	var options []string
	for _, prefix := range []string{scheme + "://" + host + path, sshUser + "@" + sshHost + ":", "ssh://" + sshUser + "@" + sshHost + "/"} {
		options = append(options, "-c "+remote.Quote("url."+base+".insteadOf="+prefix))
	}
	r.options = strings.Join(options, " ") + " "
	r.location = base + r.location
}

// basicAuth is gitHttpsCredentialConfigOption(): the credential goes only to the host of the repository.
func basicAuth(app *apiwrite.Record) string {
	password := app.Text("git_https_password")
	address, _ := phpvalue.ParseURL(app.Text("git_repository"))
	scheme := strings.ToLower(address.Scheme)
	if php.Blank(password) || scheme != "http" && scheme != "https" || php.Blank(address.Host) {
		return ""
	}
	port := ""
	if address.HasPort {
		port = ":" + strconv.Itoa(address.Port)
	}
	return "-c " + remote.Quote("http."+scheme+"://"+address.Host+port+"/.extraHeader=Authorization: Basic "+encoded(app.Text("git_https_username")+":"+password)) + " "
}

// sanitizedURL is filter_var(..., FILTER_SANITIZE_URL).
func sanitizedURL(text string) string {
	return strings.Map(func(r rune) rune {
		if r <= ' ' || r > '~' {
			return -1
		}
		return r
	}, text)
}

// probe is the command of getGitRemoteStatus(): it fails when the server cannot read the branch of the repository.
func (r *repository) probe() string {
	return r.hosts + r.keySetup + r.probeSSH + "git " + r.probeOptions + "ls-remote -- " + remote.Quote(r.location) + " " + remote.Quote("refs/heads/"+r.app.Text("git_branch"))
}

// git is the git command with the credentials, for later steps in the script of the clone.
func (r *repository) git() string { return strings.TrimRight(r.ssh+"git "+r.options, " ") }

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
	command := "export GIT_LFS_SKIP_SMUDGE=1 && " + r.ssh + "git " + r.options + "clone" + flags + " --no-checkout -b " + remote.Quote(r.app.Text("git_branch")) + " -- " +
		remote.Quote(r.location) + " " + remote.Quote(directory)
	if commit := r.app.Text("git_commit_sha"); php.Truthy(commit) && commit != "HEAD" {
		command += " && cd " + remote.Quote(directory) + " && " + r.commit(remote.Quote(commit), shortCommit.MatchString(commit), shallow)
	}
	quiet := " clone --quiet "
	if !withContents {
		quiet = " clone --quiet --filter=blob:none "
	}
	return "exec >&2 && " + r.hosts + strings.ReplaceAll(r.keySetup+command, " clone ", quiet)
}

var shortCommit = regexp.MustCompile(`\A[0-9a-fA-F]{7,39}\z`)

// commit is the part of setGitImportSettings() that selects the commit of the settings.
func (r *repository) commit(commit string, short, shallow bool) string {
	git, ssh := "git "+r.options, r.ssh
	if ssh == "" {
		ssh = r.sshCommand("") + `" `
	}
	checkout := git + "-c advice.detachedHead=false checkout " + commit + " >/dev/null 2>&1"
	const branches = "'+refs/heads/*:refs/remotes/origin/*'"
	switch {
	case !shallow:
		return "(" + checkout + " || (" + ssh + git + "fetch origin " + commit + " && " + checkout + "))"
	case short:
		// A server cannot fetch a short commit. The tips of the branches usually have it.
		return "echo 'Fetching the commit.' && " + ssh + git + "fetch --depth=1 origin " + branches + " && (" + checkout +
			" || (echo 'The commit is not a branch tip. Fetching the full history.' && " + ssh + git + "fetch --unshallow origin " + branches + " && " + checkout + "))"
	}
	return "echo 'Fetching the commit.' && " + ssh + git + "fetch --depth=1 origin " + commit + " && " + checkout
}
