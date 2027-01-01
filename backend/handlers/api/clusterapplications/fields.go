package clusterapplications

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/nodefailover"
	"app/internal/workload"
	"app/models"
)

const mib = 1 << 20

// related has the UUIDs of the records that an application belongs to or uses.
type related struct {
	Workload    int64   `db:"id"`
	Stack       *string `db:"stack"`
	StackLabel  *string `db:"stack_label"`
	Project     *string `db:"project"`
	Environment *string `db:"environment"`
	Credential  *string `db:"credential"`
	GitHub      *string `db:"github"`
	GitLab      *string `db:"gitlab"`
	Gitea       *string `db:"gitea"`
	PrivateKey  *string `db:"private_key"`
}

type replica struct {
	Workload int64   `db:"node_workload_id"`
	UUID     string  `db:"uuid"`
	Name     string  `db:"name"`
	Cluster  *string `db:"cluster"`
}

type selection struct {
	Workload int64  `db:"node_workload_id"`
	UUID     string `db:"uuid"`
}

// present gives the answer for each application. The caller checked that the token can see them.
func present(c *apiwrite.Call, workloads []*models.NodeWorkload) ([]any, error) {
	list := []any{}
	if len(workloads) == 0 {
		return list, nil
	}
	ids := make([]int64, len(workloads))
	for i, w := range workloads {
		ids[i] = w.ID
	}
	rows, err := models.Select[related](c.Ctx, `SELECT w.id, s.uuid AS stack, s.dns_label AS stack_label, p.uuid AS project, e.uuid AS environment, r.uuid AS credential, gh.uuid AS github,
 gl.uuid AS gitlab, gt.uuid AS gitea, k.uuid AS private_key
FROM node_workloads w
LEFT JOIN node_stacks s ON s.id = w.node_stack_id
LEFT JOIN projects p ON p.id = w.project_id
LEFT JOIN environments e ON e.id = w.environment_id
LEFT JOIN registry_credentials r ON r.id = w.registry_credential_id
LEFT JOIN github_apps gh ON gh.id = w.github_app_id
LEFT JOIN gitlab_apps gl ON gl.id = w.gitlab_app_id
LEFT JOIN gitea_apps gt ON gt.id = w.gitea_app_id
LEFT JOIN private_keys k ON k.id = w.private_key_id
WHERE w.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	links := map[int64]*related{}
	for _, row := range rows {
		links[row.Workload] = row
	}
	placed, err := models.Select[replica](c.Ctx, `SELECT x.node_workload_id, n.uuid, n.name, c.uuid AS cluster
FROM node_workload_nodes x JOIN nodes n ON n.id = x.node_id LEFT JOIN node_clusters c ON c.id = n.node_cluster_id
WHERE x.node_workload_id = ANY($1) ORDER BY x.node_id, x.instance`, ids)
	if err != nil {
		return nil, err
	}
	replicas := map[int64][]*replica{}
	for _, row := range placed {
		replicas[row.Workload] = append(replicas[row.Workload], row)
	}
	selected, err := models.Select[selection](c.Ctx, `SELECT s.node_workload_id, n.uuid FROM node_workload_selected_nodes s JOIN nodes n ON n.id = s.node_id
WHERE s.node_workload_id = ANY($1) ORDER BY n.id`, ids)
	if err != nil {
		return nil, err
	}
	servers := map[int64][]any{}
	for _, row := range selected {
		servers[row.Workload] = append(servers[row.Workload], row.UUID)
	}
	latest, err := models.List[models.NodeWorkloadRevision](c.Ctx, "id", "id IN (SELECT max(id) FROM node_workload_revisions WHERE node_workload_id = ANY($1) GROUP BY node_workload_id)", ids)
	if err != nil {
		return nil, err
	}
	revisions := map[int64]*models.NodeWorkloadRevision{}
	for _, row := range latest {
		revisions[row.NodeWorkloadID] = row
	}
	for _, w := range workloads {
		link := links[w.ID]
		if link == nil {
			link = &related{}
		}
		row, err := fields(c, w, link, replicas[w.ID], servers[w.ID], revisions[w.ID])
		if err != nil {
			return nil, err
		}
		list = append(list, row)
	}
	return list, nil
}

func fields(c *apiwrite.Call, w *models.NodeWorkload, link *related, placed []*replica, selected []any, revision *models.NodeWorkloadRevision) (*apiwrite.Map, error) {
	status, err := workload.Status(c.Unit, w)
	if err != nil {
		return nil, err
	}
	var image *string
	configuration := apiwrite.M()
	if revision != nil {
		image = revision.Image
		raw, err := revision.Configuration.Open(c.Crypt)
		if err != nil {
			return nil, err
		}
		if decoded, _ := apiwrite.Decode([]byte(raw)); decoded != nil {
			if stored, ok := decoded.(*apiwrite.Map); ok {
				configuration = stored
			}
		}
	}
	resources, _ := configuration.Get("resources").(*apiwrite.Map)
	if resources == nil {
		resources = apiwrite.M()
	}

	// Commands, header values, options and labels can have secrets.
	sensitive := c.P.Sensitive
	if sensitive {
		if sensitive, err = clusternode.AllowsWorkload(c.Ctx, c.P, clusternode.ReadSensitive, w.ID); err != nil {
			return nil, err
		}
	}
	secret := func(value any) any {
		if sensitive {
			return value
		}
		return nil
	}
	password := any(nil)
	if sensitive && w.HTTPBasicAuthPassword != nil {
		password = w.HTTPBasicAuthPassword.Text(c.Crypt)
	}

	var hostname, cluster any
	if name := w.InternalDNSName; name != nil && *name != "" {
		hostname = *name + workload.DNSSuffix
	}
	if link.StackLabel != nil && w.StackService != nil {
		hostname = strings.ToLower(*w.StackService) + "." + workload.StackSearchDomain(*link.StackLabel)
	}
	servers, counts := []any{}, map[string]*apiwrite.Map{}
	for i, p := range placed {
		if i == 0 {
			cluster = p.Cluster
		}
		if server := counts[p.UUID]; server != nil {
			server.Set("replicas", server.Get("replicas").(int64)+1)
			continue
		}
		counts[p.UUID] = apiwrite.M("uuid", p.UUID, "name", p.Name, "replicas", int64(1))
		servers = append(servers, counts[p.UUID])
	}
	if selected == nil {
		selected = []any{}
	}
	cookie := "lb"
	if w.StickySessionCookieName != nil {
		cookie = *w.StickySessionCookieName
	}
	timeout := w.DeploymentCommandTimeout
	if timeout == 0 {
		timeout = 300
	}

	row := apiwrite.M(
		"uuid", w.UUID, "name", w.Name, "description", w.Description, "type", typeOf(w), "status", status,
		"desired_state", w.DesiredState, "build_pack", w.SourceType, "database_type", w.DatabaseType, "image", image,
		"git_repository", w.GitRepository, "git_branch", w.GitBranch, "base_directory", w.BaseDirectory,
		"dockerfile_location", w.DockerfileLocation, "publish_directory", w.PublishDirectory,
		"docker_registry_image_name", w.DockerRegistryImageName, "docker_registry_image_tag", w.DockerRegistryImageTag,
		"registry_credential_uuid", link.Credential, "git_commit_sha", w.GitCommitSha, "git_ssh_known_hosts", w.GitSSHKnownHosts, "git_source", gitSource(w),
		"github_app_uuid", link.GitHub, "gitlab_app_uuid", link.GitLab, "gitea_app_uuid", link.Gitea, "private_key_uuid", link.PrivateKey,
		"start_command", secret(items(configuration.Get("command"))), "dockerfile", secret(w.Dockerfile),
		"domains", urlsOf(w), "force_https", w.ForceHTTPS, "www_redirect", w.WwwRedirect, "permanent_redirect", w.PermanentRedirect,
		"is_http_basic_auth_enabled", w.IsHTTPBasicAuthEnabled, "http_basic_auth_username", w.HTTPBasicAuthUsername, "http_basic_auth_password", password,
		"ingress_allowed_ips", items(w.IngressAllowedIPs.Decode()), "ingress_request_headers", secret(items(w.IngressRequestHeaders.Decode())),
		"ingress_response_headers", items(w.IngressResponseHeaders.Decode()),
		"is_gzip_enabled", w.IsGzipEnabled, "is_stripprefix_enabled", w.IsStripprefixEnabled,
		"is_sticky_session_enabled", w.IsStickySessionEnabled, "sticky_session_cookie_name", cookie, "sticky_session_max_age", number(w.StickySessionMaxAge),
		"is_maintenance_enabled", w.IsMaintenanceEnabled, "maintenance_page", w.MaintenancePage,
		"custom_docker_run_options", secret(w.CustomDockerRunOptions), "custom_labels", secret(w.CustomLabels),
		"is_gpu_enabled", w.IsGPUEnabled, "gpu_count", w.GPUCount, "gpu_device_ids", w.GPUDeviceIDs,
		"pre_deployment_command", secret(w.PreDeploymentCommand), "post_deployment_command", secret(w.PostDeploymentCommand),
		"deployment_command_timeout", timeout, "internal_hostname", hostname,
		"cpu_limit", resources.Get("cpu_limit"), "cpu_reservation", resources.Get("cpu_reservation"),
		"memory_limit_mb", megabytes(resources.Get("memory_limit_bytes")), "memory_reservation_mb", megabytes(resources.Get("memory_reservation_bytes")),
		"is_auto_deploy_enabled", w.IsAutoDeployEnabled, "is_auto_cancel_queued_deployments_enabled", w.IsAutoCancelQueuedDeploymentsEnabled,
		"is_auto_cancel_building_deployments_enabled", w.IsAutoCancelBuildingDeploymentsEnabled, "watch_paths", w.WatchPaths,
		"is_git_submodules_enabled", w.IsGitSubmodulesEnabled, "is_git_lfs_enabled", w.IsGitLfsEnabled, "is_git_shallow_clone_enabled", w.IsGitShallowCloneEnabled,
		"replicas", max(1, w.Replicas), "selected_server_uuids", selected, "preview_deployments_enabled", w.PreviewDeploymentsEnabled,
		"stack_uuid", link.Stack, "stack_service", w.StackService, "project_uuid", link.Project, "environment_uuid", link.Environment,
		"cluster_uuid", cluster, "servers", servers, "created_at", models.JSONTime(w.CreatedAt), "updated_at", models.JSONTime(w.UpdatedAt),
	)
	if nodefailover.Enabled {
		row.Set("is_failover_enabled", w.IsFailoverEnabled)
	}
	if workload.IsDatabase(w) {
		return row, addDatabase(c, w, row, sensitive)
	}
	return row, nil
}

func typeOf(w *models.NodeWorkload) string {
	switch {
	case w.NodeStackID != nil:
		return "stack-service"
	case w.PreviewOfID != nil:
		return "preview"
	}
	return "application"
}

func gitSource(w *models.NodeWorkload) any {
	switch {
	case w.GitRepository == nil:
		return nil
	case w.GitHubAppID != nil:
		return "github-app"
	case w.GitLabAppID != nil:
		return "gitlab-app"
	case w.GiteaAppID != nil:
		return "gitea-app"
	case w.PrivateKeyID != nil:
		return "deploy-key"
	}
	return "public"
}

func urlsOf(w *models.NodeWorkload) []any {
	list := []any{}
	for _, item := range items(w.DomainRoutes.Decode()) {
		route, ok := item.(*apiwrite.Map)
		if !ok {
			continue
		}
		address := apiwrite.String(route.Get("scheme")) + "://" + apiwrite.String(route.Get("host"))
		if port := route.Get("port"); !apiwrite.Blank(port) {
			address += ":" + apiwrite.String(port)
		}
		list = append(list, address+apiwrite.String(route.Get("path")))
	}
	return list
}

// items are the values of a stored list, never nil.
func items(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	case *apiwrite.Map:
		list := []any{}
		for _, key := range v.Keys() {
			list = append(list, v.Get(key))
		}
		return list
	}
	return []any{}
}

func megabytes(bytes any) any {
	if bytes == nil {
		return nil
	}
	return apiwrite.Int(bytes) / mib
}

func number(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}
