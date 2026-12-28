package projectconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/phpvalue"
)

const (
	maxBytes      = 1048576
	formatVersion = 1
)

var types = []string{"application", "postgresql", "mysql", "mariadb", "mongodb", "redis", "keydb", "dragonfly", "clickhouse", "sqlite", "service"}

var (
	generateKinds = []string{"password", "base64", "uuid"}
	envForms      = []string{"value", "required", "generate", "ref"}
	envKeys       = []string{"value", "required", "generate", "ref", "length", "rotation", "buildtime", "runtime", "literal", "multiline", "containers"}
	envFlags      = []string{"buildtime", "runtime", "literal", "multiline"}

	resourceKey    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	variableName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	containerName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	minimumVersion = regexp.MustCompile(`^\d+\.\d+\.\d+`)
	referenceName  = regexp.MustCompile(`^((team|project|environment|server|vault)\.[A-Za-z_][A-Za-z0-9_]*|vault\.[a-z0-9][a-z0-9_-]{0,62}\.[A-Za-z_][A-Za-z0-9_]*|resource\.[a-z][a-z0-9-]{0,62}\.(internal_url|host|port))$`)
)

// Problem is a ConfigError: one problem in the file, at a path with dots.
type Problem struct{ Path, Message string }

// Problems is a ConfigException, or the errors of a plan.
type Problems []Problem

func (p Problems) Error() string {
	parts := make([]string, len(p))
	for i, problem := range p {
		if problem.Path != "" {
			parts[i] = problem.Path + ": "
		}
		parts[i] += problem.Message
	}
	return strings.Join(parts, " ")
}

// View is the list of the problems in a response or a plan.
func (p Problems) View() []any {
	list := make([]any, len(p))
	for i, problem := range p {
		list[i] = apiwrite.M("path", problem.Path, "message", problem.Message)
	}
	return list
}

func (p *Problems) add(path, message string, args ...any) {
	if len(args) > 0 {
		message = fmt.Sprintf(message, args...)
	}
	*p = append(*p, Problem{path, message})
}

// Document is a parsed file before the overrides of an environment are merged.
type Document struct {
	resources, environments *apiwrite.Map
	moved, unmanage         []entry
	hash                    string
}

func hash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// Parse checks the structure of a file. A template file can have no environments. Its error is Problems.
func Parse(raw string, template bool) (*Document, error) {
	if len(raw) > maxBytes {
		return nil, Problems{{"", "The file is larger than 1 MiB."}}
	}
	body := strings.TrimPrefix(raw, "\xEF\xBB\xBF")
	value, err := apiwrite.Decode([]byte(body))
	if err != nil {
		return nil, Problems{{"", "Invalid JSON: " + JSONError(body, err) + "."}}
	}
	if !isObject(value) {
		return nil, Problems{{"", "The file must contain a JSON object."}}
	}
	p := &parser{}
	data := withoutExtensions(value)
	p.keys(data, "", "$schema", "version", "minimum_coolify_version", "project", "resources", "environments", "moved", "unmanage")
	p.version(data)
	if project, ok := get(data, "project").(string); has(data, "project") && (!ok || project == "") {
		p.add("project", "Use the project name as text.")
	}
	resources := p.resources(get(data, "resources"), "resources", false)
	environments := apiwrite.M()
	if !template || has(data, "environments") {
		environments = p.environments(get(data, "environments"))
	}
	doc := &Document{resources: resources, environments: environments, hash: hash(raw)}
	doc.moved = p.moved(get(data, "moved"), resources)
	doc.unmanage = p.unmanage(get(data, "unmanage"), resources)
	if len(p.Problems) > 0 {
		return nil, p.Problems
	}
	return doc, nil
}

// JSONError is json_last_error_msg().
func JSONError(body string, err error) string {
	switch {
	case strings.Contains(err.Error(), "nesting"):
		return "Maximum stack depth exceeded"
	case !utf8.ValidString(body):
		return "Malformed UTF-8 characters, possibly incorrectly encoded"
	case strings.Contains(err.Error(), "surrogate"):
		return "Single unpaired high surrogate in Unicode escape"
	}
	quoted, escaped := false, false
	for _, c := range []byte(body) {
		switch {
		case quoted && c < 0x20:
			return "Control character error, possibly incorrectly encoded"
		case escaped:
			escaped = false
		case c == '\\':
			escaped = quoted
		case c == '"':
			quoted = !quoted
		}
	}
	return "Syntax error"
}

// withoutExtensions removes the keys that start with "x-" at every level.
func withoutExtensions(value any) any {
	if list, ok := value.([]any); ok {
		out := make([]any, len(list))
		for i, item := range list {
			out[i] = withoutExtensions(item)
		}
		return out
	}
	if !isArray(value) {
		return value
	}
	out := apiwrite.M()
	for _, e := range entries(value) {
		if !strings.HasPrefix(e.key, "x-") {
			out.Set(e.key, withoutExtensions(e.value))
		}
	}
	return out
}

type parser struct{ Problems }

func join(base, key string) string {
	if base == "" {
		return key
	}
	return base + "." + key
}

func (p *parser) keys(data any, base string, allowed ...string) {
	for _, e := range entries(data) {
		if !slices.Contains(allowed, e.key) {
			p.add(join(base, e.key), "Unknown key.")
		}
	}
}

func (p *parser) version(data any) {
	if !has(data, "version") {
		p.add("version", `Add "version": 1.`)
		return
	}
	if get(data, "version") != int64(formatVersion) {
		p.add("version", "This Coolify version reads format version 1 only.")
	}
	minimum := get(data, "minimum_coolify_version")
	if minimum == nil {
		return
	}
	wanted, ok := minimum.(string)
	if !ok || !minimumVersion.MatchString(wanted) {
		p.add("minimum_coolify_version", `Use a version like "4.7.0".`)
		return
	}
	current := config.Get().Version
	if phpvalue.CompareVersions(strings.TrimLeft(current, "v"), wanted) < 0 {
		p.add("minimum_coolify_version", "This file needs Coolify %s or newer. This instance runs %s.", wanted, current)
	}
}

func (p *parser) resources(value any, base string, override bool) *apiwrite.Map {
	if value == nil && override {
		return apiwrite.M()
	}
	if !isObject(value) {
		p.add(base, "Use an object of resources.")
		return apiwrite.M()
	}
	for _, e := range entries(value) {
		path := join(base, e.key)
		switch {
		case !resourceKey.MatchString(e.key):
			p.add(path, "A resource key uses lowercase letters, digits, and hyphens, starts with a letter, and has at most 63 characters.")
		case !isObject(e.value):
			p.add(path, "Use an object.")
		default:
			p.resource(e.value, path, override)
		}
	}
	return asMap(value)
}

func (p *parser) resource(resource any, path string, override bool) {
	if kind, _ := get(resource, "type").(string); (has(resource, "type") || !override) && !slices.Contains(types, kind) {
		p.add(path+".type", "Use one of: "+strings.Join(types, ", ")+".")
	}
	if _, ok := get(resource, "enabled").(bool); has(resource, "enabled") && (!override || !ok) {
		message := `Use "enabled" only in an environment override.`
		if override {
			message = "Use true or false."
		}
		p.add(path+".enabled", message)
	}
	env := get(resource, "env")
	if env == nil {
		return
	}
	if !isObject(env) {
		p.add(path+".env", "Use an object of variables.")
		return
	}
	for _, e := range entries(env) {
		p.variable(e.key, e.value, path+".env."+e.key, override, true)
	}
}

func (p *parser) variable(name string, value any, path string, allowNull, allowPreview bool) {
	if !variableName.MatchString(name) {
		p.add(path, "A variable name uses letters, digits, and underscores, and does not start with a digit.")
		return
	}
	if value == nil && allowNull {
		return
	}
	if !isObject(value) {
		p.add(path, "Use an object with one of: value, required, generate, ref.")
		return
	}
	allowed := envKeys
	if allowPreview {
		allowed = append(slices.Clone(envKeys), "preview")
	}
	p.keys(value, path, allowed...)
	var forms []string
	for _, form := range envForms {
		if has(value, form) {
			forms = append(forms, form)
		}
	}
	if len(forms) != 1 {
		p.add(path, "Use exactly one of: value, required, generate, ref.")
		return
	}
	form := forms[0]
	set := get(value, form)
	written, isText := set.(string)
	switch {
	case form == "value" && !isText:
		p.add(path, `Use text for "value".`)
	case form == "required" && set != true:
		p.add(path, `Use "required": true.`)
	case form == "generate" && !slices.Contains(generateKinds, written):
		p.add(path+".generate", "Use one of: "+strings.Join(generateKinds, ", ")+".")
	case form == "ref" && !referenceName.MatchString(written):
		p.add(path+".ref", "Use team.X, project.X, environment.X, server.X, vault.X, vault.<source>.X, or resource.<key>.internal_url|host|port.")
	}
	if has(value, "length") {
		length, ok := get(value, "length").(int64)
		if kind := get(value, "generate"); kind != "password" && kind != "base64" || !ok || length < 8 || length > 256 {
			p.add(path+".length", `Use a length from 8 to 256 with "generate": "password" or "base64".`)
		}
	}
	if rotation, ok := get(value, "rotation").(int64); has(value, "rotation") && (form != "generate" || !ok || rotation < 0) {
		p.add(path+".rotation", `Use a whole number of 0 or more with "generate".`)
	}
	for _, flag := range envFlags {
		if _, ok := get(value, flag).(bool); has(value, flag) && !ok {
			p.add(path+"."+flag, "Use true or false.")
		}
	}
	if containers := get(value, "containers"); has(value, "containers") && (!isList(containers) || slices.ContainsFunc(entries(containers), func(e entry) bool {
		name, ok := e.value.(string)
		return !ok || !containerName.MatchString(name)
	})) {
		p.add(path+".containers", "Use a list of Docker Compose service names.")
	}
	if allowPreview && has(value, "preview") {
		p.variable(name, get(value, "preview"), path+".preview", false, false)
	}
}

func (p *parser) environments(value any) *apiwrite.Map {
	if !isObject(value) || isEmpty(value) {
		p.add("environments", `Add at least one environment, for example "production": {"branch": "main"}.`)
		return apiwrite.M()
	}
	branches := map[string]string{}
	for _, e := range entries(value) {
		path := "environments." + e.key
		if isNumber(e.key) || apiwrite.Trim(e.key) == "" {
			p.add(path, "Use the environment name as the key.")
			continue
		}
		if !isObject(e.value) {
			p.add(path, "Use an object.")
			continue
		}
		p.keys(e.value, path, "branch", "resources", "import")
		branch, _ := get(e.value, "branch").(string)
		if owner, taken := branches[branch]; apiwrite.Trim(branch) == "" {
			p.add(path+".branch", "Add the git branch of this environment.")
		} else if taken {
			p.add(path+".branch", `Branch "%s" already belongs to environment "%s".`, branch, owner)
		} else {
			branches[branch] = e.key
		}
		p.resources(get(e.value, "resources"), path+".resources", true)
		p.imports(get(e.value, "import"), path+".import")
	}
	return asMap(value)
}

func isKey(value any) bool {
	key, ok := value.(string)
	return ok && resourceKey.MatchString(key)
}

func (p *parser) imports(value any, base string) {
	if value != nil && !isList(value) {
		p.add(base, `Use a list of {"to": "<key>", "uuid": "<uuid>"}.`)
		return
	}
	for _, e := range entries(value) {
		path := base + "." + e.key
		if !isObject(e.value) {
			p.add(path, `Use {"to": "<key>", "uuid": "<uuid>"}.`)
			continue
		}
		p.keys(e.value, path, "to", "uuid")
		if !isKey(get(e.value, "to")) {
			p.add(path+".to", "Use a resource key.")
		}
		if uuid, _ := get(e.value, "uuid").(string); apiwrite.Trim(uuid) == "" {
			p.add(path+".uuid", "Add the UUID of the resource to adopt.")
		}
	}
}

func (p *parser) moved(value any, resources *apiwrite.Map) []entry {
	if value != nil && !isList(value) {
		p.add("moved", `Use a list of {"from": "<old key>", "to": "<new key>"}.`)
		return nil
	}
	for _, e := range entries(value) {
		path := "moved." + e.key
		if !isObject(e.value) {
			p.add(path, `Use {"from": "<old key>", "to": "<new key>"}.`)
			continue
		}
		p.keys(e.value, path, "from", "to")
		for _, side := range []string{"from", "to"} {
			if !isKey(get(e.value, side)) {
				p.add(path+"."+side, "Use a resource key.")
			}
		}
		if from, ok := get(e.value, "from").(string); ok && resources.Has(from) {
			p.add(path+".from", `"%s" is still in resources.`, from)
		}
	}
	return entries(value)
}

func (p *parser) unmanage(value any, resources *apiwrite.Map) []entry {
	if value != nil && !isList(value) {
		p.add("unmanage", "Use a list of resource keys.")
		return nil
	}
	for _, e := range entries(value) {
		if !isKey(e.value) {
			p.add("unmanage."+e.key, "Use a resource key.")
		} else if resources.Has(text(e.value)) {
			p.add("unmanage."+e.key, `"%s" is still in resources.`, text(e.value))
		}
	}
	return entries(value)
}
