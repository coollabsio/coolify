package nodeclone

import (
	"context"
	"fmt"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodebuild"
	"app/internal/nodenetwork"
	"app/internal/nodestack"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
)

const workloadClass = `App\Models\NodeWorkload`

func refuse(format string, args ...any) error {
	return &workload.Refusal{Message: fmt.Sprintf(format, args...)}
}

func text(value *string) string { return phpvalue.OrEmpty(value) }

// target is ClusterResourceOperations::environment() in the team of the resource: the environment exists in the team, and the
// user may change the resource and create resources there.
func target(u *apiwrite.Unit, team, environmentID int64, actor clusternode.Actor) (*models.Environment, *models.Project, error) {
	environment, err := models.First[models.Environment](u.Ctx, "", "id=$1", environmentID)
	if err != nil {
		return nil, nil, err
	}
	if environment == nil {
		return nil, nil, refuse("Environment not found.")
	}
	project, err := models.FirstOwned[models.Project](u.Ctx, team, "", "id=$2", environment.ProjectID)
	if err != nil {
		return nil, nil, err
	}
	if project == nil {
		return nil, nil, refuse("Environment not found.")
	}
	if actor == nil || !actor.Allows("write", project.UUID, environment.UUID, "") {
		return nil, nil, refuse("This action is unauthorized.")
	}
	return environment, project, nil
}

func notCopied() []string {
	return []string{
		"id", "uuid", "created_at", "updated_at", "name", "project_id", "environment_id", "internal_dns_name",
		"desired_state", "deletion_requested_at", "domains", "domain_routes", "resource_type", "resource_id", "preview_of_id", "pull_request_id",
		"pull_request_ref", "pull_request_url", "pull_request_from_fork", "pull_request_comment_id", "failover_state",
		"failover_started_at", "is_failover_paused", "exit_code", "manual_webhook_secret_github", "manual_webhook_secret_gitlab",
		"manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea",
	}
}

// uniqueName is CreateClusterDockerImageWorkload::uniqueName().
func uniqueName(ctx context.Context, environment int64, name string) (string, error) {
	candidate := name
	for suffix := 2; ; suffix++ {
		condition := "environment_id=$1 AND lower(name)=lower($2)"
		cluster, err := models.Exists[models.NodeWorkload](ctx, condition, environment, candidate)
		if err != nil {
			return "", err
		}
		application, err := models.Exists[models.Application](ctx, condition+" AND deleted_at IS NULL", environment, candidate)
		if err != nil {
			return "", err
		}
		if !cluster && !application {
			return candidate, nil
		}
		candidate = fmt.Sprintf("%s-%d", name, suffix)
	}
}

// Workload is CloneClusterWorkload::handle(): a clone of a cluster application or database in the environment. The caller
// loads source with the team of the user and checks that the user may update it. Errors for the user are a
// *workload.Refusal. It runs in its own transaction.
func Workload(ctx context.Context, s *apiwrite.Service, source *models.NodeWorkload, environmentID int64, o Options) (*models.NodeWorkload, error) {
	if source.PreviewOfID != nil || source.NodeStackID != nil {
		return nil, refuse("Clone the application of a preview, or the stack of a service.")
	}
	var clone *models.NodeWorkload
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		environment, project, err := target(u, source.TeamID, environmentID, o.Actor)
		if err != nil {
			return err
		}
		nodes, err := models.Select[models.Node](u.Ctx, `SELECT n.* FROM nodes n JOIN node_workload_nodes p ON p.node_id=n.id
 WHERE p.node_workload_id=$1 AND n.node_cluster_id IS NOT NULL ORDER BY n.id LIMIT 1`, source.ID)
		if err != nil {
			return err
		}
		if len(nodes) == 0 {
			return refuse("This resource does not run on a cluster.")
		}
		firstNode := nodes[0]
		cluster, err := models.Lock[models.NodeCluster](u.Ctx, *firstNode.NodeClusterID)
		if err != nil {
			return err
		}
		if cluster == nil {
			return refuse("This resource does not run on a cluster.")
		}
		if !nodenetwork.AcceptsNewResources(cluster) {
			return refuse("The cluster network is not ready.")
		}
		var architectures []string
		if architecture := workload.Architecture(firstNode); architecture != "" {
			architectures = []string{architecture}
		}
		node, err := workload.SelectNode(u, cluster, nil, o.Actor, architectures)
		if err != nil {
			return err
		}
		sourceRec, err := u.Load("node_workload", "id=$1", source.ID)
		if err != nil {
			return err
		}
		if sourceRec == nil {
			return refuse("The application no longer exists.")
		}
		name, err := uniqueName(u.Ctx, environment.ID, phpvalue.Limit("clone-of-"+sourceRec.Text("name"), 200))
		if err != nil {
			return err
		}
		cloneRec := u.Replicate(sourceRec, notCopied()...)
		if err := cloneRec.Fill(apiwrite.M("project_id", project.ID, "environment_id", environment.ID, "name", name, "desired_state", "stopped")); err != nil {
			return err
		}
		if err := u.Save(cloneRec); err != nil {
			return err
		}
		clone, err = models.Of[models.NodeWorkload](cloneRec)
		if err != nil {
			return err
		}
		revision, err := models.First[models.NodeWorkloadRevision](u.Ctx, "id DESC", "node_workload_id=$1", source.ID)
		if err != nil {
			return err
		}
		if revision != nil {
			configuration, err := workload.ReadRevisionConfiguration(u, revision)
			if err != nil {
				return err
			}
			for _, key := range []string{"volumes", "health_check", "ports", "file_mounts"} {
				configuration.Delete(key)
			}
			if _, err := workload.FirstRevision(u, clone.ID, text(revision.Image), configuration); err != nil {
				return err
			}
		}
		if _, err := u.Tx.ExecContext(u.Ctx, "INSERT INTO node_workload_nodes (node_workload_id, node_id, instance, created_at, updated_at) VALUES ($1, $2, 1, $3, $3)",
			clone.ID, node.ID, u.Now()); err != nil {
			return err
		}
		volumes, err := models.List[models.NodeVolume](u.Ctx, "id", "node_workload_id=$1 AND detached_at IS NULL", source.ID)
		if err != nil {
			return err
		}
		for _, volume := range volumes {
			if _, err := workload.CreateVolume(u, clone.ID, volume.Name, text(volume.MountPath)); err != nil {
				return err
			}
		}
		if err := copyVariables(u, source.ID, clone.ID, false); err != nil {
			return err
		}
		if err := copyScheduledTasks(u, source.ID, clone); err != nil {
			return err
		}
		if err := attachTags(u, workloadClass, source.ID, clone.ID); err != nil {
			return err
		}
		if err := copyBackups(u, source.ID, clone); err != nil {
			return err
		}
		if clone, err = models.First[models.NodeWorkload](u.Ctx, "", "id=$1", clone.ID); err != nil {
			return err
		}
		if err := ensureDNSNames(u, cluster.ID); err != nil {
			return err
		}
		return models.Refresh(u.Ctx, clone)
	})
	if err != nil {
		return nil, err
	}
	return clone, nil
}

func ensureDNSNames(u *apiwrite.Unit, clusterID int64) error {
	ids, err := models.Pluck[models.NodeWorkload, int64](u.Ctx, "id", "id",
		`internal_dns_name IS NULL AND id IN (SELECT p.node_workload_id FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id WHERE n.node_cluster_id=$1)`, clusterID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		current, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", id)
		if err != nil {
			return err
		}
		if current == nil {
			continue
		}
		if _, err := workload.EnsureDNSName(u.Ctx, clusterID, current); err != nil {
			return err
		}
	}
	return nil
}

func copyVariables(u *apiwrite.Unit, sourceID, cloneID int64, onlyMissing bool) error {
	existing := map[string]bool{}
	if onlyMissing {
		keys, err := models.Pluck[models.EnvironmentVariable, string](u.Ctx, "key", "id", "resourceable_type=$1 AND resourceable_id=$2 AND is_preview=$3", workloadClass, cloneID, false)
		if err != nil {
			return err
		}
		for _, key := range keys {
			existing[key] = true
		}
	}
	for _, preview := range []bool{false, true} {
		variables, err := u.List("environment_variable", "id", "resourceable_type=$1 AND resourceable_id=$2 AND is_preview=$3", workloadClass, sourceID, preview)
		if err != nil {
			return err
		}
		for _, variable := range variables {
			if !preview && existing[variable.Text("key")] {
				continue
			}
			copied := u.Replicate(variable)
			if err := copied.Fill(apiwrite.M("resourceable_id", cloneID, "resourceable_type", workloadClass)); err != nil {
				return err
			}
			if err := u.SaveQuietly(copied); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyScheduledTasks(u *apiwrite.Unit, sourceID int64, clone *models.NodeWorkload) error {
	tasks, err := u.List("scheduled_task", "id", "node_workload_id=$1", sourceID)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		uuid, err := apiwrite.NewPublicID()
		if err != nil {
			return err
		}
		copied := u.Replicate(task, "uuid")
		if err := copied.Fill(apiwrite.M("uuid", uuid, "node_workload_id", clone.ID, "team_id", clone.TeamID)); err != nil {
			return err
		}
		if err := u.Save(copied); err != nil {
			return err
		}
	}
	return nil
}

func attachTags(u *apiwrite.Unit, class string, sourceID, cloneID int64) error {
	_, err := u.Tx.ExecContext(u.Ctx, `INSERT INTO taggables (tag_id, taggable_id, taggable_type)
 SELECT tag_id, $3, taggable_type FROM taggables WHERE taggable_type=$1 AND taggable_id=$2 ORDER BY tag_id`, class, sourceID, cloneID)
	return err
}

func copyBackups(u *apiwrite.Unit, sourceID int64, clone *models.NodeWorkload) error {
	backups, err := u.List("scheduled_database_backup", "id", "database_type=$1 AND database_id=$2", workloadClass, sourceID)
	if err != nil {
		return err
	}
	for _, backup := range backups {
		uuid, err := apiwrite.NewPublicID()
		if err != nil {
			return err
		}
		copied := u.Replicate(backup, "uuid")
		if err := copied.Fill(apiwrite.M("uuid", uuid, "database_id", clone.ID, "team_id", clone.TeamID)); err != nil {
			return err
		}
		if err := u.Save(copied); err != nil {
			return err
		}
		if _, err := u.Tx.ExecContext(u.Ctx, `INSERT INTO scheduled_database_backup_s3_storage
 (scheduled_database_backup_id, s3_storage_id, created_at, updated_at)
 SELECT $2, p.s3_storage_id, $3, $3 FROM scheduled_database_backup_s3_storage p
 JOIN s3_storages s ON s.id=p.s3_storage_id
 WHERE p.scheduled_database_backup_id=$1 AND s.team_id=$4 ORDER BY p.id`,
			apiwrite.Int(backup.Raw("id")), copied.ID(), u.Now().Format("2006-01-02 15:04:05"), clone.TeamID); err != nil {
			return err
		}
	}
	return nil
}

// Stack is CloneClusterStack::handle(): a clone of a cluster stack in the environment. The caller loads source with the
// team of the user and checks that the user may update it. Errors for the user are a *workload.Refusal. It asks the
// registries for the images, so it runs without an open transaction.
func Stack(ctx context.Context, s *apiwrite.Service, source *models.NodeStack, environmentID int64, o Options) (*models.NodeStack, error) {
	var environment *models.Environment
	var spread bool
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		if environment, _, err = target(u, source.TeamID, environmentID, o.Actor); err != nil {
			return err
		}
		cluster, err := models.First[models.NodeCluster](u.Ctx, "", "id=$1", source.NodeClusterID)
		if err != nil {
			return err
		}
		if cluster == nil {
			return refuse("This stack does not run on a cluster.")
		}
		counts, err := models.Select[int64](u.Ctx, `SELECT COUNT(DISTINCT p.node_id) FROM node_workload_nodes p
 JOIN node_workloads w ON w.id=p.node_workload_id WHERE w.node_stack_id=$1`, source.ID)
		if err != nil {
			return err
		}
		spread = len(counts) > 0 && *counts[0] > 1
		return nil
	})
	if err != nil {
		return nil, err
	}
	input := nodestack.Input{
		EnvironmentID: environment.ID, ClusterID: source.NodeClusterID, Spread: spread,
		Compose: source.ComposeRaw, Name: phpvalue.Limit("clone-of-"+source.Name, 200), Template: text(source.Template),
		User: nodestack.User{ID: o.UserID, Actor: o.Actor, Sees: o.Sees},
	}
	if repository := text(source.GitRepository); phpvalue.Filled(repository) {
		input.Source = &nodestack.Source{
			GitSource: nodebuild.GitSource{
				Repository: repository, Branch: text(source.GitBranch), Commit: text(source.CommitSha),
				Source: nodebuild.Source{GithubApp: source.GitHubAppID, GitlabApp: source.GitLabAppID, GiteaApp: source.GiteaAppID, PrivateKey: source.PrivateKeyID},
			},
			BaseDirectory: text(source.BaseDirectory), ComposeLocation: text(source.ComposeLocation),
		}
	}
	clone, err := nodestack.Create(ctx, s, input)
	if err != nil {
		return nil, err
	}
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		locked, err := models.Lock[models.NodeStack](u.Ctx, clone.ID)
		if err != nil {
			return err
		}
		if locked == nil {
			return refuse("The stack no longer exists.")
		}
		if err := models.Update(u.Ctx, locked, apiwrite.M(
			"is_git_submodules_enabled", source.IsGitSubmodulesEnabled, "is_git_lfs_enabled", source.IsGitLfsEnabled,
			"is_git_shallow_clone_enabled", source.IsGitShallowCloneEnabled, "is_failover_enabled", source.IsFailoverEnabled)); err != nil {
			return err
		}
		clone = locked
		class := apiwrite.ModelOf("node_stack").Class
		if err := attachTags(u, class, source.ID, clone.ID); err != nil {
			return err
		}
		sourceServices, err := models.List[models.NodeWorkload](u.Ctx, "id", "node_stack_id=$1 AND stack_service IS NOT NULL", source.ID)
		if err != nil {
			return err
		}
		cloneServices, err := models.List[models.NodeWorkload](u.Ctx, "id", "node_stack_id=$1 AND stack_service IS NOT NULL", clone.ID)
		if err != nil {
			return err
		}
		byService := map[string]*models.NodeWorkload{}
		for _, service := range cloneServices {
			byService[text(service.StackService)] = service
		}
		for _, service := range sourceServices {
			cloneService := byService[text(service.StackService)]
			if cloneService == nil {
				continue
			}
			if err := copyVariables(u, service.ID, cloneService.ID, true); err != nil {
				return err
			}
			if err := copyScheduledTasks(u, service.ID, cloneService); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return clone, nil
}
