package nodestack

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodebuild"
	"app/internal/workload"
	"app/models"
)

const defaultLocation = "/docker-compose.yaml"

func init() { nodebuild.OnSecretArguments = secretArguments }

// composePath is the path of the Compose file from the root of the repository.
func composePath(base, location string) (string, error) {
	path, ok := cleanPath(base + "/" + location)
	if !ok || path == "" {
		return "", refuse("Enter the location of the Compose file in the repository.")
	}
	return path, nil
}

// CreateFromGit stores a stack whose Compose file is in in.Source. It reads the file at the head of the branch, and in.Compose and
// in.Source.Commit are its result. The rest is Create.
func CreateFromGit(ctx context.Context, s *apiwrite.Service, in Input) (*models.NodeStack, error) {
	source := *in.Source
	source.ComposeLocation = cmp.Or(source.ComposeLocation, defaultLocation)
	path, err := composePath(source.BaseDirectory, source.ComposeLocation)
	if err != nil {
		return nil, err
	}
	var cluster *models.NodeCluster
	if err := s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		cluster, _, err = workload.Target(u.Ctx, in.ClusterID, in.EnvironmentID)
		return err
	}); err != nil {
		return nil, err
	}
	file, err := nodebuild.ReadFile(ctx, s, cluster.TeamID, source.GitSource, path)
	if err != nil {
		return nil, err
	}
	in.Compose, in.Source, source.Commit, source.HostKeys = file.Content, &source, file.Commit, file.HostKeys
	return Create(ctx, s, in)
}

// checkout reads the Compose file at the head of the branch, one time in a deployment, and makes the services match it. All builds of
// the deployment use the commit of the file.
func (r *rollout) checkout(ctx context.Context) error {
	if r.deployment.CommitSha != nil {
		return nil
	}
	stack := r.stack
	path, err := composePath(text(stack.BaseDirectory), text(stack.ComposeLocation))
	if err != nil {
		return err
	}
	file, err := nodebuild.ReadFile(ctx, r.s, stack.TeamID, nodebuild.GitSource{Repository: *stack.GitRepository, Branch: text(stack.GitBranch), HostKeys: text(stack.GitSSHKnownHosts),
		Source: nodebuild.Source{GithubApp: stack.GitHubAppID, GitlabApp: stack.GitLabAppID, GiteaApp: stack.GiteaAppID, PrivateKey: stack.PrivateKeyID}}, path)
	if err != nil {
		return err
	}
	if file.HostKeys != text(stack.GitSSHKnownHosts) {
		if err := r.s.InTx(ctx, func(u *apiwrite.Unit) error { return SaveHostKeys(u, stack.ID, file.HostKeys) }); err != nil {
			return err
		}
	}
	if _, err := sync(ctx, r.s, stack.ID, file.Content, file.Commit, User{ID: r.deployment.RequestedByID}); err != nil {
		return err
	}
	return r.s.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		if r.stack, err = models.Lock[models.NodeStack](u.Ctx, stack.ID); err != nil {
			return err
		}
		if r.stack == nil {
			return errGone
		}
		return models.Update(u.Ctx, r.deployment, apiwrite.M("commit_sha", file.Commit))
	})
}

// SaveHostKeys stores the SSH host keys of the repository for the stack and the services that build from it.
func SaveHostKeys(u *apiwrite.Unit, stack int64, keys string) error {
	locked, err := models.Lock[models.NodeStack](u.Ctx, stack)
	if err != nil || locked == nil {
		return err
	}
	if err := models.Update(u.Ctx, locked, apiwrite.M("git_ssh_known_hosts", optional(keys))); err != nil {
		return err
	}
	services, err := Services(u.Ctx, stack)
	if err != nil {
		return err
	}
	for _, service := range services {
		if !nodebuild.UsesGit(service.SourceType) {
			continue
		}
		if service, err = models.Lock[models.NodeWorkload](u.Ctx, service.ID); err != nil {
			return err
		}
		if service == nil {
			continue
		}
		if err := models.Update(u.Ctx, service, apiwrite.M("git_ssh_known_hosts", optional(keys))); err != nil {
			return err
		}
	}
	return nil
}

// build makes the images of all services that build from the repository, before the first service deploys. done is false while a build
// runs; its end starts the next step.
func (r *rollout) build(ctx context.Context) (done bool, err error) {
	commit := *r.deployment.CommitSha
	var services []*models.NodeWorkload
	builds := map[int64]*models.NodeBuild{}
	if err := r.s.InTx(ctx, func(u *apiwrite.Unit) error {
		if services, err = Services(u.Ctx, r.stack.ID); err != nil {
			return err
		}
		services = slices.DeleteFunc(services, func(w *models.NodeWorkload) bool { return !nodebuild.UsesGit(w.SourceType) })
		list, err := models.List[models.NodeBuild](u.Ctx, "id", "node_stack_deployment_id=$1", r.deployment.ID)
		for _, build := range list {
			builds[build.NodeWorkloadID] = build
		}
		return err
	}); err != nil {
		return false, err
	}
	active := false
	var cancelled, failed []string
	for _, service := range services {
		build := builds[service.ID]
		if build == nil {
			if build, err = nodebuild.StartForStack(ctx, r.s, service.ID, commit, r.deployment.ID, r.deployment.RequestedByID); err != nil {
				return false, explain(*service.StackService, err)
			}
		}
		switch {
		case nodebuild.Active(build):
			active = true
		case build.Status == nodebuild.Cancelled:
			cancelled = append(cancelled, *service.StackService)
		case build.Status != nodebuild.Succeeded:
			failed = append(failed, *service.StackService)
		}
	}
	switch {
	case active:
		return false, nil
	case cancelled != nil:
		return false, refuse("The build of %s was cancelled. Nothing was deployed.", strings.Join(cancelled, ", "))
	case failed != nil:
		where := "the service"
		if len(failed) > 1 {
			where = "each service"
		}
		return false, refuse("The build of %s failed. Nothing was deployed. See the build logs of %s.", strings.Join(failed, ", "), where)
	case text(r.stack.CommitSha) == commit:
		return true, nil
	}
	return true, r.s.InTx(ctx, func(u *apiwrite.Unit) error { return models.Update(u.Ctx, r.stack, apiwrite.M("commit_sha", commit)) })
}

// secretArguments are the build args of a service that have a generated secret.
func secretArguments(ctx context.Context, w *models.NodeWorkload) ([]string, error) {
	stack, err := models.First[models.NodeStack](ctx, "", "id=$1", *w.NodeStackID)
	if err != nil || stack == nil || w.StackService == nil {
		return nil, err
	}
	file, err := Parse(stack.ComposeRaw)
	if err != nil {
		return nil, err
	}
	for _, service := range file.services {
		if service.name == *w.StackService {
			return service.secretArgs(), nil
		}
	}
	return nil, nil
}

// Push deploys the commit of a push. While a deployment runs, the commit waits for its end, and only the newest one waits.
type Push int

const (
	PushStarted Push = iota
	PushWaits
	PushActive // A deployment runs, and the push has no commit that can wait.
)

// DeployPush starts the deployment for a push. It gets nil when the stack no longer exists. The caller checked the push.
func DeployPush(u *apiwrite.Unit, id int64, commit string) (*models.NodeStack, Push, error) {
	stack, err := models.Lock[models.NodeStack](u.Ctx, id)
	switch {
	case err != nil || stack == nil:
		return nil, 0, err
	case !active(stack):
		_, err = start(u, stack, nil, true)
		return stack, PushStarted, err
	case commit == "":
		return stack, PushActive, nil
	}
	return stack, PushWaits, models.Update(u.Ctx, stack, apiwrite.M("pending_commit_sha", clusternode.Limit(commit, 64)))
}
