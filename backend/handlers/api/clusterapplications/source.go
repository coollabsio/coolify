package clusterapplications

import (
	"encoding/base64"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodebuild"
	"app/internal/workload"
	"app/models"
)

var (
	CreatePublic            = fromGit("", "", "")
	CreatePrivateGithubApp  = fromGit("github-app", "github_app_uuid", "GitHub App")
	CreatePrivateGitlabApp  = fromGit("gitlab-app", "gitlab_app_uuid", "GitLab App")
	CreatePrivateGiteaApp   = fromGit("gitea-app", "gitea_app_uuid", "Gitea / Forgejo App")
	CreatePrivateDeployKey  = fromGit("deploy-key", "private_key_uuid", "Private key")
	providerRepositoryRules = []any{"required", "string", "max:1024", `regex:/^[a-zA-Z0-9\-_\.]+(\/[a-zA-Z0-9\-_\.]+)+$/`, `not_regex:/(^|\/)\.{1,2}(\/|$)/`}
)

// dockerfileOf reads a Dockerfile that is text or base64.
func dockerfileOf(in apiwrite.Input) string {
	dockerfile := in.Text("dockerfile")
	compact := strings.Join(strings.Fields(dockerfile), "")
	if decoded, err := base64.StdEncoding.DecodeString(compact); err == nil && len(decoded) > 0 && utf8.Valid(decoded) {
		return string(decoded)
	}
	return dockerfile
}

// CreateDockerfile creates an application from a Dockerfile in the request, as text or base64.
func CreateDockerfile(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	dockerfile := dockerfileOf(in)
	return create(c, in, []apiwrite.FieldRules{apiwrite.F("dockerfile", "required|string")}, func(input workload.Input) (*models.NodeWorkload, error) {
		return nodebuild.Create(c.Ctx, c.Acting(), clusternode.Link(), input, nodebuild.Input{SourceType: nodebuild.Inline, Dockerfile: dockerfile})
	})
}

// fromGit creates an application from a repository: a public one, or one that a Git source of the team opens. field has the UUID of
// that source.
func fromGit(kind, field, label string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		in, err := c.All()
		if err != nil {
			return nil, err
		}
		repository := []any{"required", "string", "max:2048", apiwrite.GitRepositoryURL(false)}
		switch field {
		case "":
			repository = append(repository, "starts_with:https://")
		case "private_key_uuid":
		default:
			repository = providerRepositoryRules
		}
		fields := []apiwrite.FieldRules{
			apiwrite.F("git_repository", repository...),
			apiwrite.F("git_branch", "required", "string", "max:255", apiwrite.RuleFunc(apiwrite.GitBranch)),
			apiwrite.F("build_pack", "required|in:railpack,static,dockerfile"),
			apiwrite.F("base_directory", nodebuild.PathRules...), apiwrite.F("dockerfile_location", nodebuild.PathRules...), apiwrite.F("publish_directory", nodebuild.PathRules...),
		}
		if field != "" {
			fields = append(fields, apiwrite.F(field, "required|string"))
		}
		return create(c, in, fields, func(input workload.Input) (*models.NodeWorkload, error) {
			source := nodebuild.Input{SourceType: in.Text("build_pack"), Repository: strings.TrimSpace(in.Text("git_repository")), Branch: strings.TrimSpace(in.Text("git_branch")),
				BaseDirectory: in.Text("base_directory"), DockerfilePath: in.Text("dockerfile_location"), PublishDirectory: in.Text("publish_directory")}
			if field != "" {
				if err := c.AuthorizeTeam("write", "You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages."); err != nil {
					return nil, err
				}
				found, page, ok, err := nodebuild.FindSource(c.Ctx, c.P.TeamID, kind, "uuid", in.Text(field))
				if err != nil {
					return nil, err
				}
				if !ok {
					return nil, apiwrite.NotFound(label)
				}
				if source.Source = found; page != "" {
					source.Repository = strings.TrimRight(page, "/") + "/" + source.Repository
				} else {
					source.Repository = nodebuild.SSHURL(source.Repository)
				}
			}
			return nodebuild.Create(c.Ctx, c.Acting(), clusternode.Link(), input, source)
		})
	}
}
