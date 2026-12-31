package workload

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"maps"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/envvars"
	"app/internal/nodeengine"
	"app/internal/phpvalue"
	"app/models"
	"go.laravel.com/crypt"
)

// Engine is the engine of a database, or nil for an application.
func Engine(workload *models.NodeWorkload) *nodeengine.Engine {
	return nodeengine.Find(text(workload.DatabaseType))
}

// prepareDatabase gives a new database its credentials and its data volume. The caller holds the lock of the workload.
func prepareDatabase(u *apiwrite.Unit, workload *models.NodeWorkload, engine *nodeengine.Engine, image string) error {
	values := map[string]string{}
	for _, credential := range engine.Credentials {
		if values[credential.Key] = credential.Default; credential.Secret() {
			values[credential.Key] = databasePassword()
		}
	}
	if err := storeCredentials(u, workload, engine, values); err != nil {
		return err
	}
	_, err := CreateVolume(u, workload.ID, engine.Type+"-data", engine.DataDirectory(image))
	return err
}

// databasePassword has only letters and digits, because users copy it into shells, URLs and configuration files.
func databasePassword() string {
	raw := make([]byte, 96)
	rand.Read(raw)
	return strings.NewReplacer("+", "", "/", "").Replace(base64.StdEncoding.EncodeToString(raw))[:64]
}

// storeCredentials saves credentials as environment variables, in the order of the engine.
func storeCredentials(u *apiwrite.Unit, workload *models.NodeWorkload, engine *nodeengine.Engine, values map[string]string) error {
	owner, err := Variables(u, workload)
	if err != nil {
		return err
	}
	for _, credential := range engine.Credentials {
		value, given := values[credential.Key]
		if !given {
			continue
		}
		variable, err := owner.Find(credential.Key, false)
		if err != nil {
			return err
		}
		if variable == nil {
			if _, err := owner.Create(apiwrite.M("key", credential.Key, "value", value, "is_literal", true, "is_runtime", true, "is_buildtime", false,
				"is_preview", false, "is_file_secret", credential.File)); err != nil {
				return err
			}
			continue
		}
		if stored, err := envvars.Value(u, variable); err != nil {
			return err
		} else if phpvalue.OrEmpty(stored) == value {
			continue
		}
		if err := owner.Update(variable, apiwrite.M("value", value)); err != nil {
			return err
		}
	}
	return nil
}

// Credentials are the stored credentials of a database by variable name. The value of a locked one is empty.
type Credentials struct {
	Values map[string]string
	Locked []string
}

// ReadCredentials opens the credentials. The caller checks clusternode.ReadSensitive before it shows them.
func ReadCredentials(u *apiwrite.Unit, workload *models.NodeWorkload) (Credentials, error) {
	out := Credentials{Values: map[string]string{}, Locked: []string{}}
	engine := Engine(workload)
	if engine == nil {
		return out, nil
	}
	owner, err := Variables(u, workload)
	if err != nil {
		return out, err
	}
	variables, err := owner.List(false)
	if err != nil {
		return out, err
	}
	for _, credential := range engine.Credentials {
		out.Values[credential.Key] = ""
		at := slices.IndexFunc(variables, func(v *models.EnvironmentVariable) bool { return v.Key == credential.Key })
		if at < 0 {
			continue
		}
		if variables[at].IsShownOnce {
			out.Locked = append(out.Locked, credential.Key)
			continue
		}
		value, err := envvars.Value(u, variables[at])
		if err != nil {
			return out, err
		}
		out.Values[credential.Key] = phpvalue.OrEmpty(value)
	}
	return out, nil
}

// DatabaseURL is the connection URL for applications of the cluster. It is empty when a credential is locked.
func DatabaseURL(workload *models.NodeWorkload, credentials Credentials) string {
	engine := Engine(workload)
	if engine == nil || len(credentials.Locked) > 0 || text(workload.InternalDNSName) == "" {
		return ""
	}
	return engine.URL(credentials.Values, *workload.InternalDNSName+DNSSuffix, workload.EnableSSL, text(workload.SSLMode))
}

// Image is the image that the next deployment uses.
func Image(ctx context.Context, workload int64) (string, error) {
	latest, err := latestRevision(ctx, workload)
	if err != nil || latest == nil {
		return "", err
	}
	return text(latest.Image), nil
}

// WasDeployed tells whether the database can have a data directory that uses the saved credentials.
func WasDeployed(ctx context.Context, workload int64) (bool, error) {
	return models.Exists[models.NodeOperation](ctx, "node_workload_id=$1 AND command_type=$2", workload, deployCommand)
}

// DatabaseChange has the new settings of a database. A nil field stays the same.
type DatabaseChange struct {
	Name, Description, Image *string
	Credentials              map[string]any
}

// SaveDatabase saves the details, the image and the credentials of a database. The next deployment applies the last two.
//
// The caller checks the level Write. Errors for the user are a *Refusal, or an *Invalid with the fields name, description, image,
// credentials and credentials.<name>.
func SaveDatabase(u *apiwrite.Unit, id int64, change DatabaseChange) error {
	workload, engine, err := lockDatabase(u, id)
	if err != nil {
		return err
	}
	values, errs, err := checkDatabase(u, workload, engine, change)
	if err != nil {
		return err
	}
	if errs.Any() {
		return &Invalid{errs}
	}
	details := apiwrite.M()
	if change.Name != nil {
		details.Set("name", strings.TrimSpace(*change.Name))
	}
	if change.Description != nil {
		details.Set("description", phpvalue.OrNil(strings.TrimSpace(*change.Description)))
	}
	if err := models.Update(u.Ctx, workload, details); err != nil {
		return err
	}
	if err := storeCredentials(u, workload, engine, values); err != nil {
		return err
	}
	if change.Image == nil {
		return nil
	}
	image, err := QualifiedImage(*change.Image)
	if err != nil {
		return err
	}
	if err := unsupported(u.Ctx, u.Crypt, workload); err != nil {
		return err
	}
	latest, err := latestRevision(u.Ctx, id)
	if err != nil || latest == nil {
		return orRefuse(err, "The database has no image to deploy.")
	}
	configuration, err := openMap(u.Crypt, &latest.Configuration)
	if err != nil {
		return err
	}
	return revise(u, latest, image, arguments(configuration))
}

func lockDatabase(u *apiwrite.Unit, id int64) (*models.NodeWorkload, *nodeengine.Engine, error) {
	workload, err := models.Lock[models.NodeWorkload](u.Ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if workload == nil || workload.DesiredState == removed || Engine(workload) == nil {
		return nil, nil, refuse("The database no longer exists.")
	}
	return workload, Engine(workload), nil
}

func checkDatabase(u *apiwrite.Unit, workload *models.NodeWorkload, engine *nodeengine.Engine, change DatabaseChange) (map[string]string, *apiwrite.Errors, error) {
	in, rules := apiwrite.M(), []apiwrite.FieldRules{}
	field := func(name string, value *string, list ...any) {
		if value != nil {
			in.Set(name, strings.TrimSpace(*value))
			rules = append(rules, apiwrite.F(name, list...))
		}
	}
	field("name", change.Name, apiwrite.RulesOf("nameRules()")...)
	field("description", change.Description, apiwrite.RulesOf("descriptionRules()")...)
	field("image", change.Image, "required", "string", "max:255", apiwrite.DockerImageFormat)
	errs := (apiwrite.Input{Map: in}).Validate(apiwrite.MessagesOf("combinedMessages()"), rules...)

	stored, err := ReadCredentials(u, workload)
	if err != nil {
		return nil, nil, err
	}
	values := map[string]string{}
	var unknown, locked []string
	for _, key := range slices.Sorted(maps.Keys(change.Credentials)) {
		if _, known := engine.Credential(key); !known {
			unknown = append(unknown, key)
			continue
		}
		if slices.Contains(stored.Locked, key) {
			locked = append(locked, key)
			continue
		}
		value, isText := change.Credentials[key].(string)
		switch name := "credentials." + key; {
		case value == "" && (isText || change.Credentials[key] == nil):
			errs.Add(name, "The "+key+" field is required.")
		case !isText:
			errs.Add(name, "The "+key+" field must be a string.")
		case len([]rune(value)) > 255:
			errs.Add(name, "The "+key+" field must not be greater than 255 characters.")
		case strings.Contains(value, "\x00"):
			errs.Add(name, "The "+key+" field format is invalid.")
		default:
			values[key] = value
		}
	}
	if len(unknown) > 0 {
		keys := make([]string, len(engine.Credentials))
		for i, credential := range engine.Credentials {
			keys[i] = credential.Key
		}
		errs.Add("credentials", "Unknown credential: "+strings.Join(unknown, ", ")+". Use "+strings.Join(keys, ", ")+".")
	}
	if len(locked) > 0 {
		errs.Add("credentials", "A locked credential cannot change: "+strings.Join(locked, ", ")+".")
	}
	return values, errs, nil
}

// InitScript is a script that PostgreSQL runs when it creates a data directory.
type InitScript struct{ Filename, Content string }

func openText(key *crypt.Encrypter, secret *models.Secret) (string, error) {
	if secret == nil {
		return "", nil
	}
	return secret.Open(key)
}

// DatabaseConfig is the custom configuration file of a database. It can hold logins.
func DatabaseConfig(u *apiwrite.Unit, workload *models.NodeWorkload) (string, error) {
	return openText(u.Crypt, workload.DatabaseConfig)
}

// InitScripts are the init scripts of a database. They can hold logins.
func InitScripts(u *apiwrite.Unit, workload *models.NodeWorkload) ([]InitScript, error) {
	list, err := openList(u.Crypt, workload.DatabaseInitScripts)
	if err != nil {
		return nil, err
	}
	scripts := []InitScript{}
	for _, item := range list {
		if m, ok := item.(*apiwrite.Map); ok && m != nil {
			scripts = append(scripts, InitScript{apiwrite.String(m.Get("filename")), apiwrite.String(m.Get("content"))})
		}
	}
	return scripts, nil
}

// databaseFiles are the files that the engine reads: the init scripts and the configuration.
func databaseFiles(u *apiwrite.Unit, workload *models.NodeWorkload) ([]fileMount, error) {
	engine := Engine(workload)
	if engine == nil {
		return nil, nil
	}
	var files []fileMount
	if engine.InitScripts {
		scripts, err := InitScripts(u, workload)
		if err != nil {
			return nil, err
		}
		for _, script := range scripts {
			files = append(files, fileMount{Path: nodeengine.InitScriptsPath + "/" + script.Filename, Content: script.Content})
		}
	}
	config, err := DatabaseConfig(u, workload)
	if err != nil || config == "" || engine.ConfigPath == "" {
		return files, err
	}
	if engine.Type == "postgresql" && !strings.Contains(config, "listen_addresses") {
		config += "\nlisten_addresses = '*'" // The file replaces the whole configuration, and other containers must still connect.
	}
	return append(files, fileMount{Path: engine.ConfigPath, Content: config}), nil
}

// SaveDatabaseConfig saves the custom configuration file. An empty text removes it. The caller checks the levels Write and
// ReadSensitive. An *Invalid has the field database_config.
func SaveDatabaseConfig(u *apiwrite.Unit, id int64, config string) error {
	workload, engine, err := lockDatabase(u, id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(config) == "" {
		config = ""
	} else if engine.ConfigPath == "" {
		return invalid("database_config", engine.Label+" has no custom configuration file.")
	}
	return saveDatabaseFiles(u, workload, "database_config", phpvalue.OrNil(config))
}

var initScriptName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,255}$`)

// ChangeInitScripts saves the init scripts that change makes from the stored ones. The caller checks the level Write, and ReadSensitive
// for a new content. An *Invalid has the field database_init_scripts.
func ChangeInitScripts(u *apiwrite.Unit, id int64, change func([]InitScript) ([]InitScript, error)) error {
	const field = "database_init_scripts"
	workload, engine, err := lockDatabase(u, id)
	if err != nil {
		return err
	}
	scripts, err := InitScripts(u, workload)
	if err != nil {
		return err
	}
	if scripts, err = change(scripts); err != nil {
		return err
	}
	if len(scripts) > 0 && !engine.InitScripts {
		return invalid(field, "Only a PostgreSQL database runs init scripts.")
	}
	names, list := []string{}, []any{}
	for _, script := range scripts {
		name := strings.TrimSpace(script.Filename)
		switch {
		case !initScriptName.MatchString(name) || name == "." || name == "..":
			return invalid(field, "A file name has 1 to 255 letters, digits, _, . or -.")
		case slices.Contains(names, name):
			return invalid(field, "Two init scripts have the same file name.")
		case strings.TrimSpace(script.Content) == "":
			return invalid(field, "The content of an init script is required.")
		}
		names = append(names, name)
		list = append(list, apiwrite.M("filename", name, "content", script.Content))
	}
	return saveDatabaseFiles(u, workload, field, list)
}

func saveDatabaseFiles(u *apiwrite.Unit, workload *models.NodeWorkload, field string, value any) error {
	if err := models.Update(u.Ctx, workload, apiwrite.M(field, value)); err != nil {
		return err
	}
	problem, err := filesProblem(u, workload)
	if err != nil {
		return err
	}
	if problem != "" {
		return invalid(field, problem)
	}
	return nil
}

// ClusterOf gives the ID of the cluster that a workload runs in.
func ClusterOf(u *apiwrite.Unit, workload int64) (int64, error) {
	clusters, err := clustersOf(u, workload)
	if err != nil {
		return 0, err
	}
	if len(clusters) == 0 {
		return 0, refuse("The database is not on a cluster, so it cannot have SSL.")
	}
	return clusters[0], nil
}

func namesList(names []string) []any {
	list := make([]any, len(names))
	for i, name := range names {
		list[i] = name
	}
	return list
}
