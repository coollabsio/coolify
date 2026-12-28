package envvars

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/config"
	"app/internal/phpvalue"
	"app/models"
)

// guard is ManagedResources::guardVariable(): a resource that a coolify.json file manages keeps its
// variables. Only the value of a required variable can change.
func guard(u *apiwrite.Unit, variable *apiwrite.Record, deleting bool) error {
	dirty := variable.Dirty()
	if applying(u) || variable.Exists && !deleting && len(dirty) == 0 {
		return nil
	}
	owner, err := Of(u, variable)
	if err != nil || owner == nil {
		return err
	}
	reason, err := owner.managedReason()
	if err != nil || reason == "" {
		return err
	}
	generated, err := owner.IsGenerated(variable.Text("key"))
	if err != nil || generated {
		return err
	}
	if !deleting && variable.Exists {
		meta, _ := variable.Original("config_meta").(*apiwrite.Map)
		onlyValue := !slices.ContainsFunc(dirty, func(field string) bool {
			return !slices.Contains([]string{"value", "updated_at", "is_shown_once"}, field)
		})
		if meta != nil && meta.Get("form") == "required" && onlyValue {
			return nil
		}
	}
	return &apiwrite.ValidationError{Field: "key", Message: reason + " Only the values of required variables can be set here."}
}

type applyingKey struct{}

// WhileApplying runs fn as the coolify.json apply, which can change managed variables.
func WhileApplying(u *apiwrite.Unit, fn func() error) error {
	saved := u.Ctx
	u.Ctx = contextWithApplying(saved)
	defer func() { u.Ctx = saved }()
	return fn()
}

func (o *Owner) managedReason() (string, error) {
	if o.Raw("config_key") == nil {
		return "", nil
	}
	links, err := models.List[models.EnvironmentConfigLink](o.unit.Ctx, "id", "environment_id=$1", o.Environment)
	if err != nil || len(links) == 0 || links[0].SuspendedAt != nil {
		return "", err
	}
	user := o.unit.Principal()
	canRead := user != nil && user.TeamID == o.Team && user.Allows("read", o.ProjectUUID, o.EnvironmentUUID, "")
	link := links[0]
	return apiwrite.ManagedReason(canRead, link.Mode, link.FilePath, phpvalue.OrEmpty(link.Branch)), nil
}

var composeVariable = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)`)

// IsGenerated is ManagedResources::isCoolifyVariable(): Coolify, the Compose file or the template
// makes this variable.
func (o *Owner) IsGenerated(key string) (bool, error) {
	if o.Model.Type == "standalone_redis" && (key == "REDIS_PASSWORD" || key == "REDIS_USERNAME") {
		return true, nil
	}
	if !o.isService() && !(o.isApplication() && o.Text("build_pack") == "dockercompose") {
		return false, nil
	}
	if strings.HasPrefix(key, "SERVICE_") {
		return true, nil
	}
	for _, match := range composeVariable.FindAllStringSubmatch(o.Text("docker_compose_raw"), -1) {
		if match[1] == key {
			return true, nil
		}
	}
	if !o.isService() || php.Blank(o.Raw("service_type")) {
		return false, nil
	}
	lines, err := templateVariables(o.Text("service_type"))
	return slices.ContainsFunc(lines, func(line string) bool {
		name, _, _ := strings.Cut(line, "=")
		return name == key
	}), err
}

// templates reads the file each time, because another program of Coolify replaces it.
func templates() (map[string]struct{ Envs string }, error) {
	raw, err := os.ReadFile(filepath.Join(config.Get().Paths.Root, "templates", "service-templates-latest.json"))
	if err != nil {
		return nil, err
	}
	var out map[string]struct{ Envs string }
	return out, json.Unmarshal(raw, &out)
}

func templateVariables(service string) ([]string, error) {
	all, err := templates()
	if err != nil || all[service].Envs == "" {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(all[service].Envs)
	return strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(string(raw)), "\n"), err
}
