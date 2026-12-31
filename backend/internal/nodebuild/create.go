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

// Create stores an application that Coolify builds. It stays stopped until Deploy.
//
// The caller checks that the user may create resources in the environment. Errors for the user are a *workload.Refusal.
func Create(ctx context.Context, s *apiwrite.Service, link nodelink.Link, target workload.Input, source Input) (*models.NodeWorkload, error) {
	columns, name := apiwrite.M("source_type", source.SourceType), "dockerfile"
	directory := func(value string) any {
		value = strings.Trim(value, " /")
		if value == "." {
			value = ""
		}
		return optional(value)
	}
	switch {
	case source.SourceType == Inline:
		if strings.TrimSpace(source.Dockerfile) == "" || len(source.Dockerfile) > MaxDockerfile || strings.Contains(source.Dockerfile, "\x00") {
			return nil, refuse("The Dockerfile is empty, too large, or not text.")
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
		// This also asks the source for a credential, so a source that lost its access gives its reason now.
		if _, err := credentialFor(ctx, s, cluster.TeamID, source.Source, source.Repository); err != nil {
			return nil, err
		}
		address, err := repositoryURL(source.Repository)
		if err != nil {
			return nil, err
		}
		name = cmp.Or(strings.TrimRight(clusternode.Limit(str.Slug(strings.TrimSuffix(path.Base(strings.TrimRight(address.Path, "/")), ".git")), 60), "-"), "app")
		columns.Set("git_repository", source.Repository)
		columns.Set("git_branch", source.Branch)
		columns.Set("base_directory", directory(source.BaseDirectory))
		if source.SourceType == Dockerfile {
			columns.Set("dockerfile_location", optional(strings.TrimLeft(strings.TrimSpace(source.DockerfilePath), "/")))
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
	architectures, err := builderArchitectures(s.Context(ctx), target.ClusterID)
	if err != nil {
		return nil, err
	}
	target.Build = &workload.Build{Columns: columns, DefaultName: name, Architectures: architectures}
	return workload.Create(ctx, s, link, target)
}

// builderArchitectures are the CPU architectures that the cluster can build for (decision 0020), or nil when one is not known.
func builderArchitectures(ctx context.Context, cluster int64) ([]string, error) {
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
