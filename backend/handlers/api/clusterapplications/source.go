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

// repositoryRules are the rules of git_repository. With an App, it is a path like owner/name.
func repositoryRules(field string) []any {
	rules := []any{"required", "string", "max:2048", apiwrite.GitRepositoryURL(false)}
	switch field {
	case "":
		return append(rules, "starts_with:https://")
	case "private_key_uuid":
		return rules
	}
	return providerRepositoryRules
}

// teamSource finds a Git source of the team and gives the address of the repository with it.
func teamSource(c *apiwrite.Call, kind, label, uuid, repository string) (nodebuild.Source, string, error) {
	if err := c.AuthorizeTeam("write", "You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages."); err != nil {
		return nodebuild.Source{}, "", err
	}
	found, page, ok, err := nodebuild.FindSource(c.Ctx, c.P.TeamID, kind, "uuid", uuid)
	switch {
	case err != nil:
		return found, "", err
	case !ok:
		return found, "", apiwrite.NotFound(label)
	case page != "":
		return found, strings.TrimRight(page, "/") + "/" + repository, nil
	}
	return found, nodebuild.SSHURL(repository), nil
}

// fromGit creates an application from a repository: a public one, or one that a Git source of the team opens. field has the UUID of
// that source.
func fromGit(kind, field, label string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		in, err := c.All()
		if err != nil {
			return nil, err
		}
		fields := []apiwrite.FieldRules{
			apiwrite.F("git_repository", repositoryRules(field)...),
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
				if source.Source, source.Repository, err = teamSource(c, kind, label, in.Text(field), source.Repository); err != nil {
					return nil, err
				}
			}
			return nodebuild.Create(c.Ctx, c.Acting(), clusternode.Link(), input, source)
		})
	}
}
