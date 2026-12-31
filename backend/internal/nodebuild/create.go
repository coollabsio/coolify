package nodebuild

import (
	"cmp"
	"context"
	"path"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodelink"
	"app/internal/workload"
	"app/models"
	"go.laravel.com/str"
)

// Input is the source of a new application. The caller checks that the user may use the Git source.
type Input struct {
	SourceType       string
	Dockerfile       string // For Inline, which uses no other field.
	Repository       string // The full URL.
	Branch           string
	Source           Source
	BaseDirectory    string
	DockerfilePath   string
	PublishDirectory string
}

// MaxDockerfile is the size that Sentinel accepts.
const MaxDockerfile = 131_072

const wrongDockerfile = "The Dockerfile is empty, too large, or not text."

func validDockerfile(content string) bool {
	return strings.TrimSpace(content) != "" && len(content) <= MaxDockerfile && !strings.Contains(content, "\x00")
}

// Create stores an application that Coolify builds. It stays stopped until Deploy.
//
// The caller checks that the user may create resources in the environment. Errors for the user are a *workload.Refusal.
func Create(ctx context.Context, s *apiwrite.Service, link nodelink.Link, target workload.Input, source Input) (*models.NodeWorkload, error) {
	columns, name := apiwrite.M("source_type", source.SourceType), "dockerfile"
	switch {
	case source.SourceType == Inline:
		if !validDockerfile(source.Dockerfile) {
			return nil, refuse(wrongDockerfile)
		}
		columns.Set("dockerfile", source.Dockerfile)
	case UsesGit(source.SourceType):
		cluster, err := models.First[models.NodeCluster](s.Context(ctx), "", "id=$1", target.ClusterID)
		if err != nil {
			return nil, err
		}
		if cluster == nil {
			return nil, refuse("The environment or the cluster no longer exists.")
		}
		// A missing access or branch shows now, and not in the first build.
		if _, err := reachable(ctx, s, cluster.TeamID, GitSource{Repository: source.Repository, Branch: source.Branch, Source: source.Source}); err != nil {
			return nil, err
		}
		if _, err := repositoryURL(source.Repository); err != nil {
			return nil, err
		}
		name = DefaultName(source.Repository)
		columns.Set("git_repository", source.Repository)
		columns.Set("git_branch", source.Branch)
		columns.Set("base_directory", directory(source.BaseDirectory))
		if source.SourceType == Dockerfile {
			columns.Set("dockerfile_location", filePath(source.DockerfilePath))
		}
		if source.SourceType == Static {
			columns.Set("publish_directory", directory(source.PublishDirectory))
		}
		for column, id := range map[string]*int64{"github_app_id": source.Source.GithubApp, "gitlab_app_id": source.Source.GitlabApp, "gitea_app_id": source.Source.GiteaApp, "private_key_id": source.Source.PrivateKey} {
			columns.Set(column, id)
		}
	default:
		return nil, refuse("Select how Coolify builds the application.")
	}
	architectures, err := BuilderArchitectures(s.Context(ctx), target.ClusterID)
	if err != nil {
		return nil, err
	}
	target.Build = &workload.Build{Columns: columns, DefaultName: name, Architectures: architectures}
	return workload.Create(ctx, s, link, target)
}

// DefaultName is the name of a resource from a repository.
func DefaultName(repository string) string {
	name := ""
	if address, err := repositoryURL(repository); err == nil {
		name = str.Slug(strings.TrimSuffix(path.Base(strings.TrimRight(address.Path, "/")), ".git"))
	}
	return cmp.Or(strings.TrimRight(clusternode.Limit(name, 60), "-"), "app")
}

// BuilderArchitectures are the CPU architectures that the cluster can build for (decision 0020), or nil when one is not known.
func BuilderArchitectures(ctx context.Context, cluster int64) ([]string, error) {
	nodes, err := models.List[models.Node](ctx, "id", "node_cluster_id=$1", cluster)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, node := range nodes {
		if !canBuild(node) {
			continue
		}
		architecture := workload.Architecture(node)
		if architecture == "" {
			return nil, nil
		}
		found = append(found, architecture)
	}
	return found, nil
}

// Deployed is the answer to a user who deploys: a deployment, or the build that comes before it.
type Deployed struct {
	*workload.Deployment
	Build *models.NodeBuild
	Again bool // The build runs already.
}

// Deploy builds an application from source and then deploys it, or deploys the image of the application.
//
// The caller loads the workload with the team of the user and checks clusternode.AllowsWorkload with the level Deploy. Errors for the
// user are a *workload.Refusal.
func Deploy(ctx context.Context, s *apiwrite.Service, link nodelink.Link, w *models.NodeWorkload, actor clusternode.Actor, requester *int64) (*Deployed, error) {
	if !Builds(w) {
		deployment, err := workload.Deploy(ctx, s, link, w.ID, requester)
		return &Deployed{Deployment: deployment}, err
	}
	build, created, err := Start(ctx, s, w.ID, actor, requester)
	return &Deployed{Build: build, Again: !created}, err
}
