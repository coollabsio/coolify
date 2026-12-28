// Package gitclone builds the git commands that read the repository of an application, with the credentials of its Git
// source. It ports these parts of App\Models\Application and of bootstrap/helpers/applications.php.
package gitclone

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
	"app/models"
)

var (
	sshAddress = regexp.MustCompile(`.*@.*:.*`)
	scpAddress = regexp.MustCompile(`^([A-Za-z0-9._-]+)@(\[[0-9A-Fa-f:.]+\]|[^:\[\]]+):(?:(\d+)/)?(.+)$`)
	webAddress = regexp.MustCompile(`(?i)\Ahttps?://`)
)

const (
	GithubApp = `App\Models\GithubApp`
	GitlabApp = `App\Models\GitlabApp`
	GiteaApp  = `App\Models\GiteaApp`
)

// Source is the row of the GitHub, GitLab or Gitea source.
type Source struct {
	Class, HTMLURL string
	User           string // custom_user
	Port           sql.NullInt64
	team           int64
	key            sql.NullInt64
	id             int64
}

func loadSource(ctx context.Context, db *sql.DB, app *apiwrite.Record) (*Source, error) {
	s := &Source{Class: app.Text("source_type"), id: apiwrite.Int(app.Raw("source_id"))}
	table := map[string]string{GithubApp: "github_apps", GitlabApp: "gitlab_apps", GiteaApp: "gitea_apps"}[s.Class]
	if table == "" || app.Raw("source_id") == nil {
		return nil, nil
	}
	err := db.QueryRowContext(ctx, "SELECT html_url,coalesce(custom_user,''),custom_port,team_id,private_key_id FROM "+table+" WHERE id=$1", s.id).
		Scan(&s.HTMLURL, &s.User, &s.Port, &s.team, &s.key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return s, err
}

func number(port sql.NullInt64, fallback string) string {
	if !port.Valid {
		return fallback
	}
	return strconv.FormatInt(port.Int64, 10)
}

// address is convertGitUrl(): the repository and the SSH port of git. The port is empty without one.
func address(text string, deployKey bool, src *Source) (location, port string) {
	location, port = text, "22"
	if deployKey && src != nil && !sshAddress.MatchString(text) {
		// The user gave an HTTP URL or a path where a key needs an SSH address.
		host, _ := phpvalue.ParseURL(src.HTMLURL)
		port = number(src.Port, "")
		if host.Host != "" {
			location = "ssh://" + src.User + "@" + host.Host + ":" + port + "/" + text
			if port == "22" {
				location = src.User + "@" + host.Host + ":" + text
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

// Credentials reads the keys and tokens of one application. It keeps them for the next command, so a deployment asks
// GitHub for one token only.
type Credentials struct {
	DB     *sql.DB
	Write  *apiwrite.Service
	Client *gitsource.Client

	place          *Access
	key, sourceKey *string // The key of the application and the key of its source.
	github         *gitsource.Github
	oauth          *gitsource.OAuth
}

// Access is how git reaches the repository of an application.
type Access struct {
	Source *Source // nil without one, or when its row is gone.
	// DeployKey tells that the application clones with its own private key.
	DeployKey bool
	// Repository and Port are customRepository(). The port is empty without one.
	Repository, Port string

	// Key is the private key for SSH, and KeyPort its port.
	Key     *string
	KeyPort string
	// Public is a public GitHub repository.
	Public bool
	// Token reads the repositories of the source over HTTPS, as User.
	User, Token string

	app *apiwrite.Record
}

// Locate gives the repository without the credentials.
func (c *Credentials) Locate(ctx context.Context, app *apiwrite.Record) (Access, error) {
	if c.place != nil {
		return *c.place, nil
	}
	src, err := loadSource(ctx, c.DB, app)
	if err != nil {
		return Access{}, err
	}
	a := Access{Source: src, app: app}
	keyID := app.Raw("private_key_id")
	// The key of localhost (id 0) counts only without a source.
	a.DeployKey = keyID != nil && (apiwrite.Int(keyID) > 0 || src == nil && apiwrite.Int(keyID) == 0)
	a.Repository, a.Port = address(app.Text("git_repository"), a.DeployKey, src)
	c.place = &a
	return a, nil
}

// Access gives the repository with the credentials. It can ask the Git provider for a token.
func (c *Credentials) Access(ctx context.Context, app *apiwrite.Record) (Access, error) {
	a, err := c.Locate(ctx, app)
	if err != nil {
		return a, err
	}
	if a.Source == nil && !a.DeployKey && !apiwrite.Blank(app.Raw("source_type")) && app.Raw("source_id") != nil {
		class := app.Text("source_type")
		name, known := map[string]string{GithubApp: "GitHub App", GitlabApp: "GitLab App", GiteaApp: "Gitea App"}[class]
		if !known {
			name = class[strings.LastIndex(class, `\`)+1:]
		}
		return a, fmt.Errorf("The Git source of this application (%s with ID %d) does not exist. Select a Git source on the Source page of the application, then deploy again.", name, apiwrite.Int(app.Raw("source_id")))
	}
	switch {
	case a.DeployKey:
		a.KeyPort = a.Port
		if a.Key, err = c.ApplicationKey(ctx, app); err == nil && a.Key == nil {
			err = errors.New("Private key not found. Please add a private key to the application and try again.")
		}
	case a.Source == nil:
	case a.Source.Class == GithubApp:
		err = c.useGithub(ctx, &a)
	default:
		err = c.useOAuth(ctx, &a)
	}
	return a, err
}

// ApplicationKey is the private key that the application selects, or nil.
func (c *Credentials) ApplicationKey(ctx context.Context, app *apiwrite.Record) (*string, error) {
	id := app.Raw("private_key_id")
	if id == nil || c.key != nil {
		return c.key, nil
	}
	var err error
	c.key, err = c.privateKey(ctx, "id=$1", apiwrite.Int(id))
	return c.key, err
}

func (c *Credentials) privateKey(ctx context.Context, where string, args ...any) (key *string, err error) {
	err = c.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		rows, err := models.List[models.PrivateKey](u.Ctx, "id", where, args...)
		if len(rows) > 0 {
			key = new(rows[0].PrivateKey.Text(u.Crypt))
		}
		return err
	})
	return key, err
}

// Github is the GitHub source of the application. It keeps its token.
func (c *Credentials) Github(ctx context.Context, src *Source) (*gitsource.Github, error) {
	if c.github != nil {
		return c.github, nil
	}
	github, err := c.Client.Github(ctx, src.id)
	if err == nil {
		c.github = github
	}
	return github, err
}

func (c *Credentials) useGithub(ctx context.Context, a *Access) error {
	github, err := c.Github(ctx, a.Source)
	if err != nil {
		return err
	}
	if a.Public = github.Public; a.Public {
		return nil
	}
	a.User = "x-access-token"
	a.Token, err = c.Client.InstallationToken(ctx, github, 0)
	return err
}

// useOAuth uses the token of a connected GitLab or Gitea source, or else its private key.
func (c *Credentials) useOAuth(ctx context.Context, a *Access) (err error) {
	if c.oauth == nil {
		load := c.Client.Gitlab
		if a.Source.Class == GiteaApp {
			load = c.Client.Gitea
		}
		if c.oauth, err = load(ctx, a.Source.id); err != nil {
			c.oauth = nil
			return err
		}
	}
	if c.oauth.Connected() {
		a.User = "oauth2"
		a.Token, err = c.Client.AccessToken(ctx, c.oauth)
		return err
	}
	if !a.Source.key.Valid {
		return nil
	}
	if c.sourceKey == nil {
		// A key of another team does not count.
		if c.sourceKey, err = c.privateKey(ctx, "id=$1 AND team_id=$2", a.Source.key.Int64, a.Source.team); err != nil {
			return err
		}
	}
	if c.sourceKey != nil && php.Truthy(*c.sourceKey) {
		a.Key, a.KeyPort = c.sourceKey, number(a.Source.Port, "22")
	}
	return nil
}

// Connected tells that a token of the source reads the repository.
func (a Access) Connected() bool { return a.User != "" }

// UsesSSH is gitUsesSsh().
func (a Access) UsesSSH() bool {
	if a.DeployKey {
		return true
	}
	if a.Source != nil && (a.Source.Class == GithubApp || a.Connected()) {
		return false
	}
	return !webAddress.MatchString(a.app.Text("git_repository"))
}

// host is the address of the source. PHP drops the port of a GitHub host.
func (a Access) host() (scheme, host, name, path string) {
	base, _ := phpvalue.ParseURL(sanitizedURL(a.Source.HTMLURL))
	if a.Source.Class == GithubApp {
		return base.Scheme, base.Host, base.Host, "/"
	}
	host = base.Host
	if base.HasPort {
		host += ":" + strconv.Itoa(base.Port)
	}
	return base.Scheme, host, base.Host, strings.TrimRight(base.Path, "/") + "/"
}

// TokenURL is the address of all repositories of the source, with the token.
func (a Access) TokenURL() string {
	scheme, host, _, path := a.host()
	return scheme + "://" + a.User + ":" + strings.ReplaceAll(url.QueryEscape(a.Token), "+", "%20") + "@" + host + path
}

func (a Access) webURL() string {
	scheme, host, _, path := a.host()
	return scheme + "://" + host + path
}

// TokenOptions is gitTokenUrlRewriteOptions(): the token goes with each git command, also for submodules on the same
// host. A submodule with an SSH address changes to HTTPS, because the token works only there.
func (a Access) TokenOptions() string {
	_, _, name, _ := a.host()
	user := a.Source.User
	if php.Blank(user) {
		user = "git"
	}
	var options []string
	for _, prefix := range []string{a.webURL(), user + "@" + name + ":", "ssh://" + user + "@" + name + "/"} {
		options = append(options, "-c "+remote.Quote("url."+a.TokenURL()+".insteadOf="+prefix))
	}
	return strings.Join(options, " ")
}

// repositoryOptions is gitRepositoryCredentialOptions(): the credential goes only to one repository and its LFS files.
func repositoryOptions(repository, user, password string) string {
	path := strings.TrimSuffix(strings.TrimRight(repository, "/"), ".git")
	header := ".extraHeader=Authorization: Basic " + encoded(user+":"+password)
	return "-c " + remote.Quote("http."+path+header) + " -c " + remote.Quote("http."+path+".git"+header)
}

// PasswordOption is gitHttpsCredentialConfigOption(): the credential goes only to the host of the repository. It is
// empty without one.
func (a Access) PasswordOption() string {
	password := a.app.Text("git_https_password")
	if a.Source != nil || a.DeployKey || php.Blank(password) {
		return ""
	}
	address, _ := phpvalue.ParseURL(a.app.Text("git_repository"))
	scheme := strings.ToLower(address.Scheme)
	if scheme != "http" && scheme != "https" || php.Blank(address.Host) {
		return ""
	}
	port := ""
	if address.HasPort {
		port = ":" + strconv.Itoa(address.Port)
	}
	return "-c " + remote.Quote("http."+scheme+"://"+address.Host+port+"/.extraHeader=Authorization: Basic "+encoded(a.app.Text("git_https_username")+":"+password))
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
