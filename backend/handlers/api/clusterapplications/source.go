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
	CreatePublic            = fromGit("", "")
	CreatePrivateGithubApp  = fromGit("github_app_uuid", "GitHub App")
	CreatePrivateGitlabApp  = fromGit("gitlab_app_uuid", "GitLab App")
	CreatePrivateGiteaApp   = fromGit("gitea_app_uuid", "Gitea / Forgejo App")
	CreatePrivateDeployKey  = fromGit("private_key_uuid", "Private key")
	pathRules               = []any{"nullable", "string", "max:512", `regex:/^\/?[A-Za-z0-9._\/-]*$/`, `not_regex:/(^|\/)\.\.(\/|$)/`}
	providerRepositoryRules = []any{"required", "string", "max:1024", `regex:/^[a-zA-Z0-9\-_\.]+(\/[a-zA-Z0-9\-_\.]+)+$/`, `not_regex:/(^|\/)\.{1,2}(\/|$)/`}
)

// CreateDockerfile creates an application from a Dockerfile in the request, as text or base64.
func CreateDockerfile(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	dockerfile := in.Text("dockerfile")
	compact := strings.Join(strings.Fields(dockerfile), "")
	if decoded, err := base64.StdEncoding.DecodeString(compact); err == nil && len(decoded) > 0 && utf8.Valid(decoded) {
		dockerfile = string(decoded)
	}
	return create(c, in, []apiwrite.FieldRules{apiwrite.F("dockerfile", "required|string")}, func(input workload.Input) (*models.NodeWorkload, error) {
		return nodebuild.Create(c.Ctx, c.Acting(), clusternode.Link(), input, nodebuild.Input{SourceType: nodebuild.Inline, Dockerfile: dockerfile})
	})
}

// fromGit creates an application from a repository: a public one, or one that a Git source of the team opens. field has the UUID of
// that source.
func fromGit(field, label string) apiwrite.Handler {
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
			apiwrite.F("base_directory", pathRules...), apiwrite.F("dockerfile_location", pathRules...), apiwrite.F("publish_directory", pathRules...),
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
				if err := privateSource(c, field, label, in.Text(field), &source); err != nil {
					return nil, err
				}
			}
			return nodebuild.Create(c.Ctx, c.Acting(), clusternode.Link(), input, source)
		})
	}
}

// privateSource finds the Git source in the team of the token, or a system-wide one, and makes the full URL of the repository.
// nodebuild checks that the source is connected.
func privateSource(c *apiwrite.Call, field, label, uuid string, source *nodebuild.Input) error {
	const usable = "uuid=$1 AND (team_id=$2 OR is_system_wide) AND NOT is_public"
	missing := apiwrite.NotFound(label)
	var page *string
	switch field {
	case "github_app_uuid":
		app, err := models.First[models.GithubApp](c.Ctx, "", usable, uuid, c.P.TeamID)
		if err != nil || app == nil {
			return orMissing(err, missing)
		}
		source.Source.GithubApp, page = &app.ID, &app.HTMLURL
	case "gitlab_app_uuid":
		app, err := models.First[models.GitlabApp](c.Ctx, "", usable, uuid, c.P.TeamID)
		if err != nil || app == nil {
			return orMissing(err, missing)
		}
		source.Source.GitlabApp, page = &app.ID, &app.HTMLURL
	case "gitea_app_uuid":
		app, err := models.First[models.GiteaApp](c.Ctx, "", usable, uuid, c.P.TeamID)
		if err != nil || app == nil {
			return orMissing(err, missing)
		}
		source.Source.GiteaApp, page = &app.ID, &app.HTMLURL
	default:
		key, err := models.FirstOwned[models.PrivateKey](c.Ctx, c.P.TeamID, "", "uuid=$2", uuid)
		if err != nil || key == nil {
			return orMissing(err, missing)
		}
		source.Source.PrivateKey = &key.ID
		source.Repository = nodebuild.SSHURL(source.Repository)
		return nil
	}
	source.Repository = strings.TrimRight(*page, "/") + "/" + source.Repository
	return nil
}

func orMissing(err, missing error) error {
	if err != nil {
		return err
	}
	return missing
}
