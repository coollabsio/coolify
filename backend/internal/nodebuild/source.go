package nodebuild

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/gitclone"
	"app/internal/gitsource"
	"app/internal/outbound"
	"app/internal/remote"
	"app/models"
)

// Source is the Git source that reads a private repository. At most one field is set. Without one, the repository is public.
type Source struct{ GithubApp, GitlabApp, GiteaApp, PrivateKey *int64 }

func SourceOf(w *models.NodeWorkload) Source {
	return Source{w.GitHubAppID, w.GitLabAppID, w.GiteaAppID, w.PrivateKeyID}
}

func (s Source) label() string {
	switch {
	case s.GithubApp != nil:
		return "GitHub App"
	case s.GitlabApp != nil:
		return "GitLab App"
	case s.GiteaApp != nil:
		return "Gitea / Forgejo App"
	case s.PrivateKey != nil:
		return "deploy key"
	}
	return ""
}

// credential opens one repository. It is made for each build and never stored.
type credential struct {
	user, token, key string
	hosts            *hostKeys // Only with a key, because HTTPS has certificates.
}

// hostKeys are the SSH host keys that Git trusts. git adds the key of a new host to saved.
type hostKeys struct{ published, saved []string }

// secrets are the values that a log or an error must not show.
func (c credential) secrets() []string { return []string{c.token, c.key} }

// hostKeysFor has the keys that the providers publish, by the rules of the builds on v4 servers.
func hostKeysFor(ctx context.Context, s *apiwrite.Service) (*hostKeys, error) {
	cache, err := s.Cache()
	if err != nil {
		return nil, err
	}
	redis, ok := cache.(remote.RedisCache)
	if !ok {
		return &hostKeys{published: gitclone.PinnedKeys()}, nil
	}
	published, err := gitclone.ProviderHostKeys(ctx, redis)
	return &hostKeys{published: published}, err
}

var scpURL = regexp.MustCompile(`^(?:([A-Za-z0-9._-]+)@)?([A-Za-z0-9][A-Za-z0-9.-]*):([^:\s][^\s]*)$`)

// repositoryURL checks the form of a repository URL. An SSH address like git@host:path becomes a URL.
func repositoryURL(repository string) (*url.URL, error) {
	if strings.ContainsFunc(repository, func(char rune) bool { return char <= ' ' || char == 0x7f }) || strings.HasPrefix(repository, "-") {
		return nil, refuse("The repository URL is not valid.")
	}
	if match := scpURL.FindStringSubmatch(repository); match != nil && !strings.Contains(repository, "://") {
		return &url.URL{Scheme: "ssh", User: url.User(cmp.Or(match[1], "git")), Host: match[2], Path: "/" + match[3]}, nil
	}
	parsed, err := url.Parse(repository)
	if err != nil || parsed.Hostname() == "" || strings.HasPrefix(parsed.Hostname(), "-") || parsed.Scheme != "https" && parsed.Scheme != "ssh" {
		return nil, refuse("The repository URL is not valid. Use an https:// or an SSH URL.")
	}
	if _, password := parsed.User.Password(); password || parsed.Scheme == "https" && parsed.User != nil {
		return nil, refuse("Remove the user name and password from the repository URL.")
	}
	return parsed, nil
}

// SSHURL makes the address that a deploy key opens: https://host/owner/name becomes git@host:owner/name.git.
func SSHURL(repository string) string {
	parsed, err := url.Parse(repository)
	if err != nil || parsed.Scheme != "https" {
		return repository
	}
	return "git@" + parsed.Hostname() + ":" + strings.TrimSuffix(strings.Trim(parsed.Path, "/"), ".git") + ".git"
}

// credentialFor checks that the source belongs to the team and opens the repository, then asks it for a credential. The builder sends
// a token to the host of the repository, so this must be the host of the source. Call it without an open transaction.
func credentialFor(ctx context.Context, s *apiwrite.Service, team int64, source Source, repository string) (credential, error) {
	var none credential
	set := 0
	for _, id := range []*int64{source.GithubApp, source.GitlabApp, source.GiteaApp, source.PrivateKey} {
		if id != nil {
			set++
		}
	}
	if set > 1 {
		return none, refuse("The application has more than one Git source. Keep one.")
	}
	address, err := repositoryURL(repository)
	if err != nil {
		return none, err
	}
	label, https := source.label(), address.Scheme == "https"
	gone := refuse("The %s of this application is not available to its team.", label)
	switch {
	case set == 0 && !https:
		return none, refuse("A public repository needs an https:// URL.")
	case set == 0:
		return none, nil
	case source.PrivateKey != nil && https:
		return none, refuse("A deploy key needs an SSH repository URL.")
	case source.PrivateKey != nil:
		key, err := deployKey(s.Context(ctx), team, "id", *source.PrivateKey)
		if err != nil {
			return none, err
		}
		if key == nil {
			return none, gone
		}
		opened, err := key.PrivateKey.Open(s.Crypt)
		if err != nil {
			return none, err
		}
		hosts, err := hostKeysFor(s.Context(ctx), s)
		return credential{key: opened, hosts: hosts}, err
	case !https:
		return none, refuse("A %s needs an https:// repository URL.", label)
	}

	cache, err := s.Cache()
	if err != nil {
		return none, err
	}
	client := gitsource.ForJob(s, s.HTTP, cache)
	if source.GithubApp != nil {
		app, err := client.Github(ctx, *source.GithubApp)
		switch {
		case gitsource.ErrNotFound(err):
			return none, gone
		case err != nil:
			return none, err
		case app.TeamID != team && !app.SystemWide || app.Public || !app.Connected() || !app.HasKey():
			return none, gone
		}
		if _, err := pathUnder(app.HTMLURL, address, label); err != nil {
			return none, err
		}
		token, err := client.CloneToken(ctx, app)
		return credential{user: "x-access-token", token: token}, tokenError(label, err)
	}

	load, id := client.Gitlab, source.GitlabApp
	if source.GiteaApp != nil {
		load, id = client.Gitea, source.GiteaApp
	}
	app, err := load(ctx, *id)
	switch {
	case gitsource.ErrNotFound(err):
		return none, gone
	case err != nil:
		return none, err
	case app.TeamID != team && !app.SystemWide || app.Public || !app.Connected():
		return none, gone
	}
	under, err := pathUnder(app.HTMLURL, address, label)
	if err != nil {
		return none, err
	}
	allowed := app.AllowsOwner(strings.SplitN(under, "/", 2)[0])
	if app.Kind == "gitlab" {
		if allowed, err = groupAllows(s.Context(ctx), app.ID, path.Dir(under)); err != nil {
			return none, err
		}
	}
	if !allowed {
		return none, refuse("The %s is limited to repositories of other owners.", label)
	}
	token, err := client.AccessToken(ctx, app)
	return credential{user: "oauth2", token: token}, tokenError(label, err)
}

// tokenError shows why the provider gave no token. The user can correct most causes, such as a removed installation.
func tokenError(label string, err error) error {
	if err == nil {
		return nil
	}
	return refuse("The %s gave no access to the repository. %s", label, err.Error())
}

// groupAllows is GitlabApp::allowsRepositoryNamespace(): the groups of the source, with their subgroups.
func groupAllows(ctx context.Context, id int64, namespace string) (bool, error) {
	app, err := models.First[models.GitlabApp](ctx, "", "id=$1", id)
	if err != nil || app == nil {
		return false, err
	}
	namespace, limited := strings.ToLower(namespace), false
	for group := range strings.SplitSeq(text(app.GroupName), ",") {
		if group = strings.ToLower(strings.Trim(group, " \t\r\n\x00\v/")); group == "" || group == "0" {
			continue
		}
		if namespace == group || strings.HasPrefix(namespace, group+"/") {
			return true, nil
		}
		limited = true
	}
	return !limited, nil
}

// pathUnder is the path of the repository below the page of its source, without ".git": owner/name.
func pathUnder(page string, repository *url.URL, label string) (string, error) {
	source, err := url.Parse(page)
	if err != nil || source.Scheme != "https" || source.Host == "" {
		return "", refuse("Cluster builds need a %s with an https:// source URL.", label)
	}
	if !strings.EqualFold(source.Host, repository.Host) {
		return "", refuse("The repository must be on the host of the %s (%s).", label, source.Host)
	}
	under, prefix := strings.Trim(repository.Path, "/"), strings.Trim(source.Path, "/")
	wrong := refuse("The repository must be a repository URL under %s.", strings.TrimRight(page, "/"))
	if prefix != "" {
		if len(under) <= len(prefix) || !strings.EqualFold(under[:len(prefix)+1], prefix+"/") {
			return "", wrong
		}
		under = under[len(prefix)+1:]
	}
	if len(under) > 4 && strings.EqualFold(under[len(under)-4:], ".git") {
		under = under[:len(under)-4]
	}
	parts := strings.Split(under, "/")
	if len(parts) < 2 || slices.ContainsFunc(parts, func(part string) bool { return part == "" || part == "." || part == ".." }) {
		return "", wrong
	}
	return under, nil
}

var refLine = regexp.MustCompile(`(?m)^([0-9a-f]{40}|[0-9a-f]{64})\t(.+)$`)

// resolveCommit reads the commit of a branch, or of a full ref such as refs/pull/12/head.
func resolveCommit(ctx context.Context, client *outbound.Client, repository, branch string, login credential) (string, error) {
	ref := branch
	if !strings.HasPrefix(branch, "refs/") {
		ref = "refs/heads/" + branch
	}
	output, err := git(ctx, client, repository, login, "ls-remote", "--", repository, ref)
	if err != nil {
		return "", err
	}
	for _, match := range refLine.FindAllStringSubmatch(output, -1) {
		if match[2] == ref {
			return match[1], nil
		}
	}
	if ref == branch {
		return "", refuse("The ref %s does not exist in the repository.", ref)
	}
	return "", refuse("The branch %s does not exist in the repository.", branch)
}

const gitTime = 30 * time.Second

const hostKeyHint = "The Git server sent an SSH host key that is not the saved or published key. This can be an attack. Ask the administrator of the Git server if the key changed. " +
	"If it did, replace the key in Git Source > SSH host keys. For a stack, replace the key on the General page of the stack, in its Git section under SSH host keys. When you empty the field, Coolify trusts the next key that it gets."

// git runs one git command, see open.
func git(ctx context.Context, client *outbound.Client, repository string, login credential, arguments ...string) (string, error) {
	at, err := open(ctx, client, repository, login)
	if err != nil {
		return "", err
	}
	defer at.close()
	return at.git(ctx, gitTime, arguments...)
}

// workspace is an empty directory of the Coolify server in which git can read one repository.
type workspace struct {
	directory, knownHosts string
	env, options          []string
	login                 credential
}

func (w *workspace) close() { os.RemoveAll(w.directory) }

// open prepares git for a repository. The token is in an environment variable and the key in a file of the workspace, so neither is in the
// arguments. Git connects only to the addresses that passed the check of the host.
func open(ctx context.Context, client *outbound.Client, repository string, login credential) (_ *workspace, err error) {
	address, err := repositoryURL(repository)
	if err != nil {
		return nil, err
	}
	port := address.Port()
	probe := "https://" + address.Host + "/"
	rule := client.GitSource()
	target, err := client.Resolve(ctx, rule, probe)
	if err != nil {
		return nil, refuse("Coolify cannot read the repository. %s", clusternode.Limit(err.Error(), 500))
	}
	ips := make([]string, len(target.IPs))
	for i, ip := range target.IPs {
		ips[i] = ip.String()
	}

	directory, err := os.MkdirTemp("", "coolify-git-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(directory)
		}
	}()
	knownHosts := path.Join(directory, "known_hosts")
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + directory, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/bin/false", "SSH_ASKPASS=/bin/false",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=https:ssh", "GIT_LITERAL_PATHSPECS=1"}
	var options []string
	option := func(name, value string) { options = append(options, "-c", name+"="+value) }
	if address.Scheme == "https" {
		if len(ips) > 0 {
			option("http.curloptResolve", fmt.Sprintf("%s:%s:%s", address.Hostname(), cmp.Or(port, "443"), strings.Join(ips, ",")))
		}
		if !rule.AllowPrivate {
			option("http.followRedirects", "false") // The check does not cover the target of a redirect.
		}
		if login.token != "" {
			env = append(env, "COOLIFY_GIT_USERNAME="+login.user, "COOLIFY_GIT_TOKEN="+login.token)
			option("credential.https://"+address.Host+".helper", `!f() { echo "username=$COOLIFY_GIT_USERNAME"; echo "password=$COOLIFY_GIT_TOKEN"; }; f`)
		}
	} else {
		file := path.Join(directory, "key")
		if err := os.WriteFile(file, []byte(strings.TrimRight(login.key, "\r\n ")+"\n"), 0o600); err != nil {
			return nil, err
		}
		if err := os.WriteFile(knownHosts, []byte(strings.Join(slices.Concat(login.hosts.published, login.hosts.saved), "\n")+"\n"), 0o600); err != nil {
			return nil, err
		}
		check := "accept-new"
		if slices.Contains(gitclone.PinnedHosts(), strings.ToLower(address.Hostname())) {
			check = "yes"
		}
		// Without the alias, SSH looks for the key of the IP address.
		alias := strings.ToLower(address.Hostname())
		if port != "" && port != "22" {
			alias = "[" + alias + "]:" + port
		}
		ssh := "ssh -F /dev/null -i " + remote.Quote(file) + " -o IdentitiesOnly=yes -o StrictHostKeyChecking=" + check + " -o UserKnownHostsFile=" + remote.Quote(knownHosts) +
			" -o HostKeyAlias=" + remote.Quote(alias) + " -o LogLevel=ERROR -o BatchMode=yes -o ConnectTimeout=20"
		if len(ips) > 0 {
			ssh += " -o HostName=" + remote.Quote(ips[0])
		}
		env = append(env, "GIT_SSH_COMMAND="+ssh, "GIT_SSH_VARIANT=ssh")
	}

	return &workspace{directory, knownHosts, env, options, login}, nil
}

func (w *workspace) git(ctx context.Context, limit time.Duration, arguments ...string) (string, error) {
	login := w.login
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	command := exec.CommandContext(ctx, "git", slices.Concat(w.options, arguments)...)
	command.Dir, command.Env, command.WaitDelay = w.directory, w.env, 5*time.Second
	var output, problem bytes.Buffer
	command.Stdout, command.Stderr = &output, &problem
	err := command.Run()
	if err == nil {
		if login.hosts != nil {
			known, err := os.ReadFile(w.knownHosts)
			if err != nil {
				return "", err
			}
			login.hosts.saved = slices.DeleteFunc(gitclone.SavedHostKeys(string(known)), func(line string) bool { return slices.Contains(login.hosts.published, line) })
		}
		return output.String(), nil
	}
	if _, failed := errors.AsType[*exec.ExitError](err); !failed && ctx.Err() == nil {
		return "", err
	}
	hint := "Check that it is public and the URL is correct."
	switch {
	case login.token != "":
		hint = "Check the URL and that the Git source can access the repository."
	case login.key != "":
		hint = "Check the URL and that the deploy key is added to the repository."
	}
	if text := problem.String(); login.hosts != nil && (strings.Contains(text, "Host key verification failed") || strings.Contains(text, "REMOTE HOST IDENTIFICATION HAS CHANGED")) {
		hint = hostKeyHint
	}
	reason := strings.TrimSpace(remote.Redact(problem.String(), nil, login.secrets()))
	if ctx.Err() != nil {
		reason = "no answer in " + strconv.Itoa(int(limit.Seconds())) + " seconds"
	}
	if reason != "" {
		hint += " Git said: " + clusternode.Limit(reason, 500)
	}
	return "", refuse("Coolify cannot read the repository. %s", hint)
}

// Label is the name of a source type for the user.
func Label(sourceType string) string {
	switch sourceType {
	case Dockerfile:
		return "Dockerfile"
	case Railpack:
		return "Railpack"
	case Static:
		return "Static"
	case Inline:
		return "Dockerfile without Git"
	}
	return "Docker image"
}

// WebURL is the page of a repository, without a login. It is "" when the address has no page.
func WebURL(repository string) string {
	repository = strings.TrimSpace(repository)
	address, err := url.Parse(cmp.Or(gitsource.HTTPSURL(repository), repository))
	if err != nil || address.Host == "" || address.Scheme != "http" && address.Scheme != "https" {
		return ""
	}
	address.User = nil
	return strings.TrimRight(strings.TrimSuffix(strings.TrimRight(address.String(), "/"), ".git"), "/")
}

var commitPattern = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)

// CommitURL is the page of the commit of a build, or "".
func CommitURL(build *models.NodeBuild) string {
	page := WebURL(text(build.GitRepository))
	if page == "" || !commitPattern.MatchString(text(build.CommitSha)) {
		return ""
	}
	if strings.Contains(page, "bitbucket") {
		return page + "/commits/" + *build.CommitSha
	}
	return page + "/commit/" + *build.CommitSha
}
