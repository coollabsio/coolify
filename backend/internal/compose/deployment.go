package compose

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/phpvalue"
)

// These functions are for the deployment of a Compose application.

// EnvironmentFiles is composeEnvFilesWithServiceEnvironmentFile().
func EnvironmentFiles(entries any, service string) *php.Array {
	return environmentFiles(entries, service)
}

// IsCoolifyFile is isCoolifyComposeEnvFile() for the path of an env_file entry.
func IsCoolifyFile(path string) bool { return coolifyFile.MatchString(path) }

// References is extractDockerComposeEnvironmentVariableReferences().
func References(value string) []string { return referencedVariables(value) }

// DefaultLabels is defaultLabels() for an application without a Compose file.
func DefaultLabels(version, uuid, project, name, environment string, pullRequest int) []string {
	p := &parser{Resource: &Resource{Version: version, UUID: uuid, Name: name, Project: project, Environment: environment}, pullRequest: pullRequest}
	var labels []string
	for _, label := range p.managedLabels(uuid, name, nil).Values() {
		labels = append(labels, label.(string))
	}
	return labels
}

// NamedValue is the value of a variable.
type NamedValue struct{ Name, Value string }

// SharedNetworkWarnings is previewSharedNetworkHostnameWarnings(). variables are the ones of the previews.
func SharedNetworkWarnings(version, source string, connectToNetwork bool, variables []NamedValue) []string {
	services := Services(source)
	if services.Len() == 0 || php.Int(version) < 3 || !RenamesPreviewServices(version, source, connectToNetwork) {
		return nil
	}
	values := php.NewArray()
	for _, variable := range variables {
		values.Set(variable.Name, variable.Value)
	}
	for _, service := range services.Values() {
		environment, _ := get(service, "environment").(*php.Array)
		if environment == nil {
			continue
		}
		for _, key := range environment.Keys() {
			value := environment.Get(key)
			name, named := key.(string)
			if line, ok := value.(string); ok && !named {
				if before, after, found := strings.Cut(line, "="); found {
					name, value, named = before, after, true
				}
			}
			if named && php.IsScalar(value) {
				values.Set(name, php.String(value))
			}
		}
	}
	var warnings []string
	hosts := make([]*regexp.Regexp, services.Len())
	for i, name := range services.StringKeys() {
		name = regexp.QuoteMeta(name)
		// The whole value (db, db:5432), or the host of a URL (http://db/, postgres://user@db:5432/app).
		hosts[i] = regexp.MustCompile(`^` + name + `(?::\d+)?\n?$|(?://|@)` + name + `(?:[:/?]|\n?$)`)
	}
	for _, key := range values.Keys() {
		for i, service := range services.StringKeys() {
			if hosts[i].MatchString(php.String(values.Get(key))) {
				warnings = append(warnings, fmt.Sprintf(`This preview shares a network with production. The variable %s uses the service name "%s" as a hostname, which can reach the production container. Use ${SERVICE_NAME_%s} as the hostname instead.`,
					php.String(key), service, strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(service))))
			}
		}
	}
	return warnings
}

// RawDeployment is oldRawParser(): the Compose file of the user with the labels of Coolify, and the commands that make
// the directories of the binds. directory is the one of the application on the server.
func RawDeployment(source, uuid, directory string) (text string, commands []string, err error) {
	defer recoverError(&err)
	parsed, err := ParseDocument(source)
	if err != nil {
		return "", nil, &Error{Class: "RuntimeException", Message: err.Error()}
	}
	document, _ := parsed.(*php.Array)
	if document == nil {
		document = php.NewArray()
	}
	services := collect(document.Get("services"))
	for _, name := range services.Keys() {
		service, _ := services.Get(name).(*php.Array)
		if service == nil {
			service = php.NewArray()
		}
		for _, volume := range collect(service.Get("volumes")).Values() {
			if command := rawBindCommand(volume, directory); command != "" {
				commands = append(commands, command)
			}
		}
		service.Set("labels", withRawLabels(collect(service.Get("labels")), uuid))
		services.Set(name, service)
	}
	document.Set("services", services)
	return yaml.Dump(document, yaml.Options{Inline: 10, Indent: 2}), commands, nil
}

func rawBindCommand(volume any, directory string) string {
	source := ""
	switch volume := volume.(type) {
	case string:
		if source = parseVolume(volume).source; !isLocalPath(source) {
			return ""
		}
	case *php.Array:
		if getText(volume, "type") != "bind" {
			return ""
		}
		source = getText(volume, "source")
	default:
		return ""
	}
	if source == "/var/run/docker.sock" || source == "/tmp" || source == "/tmp/" {
		return ""
	}
	if strings.HasPrefix(source, ".") {
		source = localPath(source, directory)
	}
	if strings.ContainsFunc(source, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		fail("Invalid volume source: contains a control character.")
	}
	if source = phpvalue.Trim(source); source == "" {
		fail("Invalid volume source: path is empty.")
	}
	checkBindSource(source)
	if strings.Contains(source, "$") {
		return ""
	}
	checkShellSafe(source, "volume source")
	return "mkdir -p -- '" + strings.ReplaceAll(source, "'", `'\''`) + "' > /dev/null 2>&1 || true"
}

// withRawLabels is withRawComposeManagementLabels().
func withRawLabels(labels *php.Array, uuid string) *php.Array {
	managed := php.Map("coolify.managed", "true", "coolify.applicationUuid", uuid, "coolify.type", "application")
	if !labels.IsList() {
		return labels.Merge(managed)
	}
	kept := php.NewArray()
	for _, label := range labels.Values() {
		line, isText := label.(string)
		if !isText || !slices.Contains(managed.StringKeys(), phpvalue.StrTrim(before(line, "="))) {
			kept.Append(label)
		}
	}
	return kept.Merge(labelList(managed))
}
