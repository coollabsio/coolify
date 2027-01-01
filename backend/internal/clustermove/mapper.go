package clustermove

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/backupschedules"
	"app/internal/clusternode"
	"app/internal/envvars"
	"app/internal/nodebuild"
	"app/internal/nodeengine"
	"app/internal/workload"
	"app/models"
)

const nodeWorkloadClass = `App\Models\NodeWorkload`

// databaseEngines maps a v4 database kind to its cluster engine type.
func databaseEngine(kind string) *nodeengine.Engine {
	switch kind {
	case "standalone_postgresql":
		return nodeengine.Find("postgresql")
	case "standalone_mysql":
		return nodeengine.Find("mysql")
	case "standalone_mariadb":
		return nodeengine.Find("mariadb")
	case "standalone_mongodb":
		return nodeengine.Find("mongodb")
	case "standalone_redis":
		return nodeengine.Find("redis")
	case "standalone_keydb":
		return nodeengine.Find("keydb")
	case "standalone_dragonfly":
		return nodeengine.Find("dragonfly")
	case "standalone_clickhouse":
		return nodeengine.Find("clickhouse")
	}
	return nil
}

var invalidVolumeChars = regexp.MustCompile(`[^\pL\pN ._-]+`)

// clusterVolumeName is ClusterMoveMapper::volumeName().
func clusterVolumeName(name string) string {
	name = strings.Trim(invalidVolumeChars.ReplaceAllString(name, "-"), " -")
	runes := []rune(name)
	if len(runes) == 0 {
		return "data"
	}
	if len(runes) > 255 {
		name = string(runes[:255])
	}
	return name
}

// placementNodeID gives the Node where the workload was placed.
func placementNodeID(u *apiwrite.Unit, workloadID int64) (int64, error) {
	var node int64
	err := u.Tx.QueryRowContext(u.Ctx, "SELECT node_id FROM node_workload_nodes WHERE node_workload_id=$1 ORDER BY node_id, instance LIMIT 1", workloadID).Scan(&node)
	return node, err
}

// ensureV4Volumes creates the cluster volumes for the persistent storages and directory mounts of the v4
// resource, on the Node where the cluster resource runs. reuse keeps the volume that the database already
// has at the same mount path, so its data volume is the copied one.
func ensureV4Volumes(u *apiwrite.Unit, source *apiwrite.Record, w *models.NodeWorkload, reuse bool) error {
	sources, err := dataSources(u, source)
	if err != nil {
		return err
	}
	if len(sources) == 0 {
		return nil
	}
	nodeID, err := placementNodeID(u, w.ID)
	if err != nil {
		return err
	}
	existing, err := models.List[models.NodeVolume](u.Ctx, "id", "node_workload_id=$1", w.ID)
	if err != nil {
		return err
	}
	byPath := map[string]*models.NodeVolume{}
	wantedPaths := map[string]bool{}
	for _, item := range sources {
		if normalized, ok := workload.NormalizeMountPath(item.MountPath); ok {
			wantedPaths[normalized] = true
		}
	}
	for _, volume := range existing {
		if volume.MountPath == nil {
			continue
		}
		if normalized, ok := workload.NormalizeMountPath(*volume.MountPath); ok {
			if reuse && !wantedPaths[normalized] {
				// The default volume of the new database is not where the v4 data lives.
				if err := models.Delete(u.Ctx, volume); err != nil {
					return err
				}
				continue
			}
			byPath[normalized] = volume
		}
	}
	for _, item := range sources {
		normalized, ok := workload.NormalizeMountPath(item.MountPath)
		if !ok {
			continue
		}
		name := clusterVolumeName(item.Name)
		if found := byPath[normalized]; found != nil {
			values := apiwrite.M("node_id", nodeID)
			if reuse {
				values.Set("name", name)
			}
			if err := models.Update(u.Ctx, found, values); err != nil {
				return err
			}
			continue
		}
		volume, err := workload.CreateVolume(u, w.ID, name, normalized)
		if err != nil {
			return err
		}
		if err := models.Update(u.Ctx, volume, apiwrite.M("node_id", nodeID)); err != nil {
			return err
		}
		byPath[normalized] = volume
	}
	return nil
}

// uniqueWorkloadName adds -2, -3, ... while another cluster application or v4 application in the
// environment uses the name.
func uniqueWorkloadName(u *apiwrite.Unit, environment int64, name string) (string, error) {
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) < 3 {
		name += "-app"
	}
	if utf8.RuneCountInString(name) > 255 {
		name = string([]rune(name)[:255])
	}
	candidate := name
	for i := 2; ; i++ {
		condition := "environment_id=$1 AND lower(name)=lower($2)"
		used, err := models.Exists[models.NodeWorkload](u.Ctx, condition, environment, candidate)
		if err != nil {
			return "", err
		}
		if !used {
			used, err = models.Exists[models.Application](u.Ctx, condition+" AND deleted_at IS NULL", environment, candidate)
			if err != nil {
				return "", err
			}
		}
		if !used {
			return candidate, nil
		}
		candidate = fmt.Sprintf("%s-%d", name, i)
	}
}

// qualifiedV4Image is the image of a v4 Docker image application or database.
func qualifiedV4Image(source *apiwrite.Record) (string, error) {
	image := ""
	if source.Model.Type == "application" {
		name := strings.TrimSpace(source.Text("docker_registry_image_name"))
		tag := strings.TrimSpace(source.Text("docker_registry_image_tag"))
		if tag == "" {
			tag = "latest"
		}
		if strings.HasPrefix(tag, "sha256:") {
			image = name + "@" + tag
		} else {
			image = name + ":" + tag
		}
	} else {
		image = strings.TrimSpace(source.Text("image"))
	}
	return workload.QualifiedImage(image)
}

// v4GitSource resolves the repository URL and the cluster source of a v4 application.
func v4GitSource(u *apiwrite.Unit, source *apiwrite.Record) (string, nodebuild.Source, error) {
	repository := strings.TrimSpace(source.Text("git_repository"))
	result := nodebuild.Source{}
	if source.Raw("private_key_id") != nil {
		id := apiwrite.Int(source.Raw("private_key_id"))
		result.PrivateKey = &id
		return repository, result, nil
	}
	sourceType := source.Text("source_type")
	sourceID := source.Raw("source_id")
	base := "https://github.com"
	isPublic := false
	switch sourceType {
	case `App\Models\GithubApp`:
		if sourceID != nil {
			app, err := models.First[models.GithubApp](u.Ctx, "", "id=$1", sourceID)
			if err != nil {
				return "", result, err
			}
			if app != nil {
				isPublic = app.IsPublic
				if strings.TrimSpace(app.HTMLURL) != "" {
					base = strings.TrimRight(app.HTMLURL, "/")
				}
				if !app.IsPublic {
					id := app.ID
					result.GithubApp = &id
				}
			}
		}
	case `App\Models\GitlabApp`:
		if sourceID != nil {
			app, err := models.First[models.GitlabApp](u.Ctx, "", "id=$1", sourceID)
			if err != nil {
				return "", result, err
			}
			if app != nil {
				isPublic = app.IsPublic
				if strings.TrimSpace(app.HTMLURL) != "" {
					base = strings.TrimRight(app.HTMLURL, "/")
				}
				if !app.IsPublic {
					id := app.ID
					result.GitlabApp = &id
				}
			}
		}
	case `App\Models\GiteaApp`:
		if sourceID != nil {
			app, err := models.First[models.GiteaApp](u.Ctx, "", "id=$1", sourceID)
			if err != nil {
				return "", result, err
			}
			if app != nil {
				isPublic = app.IsPublic
				if strings.TrimSpace(app.HTMLURL) != "" {
					base = strings.TrimRight(app.HTMLURL, "/")
				}
				if !app.IsPublic {
					id := app.ID
					result.GiteaApp = &id
				}
			}
		}
	}
	if !isPublic && !regexp.MustCompile(`^[a-z]+://`).MatchString(repository) {
		repository = base + "/" + strings.TrimLeft(repository, "/")
	}
	return repository, result, nil
}

func isDockerfileInline(source *apiwrite.Record) bool {
	return strings.TrimSpace(source.Text("dockerfile")) != ""
}

// createApplication creates the stopped cluster application with the v4 settings.
func createApplication(ctx context.Context, s *apiwrite.Service, source *apiwrite.Record, environment *models.Environment, cluster *models.NodeCluster, targetNode *models.Node, actor clusternode.Actor) (*models.NodeWorkload, error) {
	var name string
	var isStatic bool
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		name, err = uniqueWorkloadName(u, environment.ID, source.Text("name"))
		if err != nil {
			return err
		}
		settings, err := firstRecord(u, "application_setting", "application_id=$1", source.ID())
		if err != nil {
			return err
		}
		isStatic = settings != nil && apiwrite.Bool(settings.Get("is_static"))
		return nil
	}); err != nil {
		return nil, err
	}
	var nodeID *int64
	if targetNode != nil {
		nodeID = &targetNode.ID
	}
	target := workload.Input{EnvironmentID: environment.ID, ClusterID: cluster.ID, NodeID: nodeID, Name: name, MayPlace: workload.MayPlace(actor)}
	buildPack := source.Text("build_pack")
	var created *models.NodeWorkload
	var err error
	switch {
	case buildPack == "dockerimage":
		image, err := qualifiedV4Image(source)
		if err != nil {
			return nil, err
		}
		target.Image = image
		created, err = workload.Create(ctx, s, clusternode.Link(), target)
		if err != nil {
			return nil, err
		}
	case isDockerfileInline(source):
		created, err = nodebuild.Create(ctx, s, clusternode.Link(), target, nodebuild.Input{SourceType: nodebuild.Inline, Dockerfile: source.Text("dockerfile")})
		if err != nil {
			return nil, err
		}
	default:
		var repository string
		var gitSource nodebuild.Source
		if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
			var err error
			repository, gitSource, err = v4GitSource(u, source)
			return err
		}); err != nil {
			return nil, err
		}
		sourceType := ""
		switch {
		case isStatic || buildPack == "static":
			sourceType = nodebuild.Static
		case buildPack == "dockerfile":
			sourceType = nodebuild.Dockerfile
		case buildPack == "railpack":
			sourceType = nodebuild.Railpack
		default:
			return nil, fmt.Errorf("The build pack %s cannot move to a cluster.", buildPack)
		}
		location := strings.TrimSpace(source.Text("dockerfile_location"))
		publish := strings.Trim(strings.TrimSpace(source.Text("publish_directory")), " /")
		if publish == "." {
			publish = ""
		}
		created, err = nodebuild.Create(ctx, s, clusternode.Link(), target, nodebuild.Input{
			SourceType: sourceType, Repository: repository, Branch: source.Text("git_branch"), Source: gitSource,
			BaseDirectory: strings.Trim(source.Text("base_directory"), " /"), DockerfilePath: strings.TrimLeft(location, "/"), PublishDirectory: publish,
		})
		if err != nil {
			return nil, err
		}
	}
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		settings, err := firstRecord(u, "application_setting", "application_id=$1", source.ID())
		if err != nil {
			return err
		}
		if buildPack != "dockerimage" {
			if buildPack == "dockerfile" || isDockerfileInline(source) {
				if targetBuild := strings.TrimSpace(source.Text("dockerfile_target_build")); targetBuild != "" {
					if err := models.Update(u.Ctx, created, apiwrite.M("build_target", targetBuild)); err != nil {
						return err
					}
				}
			}
			if sha := strings.TrimSpace(source.Text("git_commit_sha")); sha != "" && !strings.EqualFold(sha, "HEAD") && !isDockerfileInline(source) {
				if err := models.Update(u.Ctx, created, apiwrite.M("git_commit_sha", sha)); err != nil {
					return err
				}
			}
		}
		// Pin the volumes of the new resource to the selected server, so the copy writes where the first deploy reads.
		if err := ensureV4Volumes(u, source, created, false); err != nil {
			return err
		}
		values := apiwrite.M(
			"description", source.Get("description"),
			"redact_all_env_values_in_logs", boolDefault(firstSetting(settings, "redact_all_env_values_in_logs"), true),
			"include_coolify_default_variables", boolDefault(firstSetting(settings, "include_coolify_default_variables"), false),
		)
		if buildPack == "dockerimage" {
			values.Set("docker_registry_image_name", source.Get("docker_registry_image_name"))
			values.Set("docker_registry_image_tag", source.Get("docker_registry_image_tag"))
		}
		for _, field := range []string{"health_check_enabled", "health_check_type", "health_check_command", "health_check_method", "health_check_scheme",
			"health_check_host", "health_check_port", "health_check_path", "health_check_return_code", "health_check_response_text",
			"health_check_interval", "health_check_timeout", "health_check_retries", "health_check_start_period", "custom_healthcheck_found"} {
			if source.Has(field) && source.Get(field) != nil {
				values.Set(field, source.Get(field))
			}
		}
		for _, pair := range [][2]string{
			{"is_env_sorting_enabled", "is_env_sorting_enabled"}, {"is_force_https_enabled", "force_https"},
			{"is_permanent_redirect_enabled", "permanent_redirect"}, {"is_gzip_enabled", "is_gzip_enabled"},
			{"is_stripprefix_enabled", "is_stripprefix_enabled"}, {"is_preview_deployments_enabled", "preview_deployments_enabled"},
			{"use_production_values_in_previews", "preview_uses_production_values"}, {"is_auto_deploy_enabled", "is_auto_deploy_enabled"},
			{"is_auto_cancel_queued_deployments_enabled", "is_auto_cancel_queued_deployments_enabled"},
			{"is_auto_cancel_building_deployments_enabled", "is_auto_cancel_building_deployments_enabled"},
			{"is_git_submodules_enabled", "is_git_submodules_enabled"}, {"is_git_lfs_enabled", "is_git_lfs_enabled"},
			{"is_git_shallow_clone_enabled", "is_git_shallow_clone_enabled"},
		} {
			defaultValue := true
			switch pair[0] {
			case "is_env_sorting_enabled", "is_preview_deployments_enabled", "is_auto_cancel_building_deployments_enabled":
				defaultValue = false
			}
			values.Set(pair[1], boolDefault(firstSetting(settings, pair[0]), defaultValue))
		}
		redirect := source.Text("redirect")
		if redirect != "www" && redirect != "non-www" && redirect != "both" {
			redirect = "both"
		}
		values.Set("www_redirect", redirect)
		values.Set("watch_paths", source.Get("watch_paths"))
		template := strings.TrimSpace(source.Text("preview_url_template"))
		if template == "" {
			template = "{{pr_id}}.{{domain}}"
		}
		values.Set("preview_url_template", template)
		for _, field := range []string{"manual_webhook_secret_github", "manual_webhook_secret_gitlab", "manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea"} {
			if source.Has(field) && source.Get(field) != nil {
				values.Set(field, source.Get(field))
			}
		}
		sticky := stickySessionValues(source)
		for _, key := range sticky.Keys() {
			values.Set(key, sticky.Get(key))
		}
		maintenance := maintenanceValues(source)
		for _, key := range maintenance.Keys() {
			values.Set(key, maintenance.Get(key))
		}
		if err := models.Update(u.Ctx, created, values); err != nil {
			return err
		}
		// Runtime options and the start command live in the revision configuration.
		latest, config, err := workload.Revision(u, created.ID)
		if err != nil {
			return err
		}
		if latest != nil {
			if options, err := runtimeOptionsFromCustom(source.Text("custom_docker_run_options")); err != nil {
				return err
			} else if options != nil {
				config.Set("runtime_options", options)
			}
			if buildPack == "dockerimage" {
				if commandText := strings.TrimSpace(source.Text("start_command")); commandText != "" {
					command, err := workload.SplitCommand(commandText)
					if err != nil {
						return fmt.Errorf("Start command: %s", err.Error())
					}
					list := make([]any, len(command))
					for i, item := range command {
						list[i] = item
					}
					config.Set("command", list)
				}
			}
			image := ""
			if latest.Image != nil {
				image = *latest.Image
			}
			if err := workload.Revise(u, latest, image, config); err != nil {
				return err
			}
		}
		if buildPack == "dockerimage" {
			if err := saveV4Resources(u, source, created.ID); err != nil {
				return err
			}
		}
		if err := saveV4Files(u, source, created.ID); err != nil {
			return err
		}
		if err := copyVariables(u, source, created.ID); err != nil {
			return err
		}
		if err := copyScheduledTasks(u, source, map[string]*models.NodeWorkload{"": created}); err != nil {
			return err
		}
		if err := copyTags(u, source, created.ID, nodeWorkloadClass); err != nil {
			return err
		}
		if err := copyResourceGrants(u, source.UUID(), created.UUID, created.TeamID); err != nil {
			return err
		}

		return nil
	})
	return created, err
}

func firstSetting(settings *apiwrite.Record, field string) any {
	if settings == nil {
		return nil
	}
	return settings.Get(field)
}

func boolDefault(value any, fallback bool) bool {
	if value == nil {
		return fallback
	}
	return isTrue(value)
}

// createDatabase creates the stopped cluster database with the v4 image and credentials. With an error it also returns a database
// that it created already, which the caller deletes.
func createDatabase(ctx context.Context, s *apiwrite.Service, source *apiwrite.Record, environment *models.Environment, cluster *models.NodeCluster, targetNode *models.Node, actor clusternode.Actor) (*models.NodeWorkload, error) {
	engine := databaseEngine(source.Model.Type)
	if engine == nil {
		return nil, errors.New("This database type does not run on a cluster.")
	}
	var name string
	if err := s.InTx(ctx, func(u *apiwrite.Unit) error {
		var err error
		name, err = uniqueWorkloadName(u, environment.ID, source.Text("name"))
		return err
	}); err != nil {
		return nil, err
	}
	var nodeID *int64
	if targetNode != nil {
		nodeID = &targetNode.ID
	}
	input := workload.Input{EnvironmentID: environment.ID, ClusterID: cluster.ID, NodeID: nodeID, Name: name,
		Engine: engine, MayPlace: workload.MayPlace(actor)}
	if image := strings.TrimSpace(source.Text("image")); image != "" {
		input.Image = image
	}
	created, err := workload.Create(ctx, s, clusternode.Link(), input)
	if err != nil {
		return nil, err
	}
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		if err := ensureV4Volumes(u, source, created, true); err != nil {
			return err
		}
		values := apiwrite.M(
			"description", source.Get("description"),
			"redact_all_env_values_in_logs", boolDefault(source.Get("redact_all_env_values_in_logs"), true),
			"include_coolify_default_variables", boolDefault(source.Get("include_coolify_default_variables"), false),
		)
		for _, field := range []string{"health_check_interval", "health_check_timeout", "health_check_retries", "health_check_start_period"} {
			if source.Has(field) && source.Get(field) != nil {
				values.Set(field, source.Get(field))
			}
		}
		if err := models.Update(u.Ctx, created, values); err != nil {
			return err
		}
		// Credentials of the v4 database replace the generated ones, so the copied data works.
		owner, err := workload.Variables(u, created)
		if err != nil {
			return err
		}
		for _, credential := range engine.Credentials {
			value := credentialValue(source, credential.Key)
			if value == "" {
				continue
			}
			variable, err := owner.Find(credential.Key, false)
			if err != nil {
				return err
			}
			if variable == nil {
				if _, err := owner.Create(apiwrite.M("key", credential.Key, "value", value, "is_literal", true, "is_runtime", true,
					"is_buildtime", false, "is_preview", false, "is_file_secret", credential.File)); err != nil {
					return err
				}
				continue
			}
			if err := owner.Update(variable, apiwrite.M("value", value)); err != nil {
				return err
			}
		}
		if err := copyVariables(u, source, created.ID); err != nil {
			return err
		}
		if err := saveV4DatabaseConfig(u, source, created, engine); err != nil {
			return err
		}
		if err := saveV4Resources(u, source, created.ID); err != nil {
			return err
		}
		if err := copyBackupSchedules(u, source, created); err != nil {
			return err
		}
		if err := copyTags(u, source, created.ID, nodeWorkloadClass); err != nil {
			return err
		}
		if err := copyResourceGrants(u, source.UUID(), created.UUID, created.TeamID); err != nil {
			return err
		}

		return nil
	})
	return created, err
}

func credentialValue(source *apiwrite.Record, key string) string {
	var value any
	switch key {
	case "POSTGRES_USER":
		value = source.Get("postgres_user")
	case "POSTGRES_PASSWORD":
		value = source.Get("postgres_password")
	case "POSTGRES_DB":
		value = source.Get("postgres_db")
	case "MYSQL_ROOT_PASSWORD":
		value = source.Get("mysql_root_password")
	case "MYSQL_USER":
		value = source.Get("mysql_user")
	case "MYSQL_PASSWORD":
		value = source.Get("mysql_password")
	case "MYSQL_DATABASE":
		value = source.Get("mysql_database")
	case "MARIADB_ROOT_PASSWORD":
		value = source.Get("mariadb_root_password")
	case "MARIADB_USER":
		value = source.Get("mariadb_user")
	case "MARIADB_PASSWORD":
		value = source.Get("mariadb_password")
	case "MARIADB_DATABASE":
		value = source.Get("mariadb_database")
	case "MONGO_INITDB_ROOT_USERNAME":
		value = source.Get("mongo_initdb_root_username")
	case "MONGO_INITDB_ROOT_PASSWORD":
		value = source.Get("mongo_initdb_root_password")
	case "MONGO_INITDB_DATABASE":
		value = source.Get("mongo_initdb_database")
	case "REDIS_USERNAME":
		if source.Model.Type == "standalone_redis" {
			value = source.Get("redis_username")
		}
	case "REDIS_PASSWORD":
		switch source.Model.Type {
		case "standalone_redis":
			value = source.Get("redis_password")
		case "standalone_keydb":
			value = source.Get("keydb_password")
		case "standalone_dragonfly":
			value = source.Get("dragonfly_password")
		}
	case "CLICKHOUSE_USER":
		value = source.Get("clickhouse_admin_user")
	case "CLICKHOUSE_PASSWORD":
		value = source.Get("clickhouse_admin_password")
	case "CLICKHOUSE_DB":
		value = source.Get("clickhouse_db")
	}
	return strings.TrimSpace(apiwrite.String(value))
}

func saveV4DatabaseConfig(u *apiwrite.Unit, source *apiwrite.Record, created *models.NodeWorkload, engine *nodeengine.Engine) error {
	config := ""
	switch source.Model.Type {
	case "standalone_postgresql":
		config = source.Text("postgres_conf")
	case "standalone_mysql":
		config = source.Text("mysql_conf")
	case "standalone_mariadb":
		config = source.Text("mariadb_conf")
	case "standalone_mongodb":
		config = source.Text("mongo_conf")
	case "standalone_redis":
		config = source.Text("redis_conf")
	case "standalone_keydb":
		config = source.Text("keydb_conf")
	}
	if config != "" {
		if decoded, ok := decodeBase64(config); ok {
			config = decoded
		}
		if engine.ConfigPath != "" {
			if err := workload.SaveDatabaseConfig(u, created.ID, config); err != nil {
				return err
			}
		}
	}
	if source.Model.Type == "standalone_postgresql" {
		raw := source.Get("init_scripts")
		list, _ := raw.([]any)
		scripts := []workload.InitScript{}
		for _, item := range list {
			entry, _ := item.(*apiwrite.Map)
			if entry == nil {
				continue
			}
			filename := baseName(apiwrite.String(entry.Get("filename")))
			if filename == "" {
				continue
			}
			scripts = append(scripts, workload.InitScript{Filename: filename, Content: apiwrite.String(entry.Get("content"))})
		}
		if len(scripts) > 0 {
			if err := workload.ChangeInitScripts(u, created.ID, func([]workload.InitScript) ([]workload.InitScript, error) { return scripts, nil }); err != nil {
				return err
			}
		}
	}
	return nil
}

func decodeBase64(text string) (string, bool) {
	decoded, err := base64.StdEncoding.DecodeString(text)
	if err != nil || base64.StdEncoding.EncodeToString(decoded) != text || !utf8.Valid(decoded) {
		return "", false
	}
	return string(decoded), true
}

func v4Resources(source *apiwrite.Record) *apiwrite.Map {
	cpus := 0.0
	if value := strings.TrimSpace(apiwrite.String(source.Get("limits_cpus"))); value != "" {
		if parsed, err := strconv.ParseFloat(value, 64); err == nil && parsed > 0 {
			cpus = parsed
		}
	}
	memory := int64(0)
	if parsed, ok := parseBytes(apiwrite.String(source.Get("limits_memory"))); ok {
		memory = parsed
	}
	reservation := int64(0)
	if parsed, ok := parseBytes(apiwrite.String(source.Get("limits_memory_reservation"))); ok {
		reservation = parsed
	}
	values := apiwrite.M("cpu_reservation", nil)
	if cpus > 0 {
		values.Set("cpu_limit", cpus)
	} else {
		values.Set("cpu_limit", nil)
	}
	if memory > 0 {
		values.Set("memory_limit_bytes", memory)
	} else {
		values.Set("memory_limit_bytes", nil)
	}
	if reservation > 0 {
		values.Set("memory_reservation_bytes", reservation)
	} else {
		values.Set("memory_reservation_bytes", nil)
	}
	return values
}

func saveV4Resources(u *apiwrite.Unit, source *apiwrite.Record, workloadID int64) error {
	return workload.SaveResources(u, workloadID, v4Resources(source))
}

func saveV4Files(u *apiwrite.Unit, source *apiwrite.Record, workloadID int64) error {
	files, err := models.List[models.LocalFileVolume](u.Ctx, "id", "resource_type=$1 AND resource_id=$2 AND NOT is_directory AND NOT is_host_file", source.Model.Class, source.ID())
	if err != nil {
		return err
	}
	var mounts []*apiwrite.Map
	for _, file := range files {
		if file.MountPath == nil || *file.MountPath == "" {
			continue
		}
		content := file.ContentText(u.Crypt)
		contentText := ""
		if content != nil {
			contentText = *content
		}
		mode := ""
		if file.Chmod != nil {
			mode = strings.TrimSpace(*file.Chmod)
			if mode != "" && len(mode) == 3 {
				mode = "0" + mode
			}
		}
		mounts = append(mounts, apiwrite.M("path", *file.MountPath, "content", contentText, "mode", mode))
	}
	if len(mounts) == 0 {
		return nil
	}
	return workload.SaveFileMounts(u, workloadID, mounts)
}

// copyVariables copies the v4 environment variables, also the preview values of an application.
func copyVariables(u *apiwrite.Unit, source *apiwrite.Record, workloadID int64) error {
	existing := map[string]bool{}
	rows, err := u.Tx.QueryContext(u.Ctx, "SELECT key FROM environment_variables WHERE resourceable_type=$1 AND resourceable_id=$2 AND NOT is_preview",
		nodeWorkloadClass, workloadID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			rows.Close()
			return err
		}
		existing[key] = true
	}
	rows.Close()
	list, err := u.List("environment_variable", "id", "resourceable_type=$1 AND resourceable_id=$2", source.Model.Class, source.ID())
	if err != nil {
		return err
	}
	for _, variable := range list {
		preview := apiwrite.Bool(variable.Get("is_preview"))
		if !preview && existing[variable.Text("key")] {
			continue
		}
		copy := u.Replicate(variable, "uuid", "resourceable_type", "resourceable_id")
		if err := copy.Set("resourceable_type", nodeWorkloadClass); err != nil {
			return err
		}
		if err := copy.Set("resourceable_id", workloadID); err != nil {
			return err
		}
		if err := u.SaveQuietly(copy); err != nil {
			return err
		}
		if !preview {
			existing[variable.Text("key")] = true
		}
	}
	return nil
}

// copyScheduledTasks copies the scheduled tasks of a v4 application or service. For a stack, a task
// runs on the workload of its container, or on the first workload.
func copyScheduledTasks(u *apiwrite.Unit, source *apiwrite.Record, workloads map[string]*models.NodeWorkload) error {
	kind := source.Model.Type
	if kind != "application" && kind != "service" {
		return nil
	}
	condition := "application_id=$1"
	if kind == "service" {
		condition = "service_id=$1"
	}
	list, err := models.List[models.ScheduledTask](u.Ctx, "id", condition, source.ID())
	if err != nil {
		return err
	}
	for _, task := range list {
		var target *models.NodeWorkload
		name := ""
		if task.Container != nil {
			name = *task.Container
		}
		if kind == "application" {
			target = workloads[""]
			if target == nil {
				target = workloads[name]
			}
		} else {
			target = workloads[name]
			if target == nil {
				target = workloads[""]
			}
		}
		if target == nil {
			for _, present := range workloads {
				if target == nil || present.ID < target.ID {
					target = present
				}
			}
		}
		if target == nil {
			continue
		}
		values := apiwrite.M(
			"name", task.Name, "command", task.Command, "frequency", task.Frequency, "timeout", task.Timeout,
			"enabled", task.Enabled, "use_shell", task.UseShell,
			"node_workload_id", target.ID, "team_id", target.TeamID,
		)
		if _, err := models.Create[models.ScheduledTask](u.Ctx, values); err != nil {
			return err
		}
	}
	return nil
}

func copyTags(u *apiwrite.Unit, source *apiwrite.Record, newID int64, newClass string) error {
	_, err := u.Tx.ExecContext(u.Ctx, `INSERT INTO taggables(tag_id,taggable_id,taggable_type)
SELECT g.tag_id,CAST($2 AS bigint),CAST($3 AS varchar) FROM taggables g WHERE g.taggable_type=$1 AND g.taggable_id=$4
AND NOT EXISTS (SELECT 1 FROM taggables x WHERE x.tag_id=g.tag_id AND x.taggable_id=CAST($2 AS bigint) AND x.taggable_type=CAST($3 AS varchar))`,
		source.Model.Class, newID, newClass, source.ID())
	return err
}

func copyBackupSchedules(u *apiwrite.Unit, source *apiwrite.Record, created *models.NodeWorkload) error {
	backups, err := u.List("scheduled_database_backup", "id", "database_type=$1 AND database_id=$2", source.Model.Class, source.ID())
	if err != nil {
		return err
	}
	for _, backup := range backups {
		if !apiwrite.Bool(backup.Get("save_s3")) || backup.Raw("s3_storage_id") == nil {
			continue
		}
		storage, err := models.FirstOwned[models.S3Storage](u.Ctx, created.TeamID, "", "id=$2", backup.Raw("s3_storage_id"))
		if err != nil || storage == nil || !storage.IsUsable {
			continue
		}
		databasesToBackup := strings.TrimSpace(backup.Text("databases_to_backup"))
		if databasesToBackup == "" {
			if engine := workload.Engine(created); engine != nil && engine.DatabaseKey != "" {
				owner, err := workload.Variables(u, created)
				if err != nil {
					return err
				}
				if variable, err := owner.Find(engine.DatabaseKey, false); err != nil {
					return err
				} else if variable != nil {
					if value, err := owner.RealValue(variable, envvars.Everything); err != nil {
						return err
					} else if value != nil {
						databasesToBackup = strings.TrimSpace(*value)
					}
				}
			}
		}
		var databases any
		if databasesToBackup != "" {
			databases = databasesToBackup
		}
		timeout := apiwrite.Int(backup.Get("timeout"))
		if timeout <= 0 {
			timeout = 3600
		}
		copied, err := models.Create[models.ScheduledDatabaseBackup](u.Ctx, apiwrite.M(
			"team_id", created.TeamID, "database_type", nodeWorkloadClass, "database_id", created.ID,
			"frequency", backup.Text("frequency"), "enabled", apiwrite.Bool(backup.Get("enabled")),
			"save_s3", true, "disable_local_backup", true, "s3_storage_id", storage.ID,
			"databases_to_backup", databases, "dump_all", apiwrite.Bool(backup.Get("dump_all")),
			"database_backup_retention_amount_locally", int64(0), "database_backup_retention_days_locally", int64(0),
			"database_backup_retention_max_storage_locally", float64(0),
			"database_backup_retention_amount_s3", apiwrite.Int(backup.Get("database_backup_retention_amount_s3")),
			"database_backup_retention_days_s3", apiwrite.Int(backup.Get("database_backup_retention_days_s3")),
			"database_backup_retention_max_storage_s3", apiwrite.Float(backup.Get("database_backup_retention_max_storage_s3")),
			"timeout", timeout, "missing_backup_notification_days", apiwrite.Int(backup.Get("missing_backup_notification_days")),
		))
		if err != nil {
			return err
		}
		dest := backupschedules.Destinations{Kind: "scheduled_database_backup", ID: copied.ID, Primary: &storage.ID}
		if err := dest.Replace(u, []int64{}, []int64{storage.ID}); err != nil {
			return err
		}
	}
	return nil
}
