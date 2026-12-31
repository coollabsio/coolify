package workload

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/config"
	"app/internal/envvars"
	"app/internal/nodenetwork"
	"app/internal/phpvalue"
	"app/models"
	"go.laravel.com/crypt"
)

const workloadClass = `App\Models\NodeWorkload`

// The settings that a deployment has here. A revision with another one needs a part that does not exist yet.
var knownSettings = []string{"command", "restart_policy", "resources", "volumes", "health_check", "file_mounts", "cluster_ca", "ssl", "database_config",
	// Of the Compose file of a stack.
	"files", "container_socket_paths", "user", "runtime_options"}

// fileMount is a file mount of the workload.
type fileMount struct {
	Path, Content, Mode string
}

// openList decodes an encrypted array whose JSON is a list.
func openList(key *crypt.Encrypter, secret *models.Secret) ([]any, error) {
	if secret == nil {
		return nil, nil
	}
	raw, err := secret.Open(key)
	if err != nil || raw == "" {
		return nil, err
	}
	value, err := apiwrite.Decode([]byte(raw))
	if err != nil {
		return nil, err
	}
	list, _ := value.([]any)
	return list, nil
}

// fileMounts reads the encrypted file_mounts column of a workload.
func fileMounts(u *apiwrite.Unit, workload *models.NodeWorkload) ([]fileMount, error) {
	list, err := openList(u.Crypt, workload.FileMounts)
	if err != nil {
		return nil, err
	}
	var mounts []fileMount
	for _, item := range list {
		m, ok := item.(*apiwrite.Map)
		if !ok || m == nil {
			continue
		}
		mounts = append(mounts, fileMount{
			Path: apiwrite.String(m.Get("path")), Content: apiwrite.String(m.Get("content")), Mode: apiwrite.String(m.Get("mode")),
		})
	}
	return mounts, nil
}

// workloadFiles are the files that Sentinel writes and mounts, sorted by path.
func workloadFiles(u *apiwrite.Unit, workload *models.NodeWorkload) ([]*apiwrite.Map, error) {
	mounts, err := fileMounts(u, workload)
	if err != nil {
		return nil, err
	}
	files := make([]*apiwrite.Map, 0, len(mounts))
	for _, mount := range mounts {
		files = append(files, apiwrite.M("path", mount.Path, "content_base64", base64.StdEncoding.EncodeToString([]byte(mount.Content)),
			"mode", mount.Mode, "directory", false))
	}
	own, err := databaseFiles(u, workload)
	if err != nil {
		return nil, err
	}
	for _, file := range own {
		files = append(files, apiwrite.M("path", file.Path, "content_base64", base64.StdEncoding.EncodeToString([]byte(file.Content)), "mode", "", "directory", false))
	}
	slices.SortStableFunc(files, func(a, b *apiwrite.Map) int {
		return strings.Compare(apiwrite.String(a.Get("path")), apiwrite.String(b.Get("path")))
	})
	return files, nil
}

func fileDigest(contentBase64 string) string {
	mac := hmac.New(sha256.New, []byte(config.Get().App.Key))
	mac.Write([]byte(contentBase64))
	return hex.EncodeToString(mac.Sum(nil))
}

// createRevision stores a revision with its file contents and hash.
func createRevision(u *apiwrite.Unit, workloadID int64, image string, configuration, environment, secrets *apiwrite.Map) (*models.NodeWorkloadRevision, error) {
	if secrets == nil {
		secrets = apiwrite.M()
	}
	if environment == nil {
		environment = apiwrite.M()
	}
	hash, err := configurationHash(image, configuration, environment, secrets)
	if err != nil {
		return nil, err
	}
	contents, err := revisionFileContents(u, workloadID, configuration)
	if err != nil {
		return nil, err
	}
	var secretValue, contentValue any
	if secrets.Len() > 0 {
		secretValue = secrets
	}
	if contents != nil {
		contentValue = contents
	}
	return models.Create[models.NodeWorkloadRevision](u.Ctx, apiwrite.M("node_workload_id", workloadID, "configuration_hash", hash, "image", optional(image),
		"configuration", configuration, "environment", environment, "secrets", secretValue, "file_contents", contentValue))
}

func configurationHash(image string, configuration, environment, secrets *apiwrite.Map) (string, error) {
	values := apiwrite.M("image", image, "configuration", configuration, "environment", environment)
	if secrets != nil && secrets.Len() > 0 {
		values.Set("secrets", secrets)
	}
	raw, err := apiwrite.Encode(values)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, []byte(config.Get().App.Key))
	mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// revisionFileContents finds the content of each mounted file in the workload or in the previous revision.
func revisionFileContents(u *apiwrite.Unit, workloadID int64, configuration *apiwrite.Map) (*apiwrite.Map, error) {
	list, ok := configuration.Get("file_mounts").([]any)
	if !ok || len(list) == 0 {
		return nil, nil
	}
	workload, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", workloadID)
	if err != nil || workload == nil {
		return nil, err
	}
	currentFiles, err := workloadFiles(u, workload)
	if err != nil {
		return nil, err
	}
	current := map[string]string{}
	for _, file := range currentFiles {
		current[apiwrite.String(file.Get("path"))] = apiwrite.String(file.Get("content_base64"))
	}
	previous := map[string]string{}
	if latest, err := latestRevision(u.Ctx, workloadID); err != nil {
		return nil, err
	} else if latest != nil {
		if raw, err := openMap(u.Crypt, latest.FileContents); err != nil {
			return nil, err
		} else {
			for _, key := range raw.Keys() {
				previous[key] = apiwrite.String(raw.Get(key))
			}
		}
	}
	contents := apiwrite.M()
	for _, item := range list {
		mount, ok := item.(*apiwrite.Map)
		if !ok || mount == nil {
			continue
		}
		path, digest := apiwrite.String(mount.Get("path")), apiwrite.String(mount.Get("digest"))
		found, ok := "", false
		for _, source := range []map[string]string{current, previous} {
			candidate, exists := source[path]
			if !exists {
				continue
			}
			if hmac.Equal([]byte(digest), []byte(fileDigest(candidate))) {
				found, ok = candidate, true
				break
			}
		}
		if !ok {
			return nil, refuse("The content of the file %s changed. Deploy the resource again.", path)
		}
		contents.Set(path, found)
	}
	if contents.Len() == 0 {
		return nil, nil
	}
	return contents, nil
}

// wantedRevision is a revision that does not exist yet.
type wantedRevision struct {
	image                               string
	configuration, environment, secrets *apiwrite.Map
}

// prepareRevision is PrepareNodeWorkloadRevision: it records the current environment, secrets, volumes, health check and
// file mounts on a new revision when they changed. The caller holds the lock of the workload.
func prepareRevision(u *apiwrite.Unit, key *crypt.Encrypter, workload *models.NodeWorkload, image *string) (*models.NodeWorkloadRevision, error) {
	// A name of the database changed, or its certificate ends soon.
	if err := ensureCertificate(u, workload); err != nil {
		return nil, err
	}
	wanted, current, err := compareRevision(u, key, workload, image)
	if err != nil || wanted == nil {
		return current, err
	}
	return createRevision(u, workload.ID, wanted.image, wanted.configuration, wanted.environment, wanted.secrets)
}

// compareRevision gives the latest revision when it has the current settings, or else the revision that the settings need.
// It writes nothing.
func compareRevision(u *apiwrite.Unit, key *crypt.Encrypter, workload *models.NodeWorkload, image *string) (*wantedRevision, *models.NodeWorkloadRevision, error) {
	current, err := latestRevision(u.Ctx, workload.ID)
	if err != nil {
		return nil, nil, err
	}
	if current == nil {
		return nil, nil, refuse("The resource has no image to deploy.")
	}
	configuration, err := openMap(key, &current.Configuration)
	if err != nil {
		return nil, nil, err
	}
	if image == nil {
		image = current.Image
	}
	if image == nil {
		return nil, nil, refuse("The resource has no image to deploy.")
	}
	wanted, err := wantedFor(u, workload, *image, configuration)
	if err != nil {
		return nil, nil, err
	}
	sameEnvironment, err := sameSecretMap(key, current.Environment, wanted.environment)
	if err != nil {
		return nil, nil, err
	}
	sameSecrets, err := sameSecretMap(key, current.Secrets, wanted.secrets)
	if err != nil {
		return nil, nil, err
	}
	sameConfiguration, err := sameSecretMap(key, &current.Configuration, wanted.configuration)
	if err != nil {
		return nil, nil, err
	}
	if *image == text(current.Image) && sameEnvironment && sameSecrets && sameConfiguration {
		return nil, current, nil
	}
	return wanted, nil, nil
}

// wantedFor puts the current settings of the workload on a configuration.
func wantedFor(u *apiwrite.Unit, workload *models.NodeWorkload, image string, configuration *apiwrite.Map) (*wantedRevision, error) {
	environment, secrets, err := runtimeVariables(u, workload)
	if err != nil {
		return nil, err
	}
	if err := validateRuntime(environment, secrets); err != nil {
		return nil, err
	}
	if problem, err := filesProblem(u, workload); err != nil {
		return nil, err
	} else if problem != "" {
		return nil, refuse("%s", problem)
	}
	if configuration, err = withWorkloadSettings(u, workload, configuration); err != nil {
		return nil, err
	}
	return &wantedRevision{image: image, configuration: configuration, environment: environment, secrets: secrets}, nil
}

// sameSecretMap compares two maps in PHP array order, where nil and an empty map are equal.
func sameSecretMap(key *crypt.Encrypter, secret *models.Secret, expected *apiwrite.Map) (bool, error) {
	stored, err := openMap(key, secret)
	if err != nil {
		return false, err
	}
	if expected == nil {
		expected = apiwrite.M()
	}
	return sameJSON(stored, expected)
}

func sameJSON(a, b any) (bool, error) {
	left, err := apiwrite.Encode(a)
	if err != nil {
		return false, err
	}
	right, err := apiwrite.Encode(b)
	if err != nil {
		return false, err
	}
	return string(left) == string(right), nil
}

// currentRevision is the revision for a new deployment: the latest one, or a new one when the settings changed.
func currentRevision(u *apiwrite.Unit, key *crypt.Encrypter, workload *models.NodeWorkload) (*models.NodeWorkloadRevision, error) {
	return prepareRevision(u, key, workload, nil)
}

func location(ctx context.Context, workload *models.NodeWorkload) (project *models.Project, environment *models.Environment, err error) {
	if workload.ProjectID != nil {
		if project, err = models.First[models.Project](ctx, "", "id=$1", *workload.ProjectID); err != nil {
			return nil, nil, err
		}
	}
	if workload.EnvironmentID != nil {
		environment, err = models.First[models.Environment](ctx, "", "id=$1", *workload.EnvironmentID)
	}
	return project, environment, err
}

// unsupported refuses a workload with a setting that a deployment from here would leave out.
func unsupported(ctx context.Context, key *crypt.Encrypter, workload *models.NodeWorkload) error {
	var found []string
	add := func(name string, has bool) {
		if has {
			found = append(found, name)
		}
	}
	add("custom Docker options", text(workload.CustomDockerRunOptions) != "")
	add("custom labels", text(workload.CustomLabels) != "")
	add("a GPU", workload.IsGPUEnabled)
	add("deployment commands", text(workload.PreDeploymentCommand) != "" || text(workload.PostDeploymentCommand) != "")

	if len(found) == 0 {
		latest, err := latestRevision(ctx, workload.ID)
		if err != nil {
			return err
		}
		if latest != nil {
			configuration, err := openMap(key, &latest.Configuration)
			if err != nil {
				return err
			}
			for _, setting := range configuration.Keys() {
				add("the setting "+clusternode.Limit(setting, 100), !slices.Contains(knownSettings, setting))
			}
		}
	}
	if len(found) > 0 {
		return refuse("The resource uses %s. This version of Coolify cannot deploy that to a cluster yet.", strings.Join(found, ", "))
	}
	return nil
}

// withWorkloadSettings is NodeWorkload::withWorkloadSettings(): the current volumes, health check, SSL or cluster CA certificate,
// runtime option keys, and file mounts. A key is absent when it has no value.
func withWorkloadSettings(u *apiwrite.Unit, workload *models.NodeWorkload, configuration *apiwrite.Map) (*apiwrite.Map, error) {
	volumes, err := volumeMounts(u, workload)
	if err != nil {
		return nil, err
	}
	health, err := workloadHealthCheck(workload, u)
	if err != nil {
		return nil, err
	}
	files, err := workloadFiles(u, workload)
	if err != nil {
		return nil, err
	}
	fileSettings := make([]any, 0, len(files))
	for _, file := range files {
		entry := apiwrite.M("path", file.Get("path"), "mode", file.Get("mode"), "directory", file.Get("directory"),
			"digest", fileDigest(apiwrite.String(file.Get("content_base64"))))
		fileSettings = append(fileSettings, entry)
	}

	type setting struct {
		name  string
		value any
		empty bool
	}
	var settings []setting
	list := make([]any, len(volumes))
	for i, mount := range volumes {
		list[i] = mount
	}
	settings = append(settings, setting{"volumes", list, len(list) == 0})
	if health == nil {
		settings = append(settings, setting{"health_check", nil, true})
	} else {
		settings = append(settings, setting{"health_check", health, false})
	}
	if engine := Engine(workload); engine != nil {
		ssl := apiwrite.M()
		if mode := engine.Mode(text(workload.SSLMode)); mode != "" {
			ssl.Set("mode", mode)
		}
		ssl.Set("enabled", true)
		config, err := openText(u.Crypt, workload.DatabaseConfig)
		if err != nil {
			return nil, err
		}
		settings = append(settings, setting{"ssl", ssl, !workload.EnableSSL},
			setting{"database_config", apiwrite.M("enabled", true), config == "" || engine.ConfigPath == ""})
	} else {
		ca, err := clusterCA(u, workload)
		if err != nil {
			return nil, err
		}
		settings = append(settings, setting{"cluster_ca", apiwrite.M("certificate", ca), ca == ""})
	}
	if workload.NodeStackID == nil && !IsDatabase(workload) {
		settings = append(settings, setting{"runtime_options", nil, true}, setting{"user_labels", nil, true}, setting{"gpu", nil, true})
	}
	settings = append(settings, setting{"file_mounts", fileSettings, len(fileSettings) == 0})
	for _, s := range settings {
		if s.empty {
			configuration.Delete(s.name)
		} else {
			configuration.Set(s.name, s.value)
		}
	}
	return configuration, nil
}

// volumeMounts are the mounts that the next revision records, sorted by container path.
func volumeMounts(u *apiwrite.Unit, workload *models.NodeWorkload) ([]*apiwrite.Map, error) {
	volumes, err := models.List[models.NodeVolume](u.Ctx, "id", "node_workload_id=$1 AND detached_at IS NULL", workload.ID)
	if err != nil {
		return nil, err
	}
	list := make([]*apiwrite.Map, 0, len(volumes))
	for _, volume := range volumes {
		path := text(volume.MountPath)
		list = append(list, apiwrite.M("volume_uuid", volume.UUID, "volume_name", podmanName(volume),
			"container_path", path, "read_only", false))
	}
	if workload.NodeStackID != nil {
		mounts, err := models.List[models.NodeVolumeMount](u.Ctx, "id", "node_workload_id=$1", workload.ID)
		if err != nil {
			return nil, err
		}
		for _, mount := range mounts {
			volume, err := models.Find[models.NodeVolume](u.Ctx, mount.NodeVolumeID)
			if err != nil {
				return nil, err
			}
			list = append(list, apiwrite.M("volume_uuid", volume.UUID, "volume_name", podmanName(volume),
				"container_path", mount.MountPath, "read_only", mount.ReadOnly))
		}
	}
	slices.SortStableFunc(list, func(a, b *apiwrite.Map) int {
		return strings.Compare(apiwrite.String(a.Get("container_path")), apiwrite.String(b.Get("container_path")))
	})
	return list, nil
}

// clusterCA is NodeWorkload::clusterCaCertificate().
func clusterCA(u *apiwrite.Unit, workload *models.NodeWorkload) (string, error) {
	ids, err := models.Select[int64](u.Ctx, `SELECT n.node_cluster_id FROM node_workload_nodes p JOIN nodes n ON n.id=p.node_id
 WHERE p.node_workload_id=$1 AND n.node_cluster_id IS NOT NULL ORDER BY n.id LIMIT 1`, workload.ID)
	if err != nil || len(ids) == 0 {
		return "", err
	}
	clusterID := *ids[0]
	certificate, err := models.First[models.SslCertificate](u.Ctx, "id", "node_cluster_id=$1 AND is_ca_certificate", clusterID)
	if err != nil || certificate == nil {
		return "", err
	}
	return certificate.SSLCertificate.Open(u.Crypt)
}

// runtimeVariables is runtimeEnvironment() and runtimeSecrets() of NodeWorkload.
func runtimeVariables(u *apiwrite.Unit, workload *models.NodeWorkload) (environment, secrets *apiwrite.Map, err error) {
	owner, err := Variables(u, workload)
	if err != nil {
		return nil, nil, err
	}
	variables, err := owner.List(false)
	if err != nil {
		return nil, nil, err
	}
	plain, files, stored := map[string]any{}, map[string]any{}, map[string]bool{}
	for _, variable := range variables {
		stored[variable.Key] = true
		if !variable.IsRuntime {
			continue
		}
		value, err := envvars.Value(u, variable)
		if err != nil {
			return nil, nil, err
		}
		if value, err = owner.Resolve(value, nil, envvars.Everything); err != nil {
			return nil, nil, err
		}
		if variable.IsFileSecret {
			files[variable.Key] = secretFileEntry(variable, phpvalue.OrEmpty(value))
		} else {
			plain[variable.Key] = phpvalue.OrEmpty(value)
		}
	}
	if workload.IncludeCoolifyDefaultVariables {
		defaults := map[string]string{"COOLIFY_APP_NAME": workload.Name}
		project, parent, err := location(u.Ctx, workload)
		if err != nil {
			return nil, nil, err
		}
		if project != nil {
			defaults["COOLIFY_PROJECT_NAME"] = project.Name
		}
		if parent != nil {
			defaults["COOLIFY_ENVIRONMENT_NAME"] = parent.Name
		}
		for key, value := range defaults {
			if !stored[key] {
				plain[key] = value
			}
		}
	}
	if engine := Engine(workload); engine != nil {
		for _, variable := range variables {
			if _, login := engine.Credential(variable.Key); login && variable.IsFileSecret && !stored[variable.Key+"_FILE"] {
				plain[variable.Key+"_FILE"] = "/run/secrets/" + variable.Key
			}
		}
		// The SSL files replace a variable with the same name.
		ssl, err := certificateFiles(u, workload)
		if err != nil {
			return nil, nil, err
		}
		maps.Copy(files, ssl)
	}
	return sorted(plain), sorted(files), nil
}

func sorted(values map[string]any) *apiwrite.Map {
	out := apiwrite.M()
	for _, key := range slices.Sorted(maps.Keys(values)) {
		out.Set(key, values[key])
	}
	return out
}

// secretFileEntry is EnvironmentVariable::secretFileEntry().
func secretFileEntry(variable *models.EnvironmentVariable, value string) any {
	var fields []any
	if variable.SecretFileUID != nil {
		fields = append(fields, "uid", *variable.SecretFileUID)
	}
	if variable.SecretFileGID != nil {
		fields = append(fields, "gid", *variable.SecretFileGID)
	}
	if variable.SecretFileMode != nil && phpvalue.Trim(*variable.SecretFileMode) != "" {
		mode, err := strconv.ParseInt(strings.TrimSpace(*variable.SecretFileMode), 8, 64)
		if err == nil {
			fields = append(fields, "mode", mode)
		}
	}
	if len(fields) == 0 {
		return value
	}
	out := apiwrite.M("value", value)
	for i := 0; i < len(fields); i += 2 {
		out.Set(fields[i].(string), fields[i+1])
	}
	return out
}

var secretName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,255}$`)

// validateRuntime is the check of PrepareNodeWorkloadRevision.
func validateRuntime(environment, secrets *apiwrite.Map) error {
	for _, key := range environment.Keys() {
		if key == "" || strings.Contains(key, "=") || strings.Contains(key, "\x00") {
			return refuse("The environment variable %s cannot be used in a cluster resource. The name cannot be empty or contain = or a null byte.", key)
		}
		if strings.Contains(apiwrite.String(environment.Get(key)), "\x00") {
			return refuse("The value of the environment variable %s contains a null byte.", key)
		}
	}
	count := 0
	for _, key := range secrets.Keys() {
		count++
		value := ""
		switch entry := secrets.Get(key).(type) {
		case *apiwrite.Map:
			value = apiwrite.String(entry.Get("value"))
		default:
			value = apiwrite.String(entry)
		}
		if !secretName.MatchString(key) || key == "." || key == ".." {
			return refuse("The secret file %s cannot be used. A file name has 1 to 255 letters, digits, _, . or -.", key)
		}
		if value == "" || len(value) > 512000 || strings.Contains(value, "\x00") {
			return refuse("The secret file %s must have a value of 1 byte to 512 kB without null bytes.", key)
		}
	}
	if count > 128 {
		return refuse("A cluster resource can have at most 128 secret files.")
	}
	return nil
}

// firstDomainPort is the first domain port of the workload.
func firstDomainPort(workload *models.NodeWorkload) int64 {
	for _, route := range nodenetwork.Routes(workload) {
		return route.Port
	}
	return 0
}

func orRefuse(err error, message string) error {
	if err != nil {
		return err
	}
	return refuse("%s", message)
}
