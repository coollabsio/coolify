package clusterapplications

import (
	"encoding/base64"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/composestore"
	"app/internal/nodebuild"
	"app/internal/nodefailover"
	"app/internal/nodestack"
	"app/internal/workload"
	"app/models"
)

var (
	errNoStack   = apiwrite.NotFound("Cluster stack")
	errNoService = apiwrite.FailMessage(404, "Service not found.")
	gitOptions   = []string{"is_git_submodules_enabled", "is_git_lfs_enabled", "is_git_shallow_clone_enabled"}
)

func isStack(c *apiwrite.Call) bool { return strings.HasPrefix(c.R.URL.Path, "/api/v1/cluster-stacks") }

// settings are the fields of the request without the name of the service, which find reads.
func settings(c *apiwrite.Call) (apiwrite.Input, error) {
	in, err := c.All()
	if err != nil || !isStack(c) {
		return in, err
	}
	fields := []string{}
	for _, key := range in.Keys() {
		if key != "service" {
			fields = append(fields, key)
		}
	}
	return in.Only(fields...), nil
}

// findStack loads the stack of the path. One that the caller cannot see does not exist for them. One that they can only see gives a 403.
func findStack(c *apiwrite.Call, level string) (*models.NodeStack, error) {
	stack, err := models.FirstOwned[models.NodeStack](c.Ctx, c.P.TeamID, "", "uuid=$2", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if stack == nil {
		return nil, errNoStack
	}
	if visible, err := clusternode.AllowsStack(c.Ctx, c.P, clusternode.Read, stack.ID); err != nil {
		return nil, err
	} else if !visible {
		return nil, errNoStack
	}
	if allowed, err := clusternode.AllowsStack(c.Ctx, c.P, level, stack.ID); err != nil {
		return nil, err
	} else if !allowed {
		return nil, apiwrite.Denied("")
	}
	return stack, nil
}

// findService loads the application of the service that the request names.
func findService(c *apiwrite.Call, level string) (*models.NodeWorkload, error) {
	stack, err := findStack(c, level)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	name := in.Text("service")
	if name == "" {
		errs := apiwrite.NewErrors()
		errs.Add("service", "The service field is required.")
		return nil, apiwrite.Invalid(errs)
	}
	service, err := models.First[models.NodeWorkload](c.Ctx, "", "node_stack_id=$1 AND stack_service=$2", stack.ID, name)
	if err == nil && service == nil {
		err = errNoService
	}
	return service, err
}

// wholeStack is the stack of the path when the request names no service. It is nil for an application, a database and one service.
func wholeStack(c *apiwrite.Call, level string) (*models.NodeStack, error) {
	if !isStack(c) {
		return nil, nil
	}
	in, err := c.All()
	if err != nil || in.Has("service") {
		return nil, err
	}
	return findStack(c, level)
}

// Stacks lists the stacks that the token can see, without their services.
func Stacks(c *apiwrite.Call) (*apiwrite.Response, error) {
	stacks, err := models.ListOwned[models.NodeStack](c.Ctx, c.P.TeamID, "id", "true")
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, stack := range stacks {
		visible, err := clusternode.AllowsStack(c.Ctx, c.P, clusternode.Read, stack.ID)
		if err != nil {
			return nil, err
		}
		if !visible {
			continue
		}
		row, err := stackRow(c, stack)
		if err != nil {
			return nil, err
		}
		list = append(list, row)
	}
	return apiwrite.JSON(200, list)
}

// Stack gives one stack with its services.
func Stack(c *apiwrite.Call) (*apiwrite.Response, error) {
	stack, err := findStack(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	row, err := stackRow(c, stack)
	if err != nil {
		return nil, err
	}
	services, err := stackServices(c, stack)
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, service := range services {
		service := service.(*apiwrite.Map)
		list = append(list, apiwrite.M("uuid", service.Get("uuid"), "service", service.Get("stack_service"), "name", service.Get("name"),
			"status", service.Get("status"), "servers", service.Get("servers")))
	}
	row.Set("services", list)
	return apiwrite.JSON(200, row)
}

// StackServices lists the services of a stack with the fields of an application.
func StackServices(c *apiwrite.Call) (*apiwrite.Response, error) {
	stack, err := findStack(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	list, err := stackServices(c, stack)
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, list)
}

func stackServices(c *apiwrite.Call, stack *models.NodeStack) ([]any, error) {
	services, err := nodestack.Services(c.Ctx, stack.ID)
	if err != nil {
		return nil, err
	}
	return present(c, services)
}

func stackRow(c *apiwrite.Call, stack *models.NodeStack) (*apiwrite.Map, error) {
	type related struct {
		Project     *string `db:"project"`
		Environment *string `db:"environment"`
		Cluster     *string `db:"cluster"`
		GitHub      *string `db:"github"`
		GitLab      *string `db:"gitlab"`
		Gitea       *string `db:"gitea"`
		PrivateKey  *string `db:"private_key"`
	}
	links, err := models.Select[related](c.Ctx, `SELECT p.uuid AS project, e.uuid AS environment, n.uuid AS cluster, gh.uuid AS github,
 gl.uuid AS gitlab, gt.uuid AS gitea, k.uuid AS private_key
FROM node_stacks s
LEFT JOIN projects p ON p.id = s.project_id
LEFT JOIN environments e ON e.id = s.environment_id
LEFT JOIN node_clusters n ON n.id = s.node_cluster_id
LEFT JOIN github_apps gh ON gh.id = s.github_app_id
LEFT JOIN gitlab_apps gl ON gl.id = s.gitlab_app_id
LEFT JOIN gitea_apps gt ON gt.id = s.gitea_app_id
LEFT JOIN private_keys k ON k.id = s.private_key_id
WHERE s.id = $1`, stack.ID)
	if err != nil {
		return nil, err
	}
	link := links[0]
	statuses, err := nodestack.Statuses(c.Unit, stack.ID)
	if err != nil {
		return nil, err
	}
	// The Compose file can have secrets.
	var source, changes any
	if c.P.Sensitive {
		allowed, err := clusternode.AllowsStack(c.Ctx, c.P, clusternode.ReadSensitive, stack.ID)
		if err != nil {
			return nil, err
		}
		if allowed {
			source = stack.ComposeRaw
		}
	}
	if stack.ComposeChanges != nil {
		changes = stack.ComposeChanges.Decode()
	}
	row := apiwrite.M("uuid", stack.UUID, "name", stack.Name, "template", stack.Template, "status", statuses[stack.ID],
		"deploy_status", stack.DeployStatus, "deploy_error", stack.DeployError,
		"git_repository", stack.GitRepository, "git_branch", stack.GitBranch, "base_directory", stack.BaseDirectory,
		"docker_compose_location", stack.ComposeLocation, "commit_sha", stack.CommitSha,
		"is_git_submodules_enabled", stack.IsGitSubmodulesEnabled, "is_git_lfs_enabled", stack.IsGitLfsEnabled,
		"is_git_shallow_clone_enabled", stack.IsGitShallowCloneEnabled, "git_ssh_known_hosts", stack.GitSSHKnownHosts,
		"github_app_uuid", link.GitHub, "gitlab_app_uuid", link.GitLab, "gitea_app_uuid", link.Gitea, "private_key_uuid", link.PrivateKey,
		"docker_compose_raw", source, "compose_changes", changes, "dns_label", stack.DNSLabel, "search_domain", workload.StackSearchDomain(stack.DNSLabel),
		"project_uuid", link.Project, "environment_uuid", link.Environment, "cluster_uuid", link.Cluster,
		"created_at", models.JSONTime(stack.CreatedAt), "updated_at", models.JSONTime(stack.UpdatedAt))
	if nodefailover.Enabled {
		row.Set("is_failover_enabled", stack.IsFailoverEnabled)
	}
	return row, nil
}

// CreateStackFromTemplate creates a stack from a one-click service, and deploys it with instant_deploy.
func CreateStackFromTemplate(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	return createStack(c, in, []apiwrite.FieldRules{apiwrite.F("type", "required|string|max:255")}, func(input nodestack.Input) (*models.NodeStack, error) {
		template, err := composestore.FindTemplate(c.Unit, in.Text("type"))
		if err != nil {
			return nil, err
		}
		if template == nil || template.Compose == "" {
			return nil, apiwrite.NotFound("Service template")
		}
		if err := c.Commit(); err != nil {
			return nil, err
		}
		input.Template, input.Compose = template.Key, template.Compose
		return nodestack.Create(c.Ctx, c.Acting(), input)
	})
}

// stackSources are the fields for a private repository. A request has at most one.
var stackSources = []struct{ field, kind, label string }{{"github_app_uuid", "github-app", "GitHub App"}, {"gitlab_app_uuid", "gitlab-app", "GitLab App"},
	{"gitea_app_uuid", "gitea-app", "Gitea / Forgejo App"}, {"private_key_uuid", "deploy-key", "Private key"}}

// CreateStackFromGit creates a stack from a Compose file in a repository, and deploys it with instant_deploy.
func CreateStackFromGit(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	used := -1
	var fields []apiwrite.FieldRules
	for i, source := range stackSources {
		if used < 0 && in.Filled(source.field) {
			used = i
		}
		rules := "nullable|string"
		var others []string
		for _, other := range stackSources[i+1:] {
			others = append(others, other.field)
		}
		if others != nil {
			rules += "|prohibits:" + strings.Join(others, ",")
		}
		fields = append(fields, apiwrite.F(source.field, rules))
	}
	field := ""
	if used >= 0 {
		field = stackSources[used].field
	}
	fields = append(fields, apiwrite.F("git_repository", repositoryRules(field)...), apiwrite.F("git_branch", "required", "string", "max:255", apiwrite.RuleFunc(apiwrite.GitBranch)),
		apiwrite.F("base_directory", nodebuild.PathRules...), apiwrite.F("docker_compose_location", nodebuild.PathRules...))
	return createStack(c, in, fields, func(input nodestack.Input) (*models.NodeStack, error) {
		source := &nodestack.Source{BaseDirectory: in.Text("base_directory"), ComposeLocation: in.Text("docker_compose_location"),
			GitSource: nodebuild.GitSource{Repository: strings.TrimSpace(in.Text("git_repository")), Branch: strings.TrimSpace(in.Text("git_branch"))}}
		if used >= 0 {
			var err error
			if source.Source, source.Repository, err = teamSource(c, stackSources[used].kind, stackSources[used].label, in.Text(field), source.Repository); err != nil {
				return nil, err
			}
		}
		if err := c.Commit(); err != nil {
			return nil, err
		}
		input.Source = source
		return nodestack.CreateFromGit(c.Ctx, c.Acting(), input)
	})
}

// createStack checks the fields that each new stack has and the ones of its source, stores it, and deploys it with instant_deploy.
func createStack(c *apiwrite.Call, in apiwrite.Input, source []apiwrite.FieldRules, store func(nodestack.Input) (*models.NodeStack, error)) (*apiwrite.Response, error) {
	fields := append([]apiwrite.FieldRules{
		apiwrite.F("project_uuid", "required|string"),
		apiwrite.F("environment_uuid", "required_without:environment_name|string|nullable"),
		apiwrite.F("environment_name", "required_without:environment_uuid|string|nullable"),
		apiwrite.F("cluster_uuid", "required_without:server_uuid|string|nullable"),
		apiwrite.F("server_uuid", "required_without:cluster_uuid|string|nullable"),
		apiwrite.F("name", "string|nullable|max:255"),
		apiwrite.F("instant_deploy", "boolean"),
		apiwrite.F("spread", "boolean"),
	}, source...)
	names := make([]string, len(fields))
	for i, field := range fields {
		names[i] = field.Name
	}
	errs := in.Validate(apiwrite.APIMessages(nil), fields...).Extra(in, names...)
	spread := in.Boolean("spread", false)
	if spread && in.Filled("server_uuid") {
		errs.Add("spread", "Select the cluster, not one server, to spread the stack across the cluster.")
	}
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	place, deploy, err := newPlace(c, in)
	if err != nil {
		return nil, err
	}
	c.SlowReply(slowTime)
	stack, err := store(nodestack.Input{EnvironmentID: place.EnvironmentID, ClusterID: place.ClusterID, NodeID: place.NodeID, Spread: spread,
		Name: in.Text("name"), User: stackUser(c)})
	if err != nil {
		return nil, actionError(err)
	}
	if err := stackAudit(c, "created", stack); err != nil {
		return nil, err
	}
	var deployment any
	if deploy {
		// Commit first: the stack exists also when its deployment is refused.
		if err := c.Commit(); err != nil {
			return nil, err
		}
		started, err := nodestack.Deploy(c.Unit, stack.ID, &c.P.UserID)
		if refusal := refusalOf(err); refusal != nil {
			return nil, apiwrite.Fail(status(refusal), apiwrite.M("message", "The resource is created, but it cannot be deployed: "+refusal.Message, "uuid", stack.UUID))
		}
		if err != nil {
			return nil, err
		}
		deployment = started.UUID
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", stack.UUID, "deployment_uuid", deployment, "build_uuid", nil, "deploying", deploy))
}

func stackUser(c *apiwrite.Call) nodestack.User {
	return nodestack.User{ID: &c.P.UserID, Actor: c.P, Sees: sees(c)}
}

func stackAudit(c *apiwrite.Call, event string, stack *models.NodeStack) error {
	return c.Audit("api.cluster.stack_"+event, apiwrite.M("team_id", stack.TeamID, "stack_uuid", stack.UUID, "stack_name", stack.Name))
}

// UpdateStack changes the name, the namespace, the Compose file or the Git options of a stack.
func UpdateStack(c *apiwrite.Call) (*apiwrite.Response, error) {
	stack, err := findStack(c, clusternode.Write)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if in.Has("docker_compose_raw") {
		in.Set("docker_compose_raw", composeOf(in))
	}
	rules := []apiwrite.FieldRules{apiwrite.F("name", "sometimes|string|min:1|max:255"), apiwrite.F("dns_label", "sometimes|string"),
		apiwrite.F("docker_compose_raw", "sometimes|string|min:1|max:262144"), apiwrite.F("git_ssh_known_hosts", "sometimes|nullable|string|max:65535")}
	allowed := []string{"name", "dns_label", "docker_compose_raw", "git_ssh_known_hosts"}
	for _, option := range gitOptions {
		rules, allowed = append(rules, apiwrite.F(option, "sometimes|boolean")), append(allowed, option)
	}
	if nodefailover.Enabled {
		rules, allowed = append(rules, apiwrite.F("is_failover_enabled", "sometimes|boolean")), append(allowed, "is_failover_enabled")
	}
	if err := validate(in, allowed, rules...); err != nil {
		return nil, err
	}
	columns := apiwrite.M()
	if in.Has("name") {
		columns.Set("name", strings.TrimSpace(in.Text("name")))
	}
	if stack.GitRepository == nil && hasAny(in, append([]string{"git_ssh_known_hosts"}, gitOptions...)) {
		return nil, apiwrite.FailMessage(422, "This stack has no Git repository.")
	}
	errs := apiwrite.NewErrors()
	if nodebuild.CheckHostKeys(errs, in.Text("git_ssh_known_hosts")); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	for _, option := range gitOptions {
		if !in.Has(option) {
			continue
		}
		columns.Set(option, in.Boolean(option, true))
	}
	if nodefailover.Enabled && in.Has("is_failover_enabled") {
		columns.Set("is_failover_enabled", in.Boolean("is_failover_enabled", false))
	}
	// The Compose file goes first, so its refusal changes nothing.
	var changes any
	if in.Has("docker_compose_raw") {
		c.SlowReply(slowTime)
		if err := c.Commit(); err != nil {
			return nil, err
		}
		made, err := nodestack.Edit(c.Ctx, c.Acting(), stack.ID, in.Text("docker_compose_raw"), stackUser(c))
		if err != nil {
			return nil, actionError(err)
		}
		if made != nil {
			changes = made.Columns(c.Unit)
		}
	}
	if in.Has("dns_label") {
		if _, err := nodestack.Rename(c.Unit, stack.ID, in.Text("dns_label")); err != nil {
			return nil, actionError(err)
		}
	}
	if in.Has("git_ssh_known_hosts") {
		if err := nodestack.SaveHostKeys(c.Unit, stack.ID, strings.TrimSpace(in.Text("git_ssh_known_hosts"))); err != nil {
			return nil, err
		}
	}
	if columns.Len() > 0 {
		if stack, err = models.Lock[models.NodeStack](c.Ctx, stack.ID); err != nil {
			return nil, err
		}
		if stack == nil {
			return nil, errNoStack
		}
		if err := models.Update(c.Ctx, stack, columns); err != nil {
			return nil, err
		}
	}
	if err := stackAudit(c, "updated", stack); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("uuid", stack.UUID, "compose_changes", changes))
}

// composeOf reads a Compose file that is text or base64.
func composeOf(in apiwrite.Input) any {
	source, ok := in.Get("docker_compose_raw").(string)
	if !ok {
		return in.Get("docker_compose_raw")
	}
	compact := strings.Join(strings.Fields(source), "")
	if decoded, err := base64.StdEncoding.DecodeString(compact); err == nil && len(decoded) > 0 && utf8.Valid(decoded) {
		return string(decoded)
	}
	return source
}

// DeleteStack removes the services from each server and then deletes the stack, in the background.
func DeleteStack(c *apiwrite.Call) (*apiwrite.Response, error) {
	stack, err := findStack(c, clusternode.Delete)
	if err != nil {
		return nil, err
	}
	in, err := c.All()
	if err != nil {
		return nil, err
	}
	if err := nodestack.QueueDelete(c.Unit, stack.ID, &c.P.UserID, in.Boolean("delete_volumes", true)); err != nil {
		return nil, answer(err)
	}
	if err := stackAudit(c, "deleted", stack); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Cluster stack deletion request queued.")
}

// DeployStack deploys each service after the services that it depends on.
func DeployStack(c *apiwrite.Call) (*apiwrite.Response, error) {
	stack, err := findStack(c, clusternode.Deploy)
	if err != nil {
		return nil, err
	}
	deployment, err := nodestack.Deploy(c.Unit, stack.ID, &c.P.UserID)
	if err != nil {
		return nil, answer(err)
	}
	return apiwrite.JSON(200, apiwrite.M("message", "Deployment of "+stack.Name+" queued.", "deployment_uuid", deployment.UUID))
}

// StackDeployments lists the latest deployments of a stack, newest first.
func StackDeployments(c *apiwrite.Call) (*apiwrite.Response, error) {
	stack, err := findStack(c, clusternode.Read)
	if err != nil {
		return nil, err
	}
	deployments, err := models.List[models.NodeStackDeployment](c.Ctx, newest, "node_stack_id=$1", stack.ID)
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, d := range deployments {
		list = append(list, apiwrite.M("uuid", d.UUID, "status", d.Status, "commit_sha", d.CommitSha, "error", d.Error,
			"created_at", models.JSONTime(d.CreatedAt), "finished_at", models.JSONTime(d.FinishedAt)))
	}
	return apiwrite.JSON(200, list)
}

var (
	StopStack    = changing("Stop", "stop", findStackID, nodestack.Stop)
	RestartStack = changing("Restart", "restart", findStackID, nodestack.Restart)
)

func findStackID(c *apiwrite.Call) (int64, string, error) {
	stack, err := findStack(c, clusternode.Deploy)
	if err != nil {
		return 0, "", err
	}
	return stack.ID, stack.Name, nil
}

// sharedVolumes lists the volumes that the services of the stack share.
func sharedVolumes(c *apiwrite.Call, stack *models.NodeStack) (*apiwrite.Response, error) {
	volumes, err := models.List[models.NodeVolume](c.Ctx, "name, id", "node_stack_id=$1", stack.ID)
	if err != nil {
		return nil, err
	}
	type mount struct {
		Volume   int64   `db:"node_volume_id"`
		Service  *string `db:"stack_service"`
		Path     string  `db:"mount_path"`
		ReadOnly bool    `db:"read_only"`
	}
	mounts, err := models.Select[mount](c.Ctx, `SELECT m.node_volume_id, w.stack_service, m.mount_path, m.read_only
FROM node_volume_mounts m JOIN node_workloads w ON w.id = m.node_workload_id WHERE w.node_stack_id = $1 ORDER BY m.node_workload_id, m.id`, stack.ID)
	if err != nil {
		return nil, err
	}
	list := []any{}
	for _, volume := range volumes {
		row, err := volumeRow(c, workload.Mounted{NodeVolume: volume})
		if err != nil {
			return nil, err
		}
		services := []any{}
		for _, m := range mounts {
			if m.Volume == volume.ID {
				services = append(services, apiwrite.M("service", m.Service, "mount_path", m.Path, "read_only", m.ReadOnly))
			}
		}
		row.Set("mount_path", nil)
		row.Set("mounts", services)
		list = append(list, row)
	}
	return apiwrite.JSON(200, list)
}

// deleteSharedVolume deletes the data of a volume that no service mounts.
func deleteSharedVolume(c *apiwrite.Call, stack *models.NodeStack) (*apiwrite.Response, error) {
	if err := c.Commit(); err != nil {
		return nil, err
	}
	volume, err := workload.DeleteStackVolumeData(c.Ctx, c.Acting(), clusternode.Link(), stack.ID, c.Param("volume_uuid"))
	if err != nil {
		return nil, answer(err)
	}
	if volume == nil {
		return nil, apiwrite.FailMessage(404, "Volume not found.")
	}
	return apiwrite.Message(200, "Volume and its data deleted.")
}
