// Package nodepreview ports the pull request previews of cluster applications
// (decision 0025): DeployNodePreview, RemoveNodePreview, ClusterPreviews, the
// pull request webhook handling and the related jobs.
package nodepreview

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/compose"
	"app/internal/domains"
	"app/internal/envvars"
	"app/internal/gitsource"
	"app/internal/handoff"
	"app/internal/nodebuild"
	"app/internal/nodenetwork"
	"app/internal/phpvalue"
	"app/internal/workload"
	"app/models"
	"go.laravel.com/str"
)

// DefaultURLTemplate is NodeWorkload::DEFAULT_PREVIEW_URL_TEMPLATE.
const DefaultURLTemplate = "{{pr_id}}.{{domain}}"

const workloadClass = `App\Models\NodeWorkload`

// copiedColumns are DeployNodePreview::COPIED_COLUMNS, in their order.
var copiedColumns = []string{
	"team_id", "project_id", "environment_id",
	"source_type", "git_repository", "git_branch", "github_app_id", "gitlab_app_id", "gitea_app_id", "private_key_id",
	"base_directory", "publish_directory", "dockerfile_location", "build_target", "registry_credential_id",
	"include_coolify_default_variables", "redact_all_env_values_in_logs", "is_env_sorting_enabled",
	"health_check_enabled", "health_check_type", "health_check_command", "health_check_method",
	"health_check_scheme", "health_check_host", "health_check_port", "health_check_path",
	"health_check_return_code", "health_check_response_text", "health_check_interval",
	"health_check_timeout", "health_check_retries", "health_check_start_period", "custom_healthcheck_found",
	"is_http_basic_auth_enabled", "http_basic_auth_username", "http_basic_auth_password", "http_basic_auth_password_hash",
	"ingress_allowed_ips", "ingress_request_headers", "ingress_response_headers", "is_gzip_enabled", "is_stripprefix_enabled",
	"custom_docker_run_options", "custom_labels", "is_gpu_enabled", "gpu_count", "gpu_device_ids",
	"pre_deployment_command", "post_deployment_command", "deployment_command_timeout",
}

var proxyOptionColumns = []string{
	"is_http_basic_auth_enabled", "http_basic_auth_username", "http_basic_auth_password", "http_basic_auth_password_hash",
	"ingress_allowed_ips", "ingress_request_headers", "ingress_response_headers", "is_gzip_enabled", "is_stripprefix_enabled",
}

// variableColumns are the columns that a preview variable copies from the
// resolved variable of its parent (DeployNodePreview::VARIABLE_COLUMNS).
var variableColumns = []string{
	"value", "comment", "order", "is_multiline", "is_literal", "is_runtime", "is_buildtime",
	"is_shown_once", "is_required", "is_file_secret", "secret_file_uid", "secret_file_gid", "secret_file_mode",
	"uses_legacy_escaping", "preserve_compose_null",
}

// refusal is a text for the user.
func refusal(format string, args ...any) error {
	return &workload.Refusal{Message: fmt.Sprintf(format, args...)}
}

func denied(message string) error { return &workload.Refusal{Message: message, Denied: true} }

func text(value *string) string { return phpvalue.OrEmpty(value) }

// IsPreview tells whether the workload is the preview of a pull request.
func IsPreview(w *models.NodeWorkload) bool { return w.PreviewOfID != nil }

// CanHavePreviews is NodeWorkload::canHavePreviews().
func CanHavePreviews(w *models.NodeWorkload) bool {
	return nodebuild.UsesGit(w.SourceType) && !workload.IsDatabase(w) && w.NodeStackID == nil && !IsPreview(w)
}

// HasIngressRoutes is NodeWorkload::hasIngressRoutes().
func HasIngressRoutes(w *models.NodeWorkload) bool { return len(nodenetwork.Routes(w)) > 0 }

// Settings are ClusterPreviews::settings().
type Settings struct {
	IsPreviewDeploymentsEnabled  bool
	IsPrDeploymentsPublicEnabled bool
	PreviewUsesProductionValues  bool
	PreviewURLTemplate           string
}

// ReadSettings is ClusterPreviews::settings().
func ReadSettings(w *models.NodeWorkload) Settings {
	template := w.PreviewURLTemplate
	if strings.TrimSpace(template) == "" {
		template = DefaultURLTemplate
	}
	return Settings{
		IsPreviewDeploymentsEnabled:  w.PreviewDeploymentsEnabled,
		IsPrDeploymentsPublicEnabled: w.ForkPreviewDeploymentsEnabled,
		PreviewUsesProductionValues:  w.PreviewUsesProductionValues,
		PreviewURLTemplate:           template,
	}
}

// PullRequestHost is ClusterPreviews::pullRequestHost().
func PullRequestHost(w *models.NodeWorkload) string {
	switch {
	case w.GitHubAppID != nil:
		return "GitHub"
	case w.GitLabAppID != nil:
		return "GitLab"
	case w.GiteaAppID != nil:
		return "Gitea"
	}
	return ""
}

// SaveURLTemplate is ClusterPreviews::saveUrlTemplate(). It returns the saved
// template or a validation error.
func SaveURLTemplate(u *apiwrite.Unit, w *models.NodeWorkload, template string) (string, error) {
	template = strings.ReplaceAll(template, " ", "")
	if template == "" {
		return "", refusal("The previewUrlTemplate field is required.")
	}
	if utf8Len(template) > 255 {
		return "", refusal("The previewUrlTemplate field must not be greater than 255 characters.")
	}
	validChars := true
	for _, c := range template {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '{' || c == '}' || c == '_' || c == '-' {
			continue
		}
		validChars = false
		break
	}
	if !validChars || !strings.Contains(template, "{{domain}}") ||
		(!strings.Contains(template, "{{pr_id}}") && !strings.Contains(template, "{{random}}")) {
		return "", refusal("The template needs the domain placeholder and the pr_id or random placeholder. Use only letters, digits, dots, hyphens, and placeholders.")
	}
	if err := models.Update(u.Ctx, w, apiwrite.M("preview_url_template", template)); err != nil {
		return "", err
	}
	return template, nil
}

func utf8Len(s string) int { return len([]rune(s)) }

// PreviewRoutes are DeployNodePreview::previewRoutes(): each host of the parent
// routes with the template applied, keeping scheme, path, and port.
func PreviewRoutes(ctx context.Context, parent *models.NodeWorkload, number int64, cluster *models.NodeCluster) ([]nodenetwork.Route, error) {
	template := parent.PreviewURLTemplate
	if strings.TrimSpace(template) == "" {
		template = DefaultURLTemplate
	}
	random := strings.ToLower(str.Random(8))
	apply := func(domain string) string {
		value := strings.ReplaceAll(template, "{{domain}}", domain)
		value = strings.ReplaceAll(value, "{{pr_id}}", strconv.FormatInt(number, 10))
		return strings.ReplaceAll(value, "{{random}}", random)
	}
	if routes := nodenetwork.Routes(parent); len(routes) > 0 {
		list := make([]nodenetwork.Route, 0, len(routes))
		for _, route := range routes {
			list = append(list, normalizeRoute(nodenetwork.Route{
				Scheme: route.Scheme, Host: apply(route.Host), Port: route.Port, Path: route.Path, NoIndex: route.NoIndex,
			}))
		}
		return list, nil
	}
	members, err := models.List[models.Node](ctx, "id", "node_cluster_id=$1", cluster.ID)
	if err != nil {
		return nil, err
	}
	scheme, base := nodenetwork.GeneratedDomain(cluster, members)
	if base == "" {
		return nil, nil
	}
	return []nodenetwork.Route{normalizeRoute(nodenetwork.Route{
		Scheme: scheme, Host: apply(parent.UUID + "." + base), Port: healthCheckPort(parent), Path: "",
	})}, nil
}

func normalizeRoute(route nodenetwork.Route) nodenetwork.Route {
	route.Scheme = strings.ToLower(strings.TrimSpace(route.Scheme))
	if route.Scheme == "" {
		route.Scheme = "https"
	}
	route.Host = strings.ToLower(strings.TrimSpace(route.Host))
	route.Path = strings.TrimSpace(route.Path)
	if route.Path != "" && !strings.HasPrefix(route.Path, "/") {
		route.Path = "/" + route.Path
	}
	route.Path = strings.TrimRight(route.Path, "/")
	return route
}

func healthCheckPort(w *models.NodeWorkload) int64 {
	if p := strings.TrimSpace(text(w.HealthCheckPort)); p != "" {
		if n, err := strconv.ParseInt(p, 10, 64); err == nil && n != 0 {
			return n
		}
	}
	return 80
}

// DomainURLs are ClusterPreviews::domainUrls().
func DomainURLs(w *models.NodeWorkload) []string {
	routes := nodenetwork.Routes(w)
	out := make([]string, len(routes))
	for i, route := range routes {
		out[i] = route.URL()
	}
	return out
}

// ManualRef is DeployNodePreview::manualRef().
func ManualRef(parent *models.NodeWorkload, number int64) (string, error) {
	repository := regexpSCP.ReplaceAllString(text(parent.GitRepository), "ssh://$1/")
	parts, _ := phpvalue.ParseURL(repository)
	host := strings.ToLower(parts.Host)
	switch {
	case parent.GitLabAppID != nil:
		return "refs/merge-requests/" + strconv.FormatInt(number, 10) + "/head", nil
	case parent.GiteaAppID != nil:
		return "refs/pull/" + strconv.FormatInt(number, 10) + "/head", nil
	case strings.Contains(host, "bitbucket"):
		return "", refusal("Bitbucket has no ref of a pull request. Its previews deploy from the pull request webhook.")
	case strings.Contains(host, "gitlab"):
		return "refs/merge-requests/" + strconv.FormatInt(number, 10) + "/head", nil
	}
	return "refs/pull/" + strconv.FormatInt(number, 10) + "/head", nil
}

var regexpSCP = regexp.MustCompile(`\A[^@/]+@([^:/]+):`)

// Deployed is the result of Deploy.
type Deployed struct {
	Preview      *models.NodeWorkload
	Build        *models.NodeBuild
	BuildCreated bool
	DomainError  *string
}

// DeployOptions are the arguments of DeployNodePreview::handle().
type DeployOptions struct {
	PullRequestID int64
	CommitSHA     *string
	Ref           string
	URL           *string
	FromFork      bool
	Actor         clusternode.Actor
	Requester     *int64
}

// Deploy is DeployNodePreview::handle(). The caller loaded parent with the team
// of the user.
func Deploy(ctx context.Context, s *apiwrite.Service, parent *models.NodeWorkload, o DeployOptions) (*Deployed, error) {
	read := s.Context(ctx)
	existing, err := models.Exists[models.NodeWorkload](read, "preview_of_id=$1 AND pull_request_id=$2", parent.ID, o.PullRequestID)
	if err != nil {
		return nil, err
	}
	if o.Requester != nil {
		// A deploy of an existing preview needs the level Deploy on the parent. A new one changes the parent.
		level := clusternode.Write
		if existing {
			level = clusternode.Deploy
		}
		if err := authorize(read, o.Actor, level, parent.ID); err != nil {
			return nil, err
		}
	}
	if parent, err = models.First[models.NodeWorkload](read, "", "id=$1", parent.ID); err != nil {
		return nil, err
	}
	if parent == nil {
		return nil, refusal("The application no longer exists.")
	}
	if err := ensureDeployable(parent, o.PullRequestID, o.CommitSHA, o.Ref, o.FromFork); err != nil {
		return nil, err
	}
	node, err := firstNode(ctx, s, parent.ID)
	if err != nil {
		return nil, err
	}
	if node == nil || node.NodeClusterID == nil {
		return nil, refusal("The application has no server in a cluster. Deploy it first.")
	}
	cluster, err := models.First[models.NodeCluster](read, "", "id=$1", *node.NodeClusterID)
	if err != nil {
		return nil, err
	}
	if cluster == nil {
		return nil, refusal("The application has no server in a cluster. Deploy it first.")
	}
	if !nodenetwork.AcceptsNewResources(cluster) {
		return nil, refusal("The cluster network is not ready.")
	}

	var preview *models.NodeWorkload
	var created, forkChanged, proxyChanged bool
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		if _, err := models.Lock[models.NodeCluster](u.Ctx, cluster.ID); err != nil { // It comes before the workloads.
			return err
		}
		lockedParent, err := models.Lock[models.NodeWorkload](u.Ctx, parent.ID)
		if err != nil {
			return err
		}
		if lockedParent == nil {
			return refusal("The application no longer exists.")
		}
		parent = lockedParent
		current, err := models.Load[models.NodeWorkload](u.Ctx, "preview_of_id=$1 AND pull_request_id=$2", parent.ID, o.PullRequestID)
		if err != nil {
			return err
		}
		if current != nil && current.DesiredState == "removed" {
			return refusal("The preview of pull request #%d is being removed. Deploy it again when the removal finishes.", o.PullRequestID)
		}
		values, err := copyValues(u, parent)
		if err != nil {
			return err
		}
		if o.URL != nil {
			values.Set("pull_request_url", *o.URL)
		} else if current != nil {
			values.Set("pull_request_url", current.PullRequestURL)
		} else {
			values.Set("pull_request_url", nil)
		}
		values.Set("pull_request_ref", o.Ref)
		values.Set("pull_request_from_fork", o.FromFork)
		created = current == nil
		if created && existing && o.Requester != nil {
			if err := authorize(u.Ctx, o.Actor, clusternode.Write, parent.ID); err != nil {
				return err
			}
		}
		forkChanged = !created && current.PullRequestFromFork != o.FromFork
		if created {
			values.Set("preview_of_id", parent.ID)
			values.Set("pull_request_id", o.PullRequestID)
			values.Set("name", phpvalue.Limit(parent.Name, 240)+"-pr-"+strconv.FormatInt(o.PullRequestID, 10))
			values.Set("desired_state", "stopped")
			values.Set("www_redirect", parent.WwwRedirect)
			values.Set("force_https", parent.ForceHTTPS)
			values.Set("permanent_redirect", parent.PermanentRedirect)
			preview, err = models.Create[models.NodeWorkload](u.Ctx, values)
			if err != nil {
				return err
			}
			if _, err := u.Tx.ExecContext(u.Ctx, "INSERT INTO node_workload_nodes (node_workload_id, node_id, instance, created_at, updated_at) VALUES ($1, $2, 1, $3, $3)",
				preview.ID, node.ID, u.Now()); err != nil {
				return err
			}
			if _, err := workload.EnsureDNSName(u.Ctx, cluster.ID, preview); err != nil {
				return err
			}
		} else {
			preview = current
			rec, err := models.Record(u.Ctx, preview)
			if err != nil {
				return err
			}
			if err := rec.Fill(values); err != nil {
				return err
			}
			dirty := rec.Dirty()
			proxyChanged = slices.ContainsFunc(dirty, func(column string) bool {
				return slices.Contains(proxyOptionColumns, column)
			}) && HasIngressRoutes(preview)
			if err := u.Save(rec); err != nil {
				return err
			}
		}
		if err := createMissingVolumes(u, parent, preview); err != nil {
			return err
		}
		if err := writeVariables(u, parent, preview, o.FromFork); err != nil {
			return err
		}
		return models.Refresh(u.Ctx, preview)
	})
	if err != nil {
		return nil, err
	}

	var domainError *string
	if created {
		domainError, err = applyDomains(ctx, s, parent, preview, cluster, o.Requester)
		if err != nil {
			return nil, err
		}
	}
	if forkChanged || proxyChanged {
		if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			_, err := nodenetwork.Queue(u, cluster.ID)
			return err
		}); err != nil {
			return nil, err
		}
	}
	build, isNew, err := nodebuild.StartPreview(ctx, s, preview.ID, text(o.CommitSHA), o.Actor, o.Requester)
	if err != nil {
		return nil, err
	}
	if isNew && preview.GitHubAppID != nil && preview.PullRequestID != nil {
		if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			u.Dispatch(handoff.Job{Class: `App\Jobs\UpdateNodePreviewCommentJob`, Queue: "high", Args: handoff.Args{
				"previewId": preview.ID, "buildId": build.ID,
			}})
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return &Deployed{Preview: preview, Build: build, BuildCreated: isNew, DomainError: domainError}, nil
}

func isAdminOfTeam(ctx context.Context, user, team int64) (bool, error) {
	rows, err := models.Select[string](ctx, "SELECT role FROM team_user WHERE user_id=$1 AND team_id=$2 AND role IN ('owner','admin')", user, team)
	return len(rows) > 0, err
}

func authorize(ctx context.Context, actor clusternode.Actor, level string, workloadID int64) error {
	if actor == nil {
		return denied("This action is unauthorized.")
	}
	allowed, err := clusternode.AllowsWorkload(ctx, actor, level, workloadID)
	if err != nil {
		return err
	}
	if !allowed {
		return denied("This action is unauthorized.")
	}
	return nil
}

func ensureDeployable(parent *models.NodeWorkload, number int64, commitSHA *string, ref string, fromFork bool) error {
	invalidRef := strings.TrimSpace(ref) == "" || strings.Contains(ref, "..") || strings.ContainsAny(ref, " \t\r\n\x00\x01\x02\x03\x04\x05\x06\x07\x08\x0b\x0c\x0e\x0f\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f~^:?*[\\")
	switch {
	case !CanHavePreviews(parent):
		return refusal("Only a Git application can have previews.")
	case parent.DesiredState == "removed":
		return refusal("The application is being deleted.")
	case !parent.PreviewDeploymentsEnabled:
		return refusal("Preview deployments are off for this application.")
	case fromFork && !parent.ForkPreviewDeploymentsEnabled:
		return refusal("Preview deployments of pull requests from forks are off for this application.")
	case number < 1:
		return refusal("The pull request number must be 1 or more.")
	case invalidRef:
		return refusal("The ref of the pull request is not valid.")
	case commitSHA != nil && !fullCommit.MatchString(*commitSHA):
		return refusal("The commit must be a full SHA.")
	}
	return nil
}

var fullCommit = regexp.MustCompile(`\A([0-9a-f]{40}|[0-9a-f]{64})\z`)

func firstNode(ctx context.Context, s *apiwrite.Service, workloadID int64) (*models.Node, error) {
	nodes, err := models.Select[models.Node](s.Context(ctx), `SELECT n.* FROM nodes n JOIN node_workload_nodes p ON p.node_id=n.id
 WHERE p.node_workload_id=$1 ORDER BY n.id LIMIT 1`, workloadID)
	if err != nil || len(nodes) == 0 {
		return nil, err
	}
	return nodes[0], nil
}

func copyValues(u *apiwrite.Unit, parent *models.NodeWorkload) (*apiwrite.Map, error) {
	rec, err := models.Record(u.Ctx, parent)
	if err != nil {
		return nil, err
	}
	values := apiwrite.M()
	for _, column := range copiedColumns {
		values.Set(column, rec.Get(column))
	}
	return values, nil
}

func createMissingVolumes(u *apiwrite.Unit, parent, preview *models.NodeWorkload) error {
	current, err := models.List[models.NodeVolume](u.Ctx, "id", "node_workload_id=$1 AND detached_at IS NULL", preview.ID)
	if err != nil {
		return err
	}
	paths := make([]string, len(current))
	for i, volume := range current {
		paths[i] = text(volume.MountPath)
	}
	volumes, err := models.List[models.NodeVolume](u.Ctx, "id", "node_workload_id=$1 AND detached_at IS NULL", parent.ID)
	if err != nil {
		return err
	}
	for _, volume := range volumes {
		path := text(volume.MountPath)
		if slices.Contains(paths, path) {
			continue
		}
		if _, err := workload.CreateVolume(u, preview.ID, volume.Name, path); err != nil {
			return err
		}
		paths = append(paths, path)
	}
	return nil
}

func writeVariables(u *apiwrite.Unit, parent, preview *models.NodeWorkload, fromFork bool) error {
	resolved, err := resolvedPreviewVariables(u.Ctx, parent, fromFork)
	if err != nil {
		return err
	}
	existing, err := models.List[models.EnvironmentVariable](u.Ctx, "id",
		"resourceable_type=$1 AND resourceable_id=$2 AND is_preview=$3", workloadClass, preview.ID, false)
	if err != nil {
		return err
	}
	for _, variable := range existing {
		if _, kept := resolved[variable.Key]; kept {
			continue
		}
		rec, err := models.Record(u.Ctx, variable)
		if err != nil {
			return err
		}
		if err := u.DeleteWithoutAudit(rec); err != nil {
			return err
		}
	}
	byKey := map[string]*models.EnvironmentVariable{}
	for _, variable := range existing {
		byKey[variable.Key] = variable
	}
	for _, key := range slices.Sorted(maps.Keys(resolved)) {
		source := resolved[key]
		attributes := apiwrite.M("key", key)
		for _, column := range variableColumns {
			if column == "value" {
				value, err := envvars.Value(u, source)
				if err != nil {
					return err
				}
				if value == nil {
					attributes.Set("value", nil)
				} else {
					attributes.Set("value", *value)
				}
				continue
			}
			attributes.Set(column, variableColumn(source, column))
		}
		if current := byKey[key]; current != nil {
			rec, err := models.Record(u.Ctx, current)
			if err != nil {
				return err
			}
			if err := rec.Fill(attributes); err != nil {
				return err
			}
			if len(rec.Dirty()) > 0 {
				if err := u.SaveWithoutAudit(rec); err != nil {
					return err
				}
			}
			continue
		}
		rec := u.New("environment_variable")
		attributes.Set("resourceable_type", workloadClass)
		attributes.Set("resourceable_id", preview.ID)
		attributes.Set("is_preview", false)
		if err := rec.Fill(attributes); err != nil {
			return err
		}
		if err := u.SaveWithoutAudit(rec); err != nil {
			return err
		}
	}
	return nil
}

func variableColumn(variable *models.EnvironmentVariable, column string) any {
	switch column {
	case "comment":
		if variable.Comment == nil {
			return nil
		}
		return *variable.Comment
	case "order":
		if variable.Order == nil {
			return nil
		}
		return *variable.Order
	case "is_multiline":
		return variable.IsMultiline
	case "is_literal":
		return variable.IsLiteral
	case "is_runtime":
		return variable.IsRuntime
	case "is_buildtime":
		return variable.IsBuildtime
	case "is_shown_once":
		return variable.IsShownOnce
	case "is_required":
		return variable.IsRequired
	case "is_file_secret":
		return variable.IsFileSecret
	case "secret_file_uid":
		if variable.SecretFileUID == nil {
			return nil
		}
		return *variable.SecretFileUID
	case "secret_file_gid":
		if variable.SecretFileGID == nil {
			return nil
		}
		return *variable.SecretFileGID
	case "secret_file_mode":
		if variable.SecretFileMode == nil {
			return nil
		}
		return *variable.SecretFileMode
	case "uses_legacy_escaping":
		return variable.UsesLegacyEscaping
	case "preserve_compose_null":
		return variable.PreserveComposeNull
	}
	return nil
}

func resolvedPreviewVariables(ctx context.Context, parent *models.NodeWorkload, fromFork bool) (map[string]*models.EnvironmentVariable, error) {
	previewRows, err := models.List[models.EnvironmentVariable](ctx, "id",
		"resourceable_type=$1 AND resourceable_id=$2 AND is_preview=$3", workloadClass, parent.ID, true)
	if err != nil {
		return nil, err
	}
	resolved := map[string]*models.EnvironmentVariable{}
	if !fromFork && parent.PreviewUsesProductionValues {
		production, err := models.List[models.EnvironmentVariable](ctx, "id",
			"resourceable_type=$1 AND resourceable_id=$2 AND is_preview=$3", workloadClass, parent.ID, false)
		if err != nil {
			return nil, err
		}
		for _, variable := range production {
			resolved[variable.Key] = variable
		}
	}
	for _, variable := range previewRows {
		resolved[variable.Key] = variable
	}
	return resolved, nil
}

func previewActor(ctx context.Context, team int64, requester *int64) error {
	if requester != nil {
		if admin, err := isAdminOfTeam(ctx, *requester, team); err != nil {
			return err
		} else if admin {
			return nil
		}
	}
	rows, err := models.Select[int64](ctx, `SELECT u.id FROM users u JOIN team_user tu ON tu.user_id=u.id
 WHERE tu.team_id=$1 AND tu.role IN ('owner','admin') ORDER BY CASE WHEN tu.role='owner' THEN 0 ELSE 1 END, u.id LIMIT 1`, team)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return refusal("The team has no owner or admin to set the domains of the preview.")
	}
	return nil
}

func applyDomains(ctx context.Context, s *apiwrite.Service, parent, preview *models.NodeWorkload, cluster *models.NodeCluster, requester *int64) (*string, error) {
	var routes []nodenetwork.Route
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		routes, err = PreviewRoutes(u.Ctx, parent, *preview.PullRequestID, cluster)
		return err
	}); err != nil {
		return nil, err
	}
	if len(routes) == 0 {
		message := "The preview has no domain: the application has no domain and the cluster has no ingress server for a generated domain."
		return &message, nil
	}
	var domainError *string
	err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		if err := previewActor(u.Ctx, preview.TeamID, requester); err != nil {
			return err
		}
		list := make([]workload.Domain, len(routes))
		for i, route := range routes {
			list[i] = workload.Domain{Scheme: route.Scheme, Host: route.Host, Port: strconv.FormatInt(route.Port, 10), Path: route.Path, NoIndex: route.NoIndex}
		}
		err := workload.SaveIngress(u, preview.ID, workload.SettingsChange{
			Domains: func([]workload.Domain) []workload.Domain { return list },
			Sees: func(place domains.Place) (bool, error) {
				return place.Team == preview.TeamID, nil
			},
		})
		var invalid *workload.Invalid
		if errors.As(err, &invalid) {
			message := "The preview has no domain: " + invalid.Errors.First()
			domainError = &message
			return nil
		}
		if err != nil {
			return err
		}
		return models.Refresh(u.Ctx, preview)
	})
	return domainError, err
}

// Remove is RemoveNodePreview::handle(). A nil actor is a webhook or a job.
func Remove(ctx context.Context, s *apiwrite.Service, preview *models.NodeWorkload, actor clusternode.Actor, requester *int64) error {
	if !IsPreview(preview) {
		return refusal("Only a preview can be removed this way.")
	}
	if requester != nil || actor != nil {
		if err := authorize(s.Context(ctx), actor, clusternode.Delete, preview.ID); err != nil {
			return err
		}
	}
	return s.InTx(ctx, func(u *apiwrite.Unit) error {
		if _, err := models.Lock[models.NodeWorkload](u.Ctx, preview.ID); err != nil {
			return err
		}
		if err := nodebuild.CancelAll(u, preview.ID, "Cancelled because the preview is removed."); err != nil {
			return err
		}
		if preview.GitHubAppID != nil && preview.PullRequestCommentID != nil {
			u.Dispatch(handoff.Job{Class: `App\Jobs\DeleteNodePreviewCommentJob`, Queue: "high", Args: handoff.Args{
				"githubAppId": *preview.GitHubAppID, "repository": gitsource.Slug(text(preview.GitRepository)), "commentId": *preview.PullRequestCommentID,
			}})
		}
		u.Dispatch(handoff.Job{Class: `App\Jobs\DeleteNodeWorkloadJob`, Queue: "high", Args: handoff.Args{
			"workloadId": preview.ID, "requestedById": requester, "deleteFromCoolifyOnly": false, "deleteVolumes": true,
		}})
		return nil
	})
}

// Redeploy is ClusterPreviews::redeploy().
func Redeploy(ctx context.Context, s *apiwrite.Service, parent, preview *models.NodeWorkload, actor clusternode.Actor, requester int64) (string, error) {
	number := int64(0)
	if preview.PullRequestID != nil {
		number = *preview.PullRequestID
	}
	ref := text(preview.PullRequestRef)
	if ref == "" {
		var err error
		if ref, err = ManualRef(parent, number); err != nil {
			return "", err
		}
	}
	result, err := Deploy(ctx, s, parent, DeployOptions{
		PullRequestID: number, CommitSHA: nil, Ref: ref, URL: preview.PullRequestURL,
		FromFork: preview.PullRequestFromFork, Actor: actor, Requester: &requester,
	})
	if err != nil {
		return "", err
	}
	return buildMessage(result.BuildCreated, number), nil
}

func buildMessage(created bool, number int64) string {
	if created {
		return fmt.Sprintf("Preview build of pull request #%d queued.", number)
	}
	return fmt.Sprintf("A build of pull request #%d is already running.", number)
}

// DeployManual is ClusterPreviews::deploy().
func DeployManual(ctx context.Context, s *apiwrite.Service, parent *models.NodeWorkload, number int64, url *string, actor clusternode.Actor, requester int64) (string, *string, error) {
	ref, err := ManualRef(parent, number)
	if err != nil {
		return "", nil, err
	}
	result, err := Deploy(ctx, s, parent, DeployOptions{
		PullRequestID: number, CommitSHA: nil, Ref: ref, URL: url, Actor: actor, Requester: &requester,
	})
	if err != nil {
		return "", nil, err
	}
	return buildMessage(result.BuildCreated, number), result.DomainError, nil
}

// QueueLifecycle is ClusterPreviews::queueLifecycle(). action is "stop" or
// "start".
func QueueLifecycle(ctx context.Context, s *apiwrite.Service, preview *models.NodeWorkload, action string, requester int64) (string, error) {
	exists, err := hasRevision(ctx, s, preview.ID)
	if err != nil {
		return "", err
	}
	if !exists {
		return "", refusal("The preview has no deployment yet. Redeploy it first.")
	}
	var changed *workload.Changed
	switch action {
	case "stop":
		changed, err = workload.Stop(ctx, s, preview.ID, &requester)
	case "start":
		changed, err = workload.Start(ctx, s, preview.ID, &requester)
	default:
		err = refusal("The action %s is not supported.", action)
	}
	if err != nil {
		return "", err
	}
	if changed != nil && len(changed.Failures) > 0 {
		return "", refusal("%s", changed.Failures[0])
	}
	if action == "start" {
		return "Starting the preview.", nil
	}
	return "Stopping the preview.", nil
}

func hasRevision(ctx context.Context, s *apiwrite.Service, workloadID int64) (bool, error) {
	return models.Exists[models.NodeWorkloadRevision](s.Context(ctx), "node_workload_id=$1", workloadID)
}

// SaveDomains is ClusterPreviews::saveDomains().
func SaveDomains(u *apiwrite.Unit, parent, preview *models.NodeWorkload, domainsText string, sees func(domains.Place) (bool, error)) (string, error) {
	current := nodenetwork.Routes(preview)
	fallbackPort := healthCheckPort(parent)
	if len(current) > 0 && current[0].Port > 0 {
		fallbackPort = current[0].Port
	}
	list := []workload.Domain{}
	index := 0
	for _, raw := range strings.Split(domainsText, ",") {
		url := strings.TrimSpace(raw)
		if url == "" || url == "0" {
			continue
		}
		if !strings.Contains(url, "://") {
			url = "https://" + url
		}
		parts := compose.SplitDomain(url)
		port := fallbackPort
		if index < len(current) && current[index].Port > 0 {
			port = current[index].Port
		}
		if parts.Port != "" {
			if parsed, err := strconv.ParseInt(parts.Port, 10, 64); err == nil {
				port = parsed
			}
		}
		noindex := false
		if index < len(current) {
			noindex = current[index].NoIndex
		}
		list = append(list, workload.Domain{Scheme: parts.Scheme, Host: parts.Host, Port: strconv.FormatInt(port, 10), Path: parts.Path, NoIndex: noindex})
		index++
	}
	err := workload.SaveIngress(u, preview.ID, workload.SettingsChange{
		Domains: func([]workload.Domain) []workload.Domain { return list },
		Sees:    sees,
	})
	if err != nil {
		return "", err
	}
	if err := models.Refresh(u.Ctx, preview); err != nil {
		return "", err
	}
	return strings.Join(DomainURLs(preview), ","), nil
}

// Card is one preview of ClusterPreviews::cards().
type Card struct {
	Preview          *models.NodeWorkload
	UUID             string
	Number           int64
	URL              *string
	FromFork         bool
	Removing         bool
	State            string
	Status           string
	StatusType       string
	ContainerPresent bool
	Domains          string
	FirstDomain      *string
	LatestBuildUUID  *string
}

// Cards is ClusterPreviews::cards().
func Cards(u *apiwrite.Unit, parent *models.NodeWorkload) ([]Card, error) {
	previews, err := models.List[models.NodeWorkload](u.Ctx, "pull_request_id", "preview_of_id=$1", parent.ID)
	if err != nil {
		return nil, err
	}
	statuses, err := workload.Statuses(u, previews...)
	if err != nil {
		return nil, err
	}
	out := make([]Card, 0, len(previews))
	for _, preview := range previews {
		number := int64(0)
		if preview.PullRequestID != nil {
			number = *preview.PullRequestID
		}
		state, _, _ := strings.Cut(statuses[preview.ID], ":")
		present, err := models.Exists[models.NodeContainer](u.Ctx, "node_workload_id=$1 AND is_managed", preview.ID)
		if err != nil {
			return nil, err
		}
		urls := DomainURLs(preview)
		var firstDomain *string
		if len(urls) > 0 {
			firstDomain = &urls[0]
		}
		var latestBuild *string
		if build, err := models.First[models.NodeBuild](u.Ctx, "id DESC", "node_workload_id=$1", preview.ID); err != nil {
			return nil, err
		} else if build != nil {
			latestBuild = &build.UUID
		}
		removing := preview.DesiredState == "removed"
		card := Card{
			Preview: preview, UUID: preview.UUID, Number: number, URL: preview.PullRequestURL, FromFork: preview.PullRequestFromFork,
			Removing: removing, State: state, Status: apiwrite.Headline(state), StatusType: stateBadge(state), ContainerPresent: present,
			Domains: strings.Join(urls, ","), FirstDomain: firstDomain, LatestBuildUUID: latestBuild,
		}
		if removing {
			card.Status, card.StatusType = "Deleting", "warning"
		}
		out = append(out, card)
	}
	return out, nil
}

func stateBadge(state string) string {
	switch state {
	case "running":
		return "success"
	case "restarting", "stopped", "outdated", "missing", "stale":
		return "warning"
	case "server offline":
		return "error"
	}
	return "neutral"
}
