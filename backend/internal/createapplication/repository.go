package createapplication

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/gitsource"
	"app/internal/phpvalue"
	"app/models"
)

// RepositoryError is the reason why a repository URL cannot be used.
type RepositoryError string

func (e RepositoryError) Error() string { return string(e) }

// Repository is a repository URL in the form that a new application stores.
type Repository struct {
	// Address is owner/name at github.com, and the URL or SSH address at another host.
	Host, Address string
	// Branch is the branch in a public URL with /tree/. It can also have the base directory.
	Branch string
	// Github is the public GitHub source. It is nil for another host.
	Github *models.GithubApp
}

func (r Repository) IsGithub() bool { return r.Host == "github.com" }

// Attributes are the repository and the source of the application.
func (r Repository) Attributes() *apiwrite.Map {
	attributes := apiwrite.M("git_repository", r.Address)
	if r.Github != nil {
		attributes.Set("source_id", r.Github.ID)
		attributes.Set("source_type", apiwrite.ModelOf("github_app").Class)
	}
	return attributes
}

// PublicRepository is ResolveGitRepository::publicGitSource(). An SSH address becomes an HTTPS URL.
func PublicRepository(u *apiwrite.Unit, text string) (Repository, error) {
	out := Repository{Branch: "main"}
	if err := ValidRepository(text); err != nil {
		return out, err
	}
	if secure := gitsource.HTTPSURL(text); secure != "" {
		text = secure
	}
	parsed, err := parseRepository(text, "http", "https", "git")
	if err != nil {
		return out, err
	}
	out.Host, out.Address = parsed.Host, text
	if parts := strings.SplitN(strings.Trim(parsed.Path, "/"), "/", 4); len(parts) == 4 && parts[2] == "tree" {
		out.Branch = parts[3]
	}
	return out, out.useGithub(u, parsed)
}

// KeyRepository is ResolveGitRepository::deployKeySource(): the SSH address of the repository, because a deploy key
// cannot open an HTTPS URL. An SSH address stays, also with its port.
func KeyRepository(u *apiwrite.Unit, text string) (Repository, error) {
	out := Repository{Address: text}
	if err := ValidRepository(text); err != nil {
		return out, err
	}
	if gitsource.HTTPSURL(text) != "" || strings.HasPrefix(text, "ssh://") {
		return out, nil
	}
	parsed, err := parseRepository(text, "http", "https", "mailto", "tel")
	if err != nil {
		return out, err
	}
	if out.Address, err = KeyAddress(text); err != nil {
		return out, err
	}
	out.Host = parsed.Host
	return out, out.useGithub(u, parsed)
}

// KeyAddress is the SSH address of an HTTP or HTTPS URL. An SSH address, and the path at a Git source, stays.
func KeyAddress(text string) (string, error) {
	if !strings.Contains(text, "://") || strings.HasPrefix(text, "ssh://") {
		return text, nil
	}
	parsed, err := parseRepository(text, "http", "https", "mailto", "tel")
	if err != nil {
		return "", err
	}
	path := repositoryPath(parsed.Path)
	if path == "" {
		return "", RepositoryError("Invalid repository URL: The URL has no path to a repository.")
	}
	return "git@" + parsed.Host + ":" + path + ".git", nil
}

func (r *Repository) useGithub(u *apiwrite.Unit, parsed phpvalue.URL) error {
	if !r.IsGithub() {
		return nil
	}
	r.Address = segment(parsed, 1) + "/" + segment(parsed, 2)
	found, err := models.First[models.GithubApp](u.Ctx, "id", "id=0 AND is_public")
	r.Github = found
	return err
}

// ValidRepository checks the text of a repository URL.
func ValidRepository(text string) error {
	in := apiwrite.Input{Map: apiwrite.M("repository_url", text)}
	if text == "" {
		in.Set("repository_url", nil)
	}
	if errs := in.Validate(nil, apiwrite.F("repository_url", "required", "string", apiwrite.GitRepositoryURL(false))); errs.Any() {
		return RepositoryError("Invalid repository URL: " + errs.First())
	}
	return nil
}

// parseRepository is Spatie\Url\Url::fromString() with the schemes that it allows.
func parseRepository(text string, schemes ...string) (phpvalue.URL, error) {
	u, ok := phpvalue.ParseURL(text)
	if !ok {
		return u, RepositoryError("The string `" + text + "` is no valid url.")
	}
	if scheme := phpvalue.ASCIILower(u.Scheme); scheme != "" && !slices.Contains(schemes, scheme) {
		return u, RepositoryError("The scheme `" + scheme + "` isn't valid. It should be either `" + strings.Join(schemes, "`, `") + "`.")
	}
	return u, nil
}

func segment(u phpvalue.URL, n int) string {
	segments := strings.Split(strings.Trim(u.Path, "/"), "/")
	if n > len(segments) {
		return ""
	}
	return segments[n-1]
}

// inRepository is the part of a copied address after the repository: /-/tree/main at GitLab, /src/branch/main at Gitea.
var inRepository = regexp.MustCompile(`^(?:(.+?)/-/|([^/]+/[^/]+)/(?:src|tree|blob|raw)/).*$`)

// repositoryPath is the path of the repository without .git. A GitLab project can be in subgroups.
func repositoryPath(path string) string {
	path = inRepository.ReplaceAllString(strings.Trim(path, "/"), "$1$2")
	for strings.HasSuffix(path, ".git") {
		path = strings.TrimSuffix(path, ".git")
	}
	return path
}
