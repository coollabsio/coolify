package nodebuild

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusteradmin"
	"app/internal/config"
	"app/internal/envvars"
	"app/internal/nodeimage"
	"app/internal/registrylogins"
	"app/internal/workload"
	"app/models"
	"github.com/coollabsio/sentinel/protocol"
	"github.com/coollabsio/sentinel/protocol/controlv1"
)

const externalStorage = "external"

// capabilities are the parts of the protocol that the build needs. An older Sentinel ignores a field that it does not know, so it would
// build something else.
func capabilities(ctx context.Context, w *models.NodeWorkload, build *models.NodeBuild) ([]string, error) {
	needed := []string{protocol.CapabilityImageBuild, protocol.CapabilityBuilderReconcile}
	add := func(capability string, uses bool) {
		if uses {
			needed = append(needed, capability)
		}
	}
	private := UsesGit(build.SourceType) && SourceOf(w) != Source{}
	variables, err := models.Exists[models.EnvironmentVariable](ctx, "resourceable_type=$1 AND resourceable_id=$2 AND is_buildtime", `App\Models\NodeWorkload`, w.ID)
	if err != nil {
		return nil, err
	}
	cluster, err := models.First[models.NodeCluster](ctx, "", "id=$1", build.NodeClusterID)
	if err != nil {
		return nil, err
	}
	options, err := gitOptions(ctx, w)
	if err != nil {
		return nil, err
	}
	external := cluster != nil && text(cluster.ImageStorage) == externalStorage
	add(protocol.CapabilityImageBuildPrivateGit, private)
	add(protocol.CapabilityImageBuildVariables, variables)
	add(protocol.CapabilityImageBuildInlineDockerfile, build.SourceType == Inline)
	add(protocol.CapabilityImageBuildTarget, text(w.BuildTarget) != "")
	add(protocol.CapabilityImageBuildStatic, build.SourceType == Static)
	add(protocol.CapabilityImageBuildUntrustedSource, private && w.PullRequestFromFork)
	add(protocol.CapabilityImageBuildGitOptions, UsesGit(build.SourceType) && options != GitOptions{Submodules: true, LFS: true, Shallow: true})
	add(protocol.CapabilityImageBuildGitHTTPSUsername, private && w.GitLabAppID != nil)
	add(protocol.CapabilityImageBuildExternalPush, text(w.DockerRegistryImageName) != "")
	add(protocol.CapabilityImageBuildExternalImage, external)
	add(protocol.CapabilityImageLoad, !external)
	return needed, nil
}

// GitOptions tell how a build fetches the repository.
type GitOptions struct{ Submodules, LFS, Shallow bool }

// gitOptions are the options of the application. A service uses the ones of its stack, and a preview the ones of its application.
func gitOptions(ctx context.Context, w *models.NodeWorkload) (GitOptions, error) {
	if w.PreviewOfID != nil {
		parent, err := models.First[models.NodeWorkload](ctx, "", "id=$1", *w.PreviewOfID)
		if err != nil {
			return GitOptions{}, err
		}
		if parent != nil {
			w = parent
		}
	}
	if w.NodeStackID != nil {
		stack, err := models.First[models.NodeStack](ctx, "", "id=$1", *w.NodeStackID)
		if err != nil {
			return GitOptions{}, err
		}
		if stack != nil {
			return GitOptions{stack.IsGitSubmodulesEnabled, stack.IsGitLfsEnabled, stack.IsGitShallowCloneEnabled}, nil
		}
	}
	return GitOptions{w.IsGitSubmodulesEnabled, w.IsGitLfsEnabled, w.IsGitShallowCloneEnabled}, nil
}

// OnSecretArguments gives the build arguments of a service of a stack that can have a generated secret. Package nodestack sets it, because
// it reads the Compose file.
var OnSecretArguments func(ctx context.Context, w *models.NodeWorkload) ([]string, error)

// request makes the message of a build, with the secrets that no log and no error may show. It reads all data of the workload again.
func request(u *apiwrite.Unit, build *models.NodeBuild, node *models.Node, login credential) (*controlv1.ImageBuildRequest, []string, error) {
	w, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", build.NodeWorkloadID)
	if err != nil {
		return nil, nil, err
	}
	if w == nil {
		return nil, nil, refuse("The application of this build no longer exists.")
	}
	if node.NodeClusterID == nil || build.NodeClusterID == nil || *node.NodeClusterID != *build.NodeClusterID {
		return nil, nil, refuse("Server %s is not in the cluster of this build anymore.", node.Name)
	}
	cluster, err := models.First[models.NodeCluster](u.Ctx, "", "id=$1", *node.NodeClusterID)
	if err != nil {
		return nil, nil, err
	}
	if cluster == nil {
		return nil, nil, refuse("The cluster of this build no longer exists.")
	}

	r := &controlv1.ImageBuildRequest{BuildId: build.UUID, BuilderImage: config.Get().Nodes.BuilderImage, SourceType: Dockerfile, Target: text(w.BuildTarget)}
	secrets := login.secrets()
	switch build.SourceType {
	case Inline:
		r.DockerfileContent = text(build.Dockerfile)
	case Dockerfile:
		r.DockerfilePath = cmp.Or(strings.TrimLeft(text(build.DockerfileLocation), "/"), "Dockerfile")
	case Static:
		// Static serves files only, also when the repository has a package.json (decision 0006).
		r.StaticRoot = cmp.Or(strings.Trim(text(w.PublishDirectory), "/"), ".")
		r.SourceType = Railpack
	default:
		r.SourceType = Railpack
	}
	if UsesGit(build.SourceType) {
		r.RepositoryUrl, r.CommitSha, r.BaseDirectory = text(build.GitRepository), text(build.CommitSha), strings.Trim(text(build.BaseDirectory), "/")
		r.GitHttpsToken, r.GitSshPrivateKey = login.token, login.key
		if login.hosts != nil {
			r.GitSshKnownHosts = strings.Join(slices.Concat(login.hosts.published, login.hosts.saved), "\n")
		}
		if login.token != "" && supports(node, protocol.CapabilityImageBuildGitHTTPSUsername) {
			r.GitHttpsUsername = login.user
		}
		r.UntrustedSource = w.PullRequestFromFork && SourceOf(w) != Source{}
		options, err := gitOptions(u.Ctx, w)
		if err != nil {
			return nil, nil, err
		}
		r.SkipSubmodules, r.SkipLfs, r.FullHistory = !options.Submodules, !options.LFS, !options.Shallow
	}
	if supports(node, protocol.CapabilityImageBuildConcurrent) {
		r.MaxConcurrentBuilds = uint32(slots(node)) // A second check of the limit, on the server itself.
	}

	if text(cluster.ImageStorage) == externalStorage {
		r.Image = text(cluster.ImageRepository) + ":" + w.UUID + "-" + build.UUID
		if r.ImageUsername, r.ImagePassword, err = registryLogin(u, cluster.TeamID, cluster.ImageRegistryCredentialID, r.Image); err != nil {
			return nil, nil, err
		}
	} else {
		r.Image = nodeimage.Name(w.UUID, build.UUID)
		reason, err := clusteradmin.LocalImageStorageError(u.Ctx, cluster)
		if err != nil {
			return nil, nil, err
		}
		if reason != "" {
			return nil, nil, refuse("%s", reason)
		}
	}
	if name := text(w.DockerRegistryImageName); name != "" {
		r.PushImage = name + ":" + cmp.Or(text(w.DockerRegistryImageTag), "latest")
		if r.PushUsername, r.PushPassword, err = registryLogin(u, w.TeamID, w.RegistryCredentialID, r.PushImage); err != nil {
			return nil, nil, err
		}
	}
	if r.BuildArgs, r.BuildSecrets, err = buildVariables(u, w); err != nil {
		return nil, nil, err
	}
	secrets = append(secrets, r.ImagePassword, r.PushPassword)
	for _, value := range r.BuildSecrets {
		secrets = append(secrets, value)
	}
	return r, secrets, nil
}

func registryLogin(u *apiwrite.Unit, team int64, id *int64, image string) (user, password string, err error) {
	login, err := registrylogins.ForImage(u.Ctx, u.Crypt, team, id, image)
	if refusal, ok := errors.AsType[registrylogins.Refusal](err); ok {
		return "", "", refuse("%s", string(refusal))
	}
	if err != nil || login == nil {
		return "", "", err
	}
	return login.Username, login.Password, nil
}

// buildVariables splits the build-time variables (decision 0012). A build argument can stay in the history of the image, so a locked
// value, a value from a locked shared variable, and a file go as a secret.
func buildVariables(u *apiwrite.Unit, w *models.NodeWorkload) (arguments, secrets map[string]string, err error) {
	owner, err := workload.Variables(u, w)
	if err != nil {
		return nil, nil, err
	}
	variables, err := owner.List(false)
	if err != nil {
		return nil, nil, err
	}
	var generated []string
	if w.NodeStackID != nil {
		if generated, err = OnSecretArguments(u.Ctx, w); err != nil {
			return nil, nil, err
		}
	}
	arguments, secrets = map[string]string{}, map[string]string{}
	for _, variable := range variables {
		if !variable.IsBuildtime {
			continue
		}
		locked := variable.IsShownOnce || variable.IsFileSecret || slices.Contains(generated, variable.Key)
		value, err := envvars.Value(u, variable)
		if err != nil {
			return nil, nil, err
		}
		if value, err = owner.Resolve(value, nil, func(shared *models.SharedEnvironmentVariable) (bool, error) {
			locked = locked || shared.IsShownOnce
			return true, nil
		}); err != nil {
			return nil, nil, err
		}
		if locked {
			secrets[variable.Key] = text(value)
		} else {
			arguments[variable.Key] = text(value)
		}
	}
	return arguments, secrets, nil
}

var tagEnd = regexp.MustCompile(`:[^:/]+$`)

// published is the image of the revision. A local build has no registry digest, and its tag is unique. A pushed build is pulled by
// digest.
func published(image, digest string) string {
	if nodeimage.Local(image) {
		return image
	}
	return tagEnd.ReplaceAllString(image, "") + "@" + digest
}
