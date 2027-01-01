package envvars

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/phpvalue"
	"app/models"
)

// Line is one variable of a .env text. Value has no quotes, and Comment is the comment after the value.
type Line struct {
	Key, Value string
	Comment    *string
	// Settings are the flags of the "# coolify:" line above the variable.
	Settings *apiwrite.Map
}

var inlineComment = regexp.MustCompile(`[ \t\n\v\f\r]+#`)

// ParseLines is parseEnvFormatToArray(). A repeated key keeps its first place and its last value.
func ParseLines(text string) []Line {
	var lines []Line
	for text := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(text, "#") {
			continue
		}
		key, rest, found := strings.Cut(text, "=")
		if !found {
			continue
		}
		line := Line{Key: key, Settings: apiwrite.M()}
		after := ""
		if rest != "" && (rest[0] == '"' || rest[0] == '\'') {
			line.Value, after, _ = strings.Cut(rest[1:], rest[:1])
		} else {
			line.Value = rest
			if at := inlineComment.FindStringIndex(rest); at != nil {
				line.Value, after = rest[:at[0]], rest[at[0]:]
			}
			line.Value = phpvalue.Trim(line.Value)
		}
		if _, comment, found := strings.Cut(after, "#"); found {
			if comment = phpvalue.Trim(comment); comment != "" {
				line.Comment = &comment
			}
		}
		if i := slices.IndexFunc(lines, func(l Line) bool { return l.Key == key }); i >= 0 {
			lines[i] = line
		} else {
			lines = append(lines, line)
		}
	}
	return lines
}

// InvalidText is the InvalidArgumentException of a developer view that cannot be saved.
type InvalidText string

func (e InvalidText) Error() string { return string(e) }

func invalidText(format string, args ...any) error { return InvalidText(fmt.Sprintf(format, args...)) }

// flags of EnvironmentVariable::DEV_VIEW_FLAG_DEFAULTS, which a "# coolify:" line can set.
var flags = []struct {
	name     string
	fallback bool
}{{"literal", false}, {"buildtime", true}, {"runtime", true}}

// ParseDevView is SyncDevViewEnvironmentVariables::parse() without the check of the container names: parseEnvDevView()
// with normalized keys. The error is an InvalidText.
func ParseDevView(text string, allowContainers bool) ([]Line, error) {
	var names []string
	for _, flag := range flags {
		names = append(names, flag.name)
	}
	lines, err := ParseFlaggedLines(text, names, allowContainers)
	if err != nil {
		return nil, err
	}
	return normalized(lines)
}

// ParseFlaggedLines is parseEnvDevView(). flagNames are the flags that a "# coolify:" line can set. The error is an
// InvalidText.
func ParseFlaggedLines(text string, flagNames []string, allowContainers bool) ([]Line, error) {
	settings := map[string]*apiwrite.Map{}
	var directive *apiwrite.Map
	at := 0
	misplaced := func() error {
		return invalidText(`Line %d: a "# coolify:" line must be directly above a KEY=value line.`, at)
	}
	for i, line := range strings.Split(text, "\n") {
		isKeyLine := !strings.HasPrefix(line, "#") && strings.Contains(line, "=")
		if directive != nil && !isKeyLine {
			return nil, misplaced()
		}
		if isKeyLine {
			found := directive
			if found == nil {
				found = apiwrite.M()
			} else if allowContainers && !found.Has("compose_services") {
				found.Set("compose_services", nil)
			}
			key, _, _ := strings.Cut(line, "=")
			settings[key] = found
			directive = nil
		} else if rest, ok := strings.CutPrefix(line, "# coolify:"); ok {
			at = i + 1
			var err error
			if directive, err = parseFlags(rest, at, flagNames, allowContainers); err != nil {
				return nil, err
			}
		}
	}
	if directive != nil {
		return nil, misplaced()
	}
	lines := ParseLines(text)
	for i := range lines {
		lines[i].Settings = settings[lines[i].Key]
	}
	return lines, nil
}

func parseFlags(text string, line int, allowed []string, allowContainers bool) (*apiwrite.Map, error) {
	list := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(" \t\n\v\f\r\x00", r) })
	if len(list) == 0 {
		return nil, invalidText(`Line %d: the "# coolify:" line has no flags.`, line)
	}
	directive := apiwrite.M()
	for _, flag := range list {
		name, value, found := strings.Cut(flag, "=")
		if !found {
			value = "true"
		}
		if allowContainers && name == "containers" {
			var containers []any
			for container := range strings.SplitSeq(value, ",") {
				if !slices.Contains(containers, any(container)) {
					containers = append(containers, container)
				}
			}
			if value == "true" || slices.Contains(containers, any("")) {
				return nil, invalidText(`Line %d: "containers" needs Compose service names, for example containers=app,db.`, line)
			}
			directive.Set("compose_services", containers)
			continue
		}
		if !slices.Contains(allowed, name) {
			if allowContainers {
				allowed = append(slices.Clone(allowed), "containers")
			}
			return nil, invalidText(`Line %d: unknown flag "%s". Allowed flags: %s.`, line, name, strings.Join(allowed, ", "))
		}
		if value != "true" && value != "false" {
			return nil, invalidText(`Line %d: the value of "%s" must be true or false.`, line, name)
		}
		directive.Set("is_"+name, value == "true")
	}
	return directive, nil
}

func normalized(lines []Line) ([]Line, error) {
	seen := map[string]bool{}
	for i := range lines {
		key, err := NormalizedKey(lines[i].Key)
		if err != nil {
			return nil, err
		}
		if seen[key] {
			return nil, invalidText("Duplicate environment variable key after normalization: %s.", key)
		}
		seen[key], lines[i].Key = true, key
	}
	return lines, nil
}

var keyPattern = regexp.MustCompile(`\A[A-Za-z_][A-Za-z0-9_.]*\z`)

// NormalizedKey is ValidationPatterns::validatedEnvironmentVariableKey(). The error is an InvalidText.
func NormalizedKey(key string) (string, error) {
	if key = phpvalue.StrTrim(key); !ValidKey(key) {
		return "", InvalidText("The key must start with a letter or underscore and may only contain letters, numbers, underscores, and dots.")
	}
	return key, nil
}

// ValidKey is ValidationPatterns::isValidEnvironmentVariableKey().
func ValidKey(key string) bool { return keyPattern.MatchString(key) }

// DevViewValue is formatEnvValueForDevView(). It is false for a value that the developer view cannot show.
func DevViewValue(value string) (string, bool) {
	if strings.Contains(value, "\n") {
		return "", false
	}
	spacedComment := false
	for i := 1; i < len(value); i++ {
		spacedComment = spacedComment || value[i] == '#' && strings.IndexByte(" \t\v\f\r", value[i-1]) >= 0
	}
	switch {
	case !strings.HasPrefix(value, `"`) && !strings.HasPrefix(value, "'") && !spacedComment && value == phpvalue.Trim(value):
		return value, true
	case !strings.Contains(value, "'"):
		return "'" + value + "'", true
	case !strings.Contains(value, `"`):
		return `"` + value + `"`, true
	}
	return "", false
}

// DevViewLine is formatEnvVariableForDevView().
func DevViewLine(u *apiwrite.Unit, variable *models.EnvironmentVariable, canViewValue, withContainers bool) (string, error) {
	key := variable.Key
	switch {
	case !canViewValue:
		return key + "=(Hidden, only admins can view)", nil
	case variable.IsShownOnce:
		return key + "=(Locked Secret, delete and add again to change)", nil
	case variable.IsMultiline:
		return key + "=(Multiline environment variable, edit in normal view)", nil
	}
	stored, err := Value(u, variable)
	if err != nil {
		return "", err
	}
	value, ok := DevViewValue(phpvalue.OrEmpty(stored))
	if !ok {
		return key + "=(Value cannot be shown in this view, edit in normal view)", nil
	}
	var set []string
	current := map[string]bool{"literal": variable.IsLiteral, "buildtime": variable.IsBuildtime, "runtime": variable.IsRuntime}
	for _, flag := range flags {
		if current[flag.name] == flag.fallback {
			continue
		}
		if flag.fallback {
			set = append(set, flag.name+"=false")
		} else {
			set = append(set, flag.name)
		}
	}
	if services := variable.ComposeServices.Decode(); withContainers && services != nil {
		var names []string
		list, _ := services.([]any)
		for _, name := range list {
			names = append(names, apiwrite.String(name))
		}
		set = append(set, "containers="+strings.Join(names, ","))
	}
	if len(set) == 0 {
		return key + "=" + value, nil
	}
	return "# coolify: " + strings.Join(set, " ") + "\n" + key + "=" + value, nil
}

// FindID gives the variable with this ID, a production or a preview one, or nil.
func (o *Owner) FindID(id int64) (*models.EnvironmentVariable, error) {
	return o.load("resourceable_type=$1 AND resourceable_id=$2 AND id=$3", o.Model.Class, o.ID(), id)
}

// LegacyEscapingChanges is legacyEscapingChangesValue(): the container gets another value than the page shows.
func (o *Owner) LegacyEscapingChanges(variable *models.EnvironmentVariable) (bool, error) {
	if exact, err := o.UsesExactEscaping(variable); err != nil || exact {
		return false, err
	}
	stored, err := Value(o.unit, variable)
	if err != nil {
		return false, err
	}
	resolved, err := o.Resolve(stored, nil, Everything)
	if err != nil || resolved == nil || php.Blank(*resolved) || compose.HasRemoteSecret(*resolved) {
		return false, err
	}
	value, stack := *resolved, o.isService() || o.isApplication()
	switch {
	case variable.Key == "REDIS_PASSWORD" && slices.Contains([]string{"standalone_redis", "standalone_keydb", "standalone_dragonfly"}, o.Model.Type) && strings.Contains(value, "$"):
		return true, nil
	case isJSONDocument(value):
		return strings.Contains(value, "$") || !o.isApplication() && strings.Contains(value, "\n"), nil
	case isQuoted(variable):
		return !stack, nil
	}
	return legacyEscapes.Replace(value) != value || stack && strings.Contains(value, " #"), nil
}
