package envvars

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/cryptreader"
	"app/models"
)

var (
	// reference is SHARED_VARIABLE_REFERENCE_PATTERN.
	reference     = regexp.MustCompile(`\{\{[\s\v]*(\w+)\.([^{}\s\v]+)[\s\v]*\}\}`)
	onlyReference = regexp.MustCompile(`(?s)^\{\{[\s\v]*(?:team|project|environment|server)\..*\}\}$`)
	sharedTypes   = []string{"team", "project", "environment", "server"}
)

// WithoutEdgeLineBreaks removes the outer line breaks of a value with one line.
func WithoutEdgeLineBreaks(value string) string {
	trimmed := strings.Trim(value, "\r\n")
	if strings.Contains(trimmed, "\n") {
		return value
	}
	return trimmed
}

// Value is $variable->value. It is nil for no value.
func Value(u *apiwrite.Unit, variable *models.EnvironmentVariable) (*string, error) {
	if variable.Value == nil {
		return nil, nil
	}
	return decrypt(u, string(*variable.Value))
}

// RecordValue is Value for a record.
func RecordValue(u *apiwrite.Unit, variable *apiwrite.Record) (*string, error) {
	return decrypt(u, variable.Raw("value"))
}

func decrypt(u *apiwrite.Unit, raw any) (*string, error) {
	if !apiwrite.Bool(raw) {
		return nil, nil
	}
	text, err := cryptreader.SerializedString(u.Crypt, apiwrite.String(raw))
	if err != nil {
		return nil, err
	}
	text = WithoutEdgeLineBreaks(text)
	return &text, nil
}

func encrypt(u *apiwrite.Unit, value any) any {
	if value == nil {
		return nil
	}
	text := WithoutEdgeLineBreaks(apiwrite.String(value))
	return u.Crypt.EncryptString("s:" + strconv.Itoa(len(text)) + `:"` + text + `";`)
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func isShared(value *string) bool {
	return value != nil && onlyReference.MatchString(php.TrimSpace(*value))
}

// Reveal decides which shared variables a value may contain. A reference that it refuses stays text.
type Reveal func(shared *models.SharedEnvironmentVariable) (bool, error)

// Everything is for a value that goes into a container.
func Everything(*models.SharedEnvironmentVariable) (bool, error) { return true, nil }

// ReadableBy is for a value that the user sees. It refuses locked variables, and variables that the
// user cannot read.
func (o *Owner) ReadableBy(p *access.Principal) Reveal {
	return func(shared *models.SharedEnvironmentVariable) (bool, error) {
		return !shared.IsShownOnce && p != nil && o.canRead(p, shared.Type), nil
	}
}

// canRead is viewSensitive of SharedEnvironmentVariablePolicy in the scopes of this resource.
func (o *Owner) canRead(p *access.Principal, kind string) bool {
	switch kind {
	case "project":
		return p.Allows("read:sensitive", o.ProjectUUID, "", "")
	case "environment":
		return p.Allows("read:sensitive", o.ProjectUUID, o.EnvironmentUUID, "")
	}
	return p.Admin && p.TeamID == o.Team && p.Allows("read:sensitive", "", "", "")
}

// Resolve replaces the references to shared variables. server replaces the server of the resource,
// for example for an additional destination.
func (o *Owner) Resolve(value *string, server *int64, reveal Reveal) (*string, error) {
	if value == nil || *value == "" {
		return value, nil
	}
	if server == nil {
		server = o.Server
	}
	text := WithoutEdgeLineBreaks(*value)
	for _, match := range reference.FindAllStringSubmatch(text, -1) {
		var scope int64
		switch match[1] {
		case "team":
			scope = o.Team
		case "project":
			scope = o.Project
		case "environment":
			scope = o.Environment
		case "server":
			if server == nil {
				continue
			}
			scope = *server
		default:
			continue
		}
		found, err := models.List[models.SharedEnvironmentVariable](o.unit.Ctx, "id", "type=$1 AND key=$2 AND team_id=$3 AND "+match[1]+"_id=$4", match[1], match[2], o.Team, scope)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			continue
		}
		if ok, err := reveal(found[0]); err != nil {
			return nil, err
		} else if !ok {
			continue
		}
		secret, err := found[0].Value.Open(o.unit.Crypt)
		if err != nil {
			return nil, err
		}
		text = strings.ReplaceAll(text, match[0], secret)
	}
	return &text, nil
}

func sharedValue(u *apiwrite.Unit, shared *apiwrite.Record) (*string, error) {
	raw := shared.Raw("value")
	if raw == nil {
		return nil, nil
	}
	text, err := cryptreader.String(u.Crypt, apiwrite.String(raw))
	return &text, err
}

// RealValue is $variable->real_value: the value that the container gets. With ReadableBy it is
// displayRealValue().
func (o *Owner) RealValue(variable *models.EnvironmentVariable, reveal Reveal) (*string, error) {
	value, err := Value(o.unit, variable)
	if err != nil {
		return nil, err
	}
	resolved, err := o.Resolve(value, nil, reveal)
	if err != nil || resolved == nil || !variable.UsesLegacyEscaping {
		return resolved, err
	}
	exact, err := o.UsesExactEscaping(variable)
	if err != nil || exact {
		return resolved, err
	}
	text := LegacyEscaped(variable, *resolved)
	return &text, nil
}

// ResolvedWithServer is getResolvedValueWithServer(). It always uses the old escaping.
func (o *Owner) ResolvedWithServer(variable *models.EnvironmentVariable, server *int64) (string, error) {
	value, err := Value(o.unit, variable)
	if err != nil {
		return "", err
	}
	resolved, err := o.Resolve(value, server, Everything)
	return LegacyEscaped(variable, deref(resolved)), err
}

func isJSONDocument(value string) bool {
	return (strings.HasPrefix(value, "{") || strings.HasPrefix(value, "[")) && php.ValidJSON(value)
}

func isQuoted(variable *models.EnvironmentVariable) bool {
	return variable.IsLiteral || variable.IsMultiline
}

var legacyEscapes = strings.NewReplacer(`\`, `\\`, "\r", `\r`, "\t", `\t`, "\x00", `\0`, `"`, `\"`, "'", `\'`)

// LegacyEscaped is the escaping before exact escaping: legacyFormatEnvironmentVariableValue().
func LegacyEscaped(variable *models.EnvironmentVariable, value string) string {
	switch {
	case isJSONDocument(value):
		return value
	case isQuoted(variable):
		return "'" + value + "'"
	}
	return legacyEscapes.Replace(value)
}

// UsesExactEscaping is HasSecretManager::useExactEscaping().
func (o *Owner) UsesExactEscaping(variable *models.EnvironmentVariable) (bool, error) {
	if !variable.UsesLegacyEscaping {
		return true, nil
	}
	value, err := Value(o.unit, variable)
	if err != nil {
		return false, err
	}
	if text := deref(value); !strings.Contains(text, "\n") && text != php.TrimSpace(text) {
		return true, nil
	}
	if !o.isService() && !o.isApplication() {
		return false, nil
	}
	resolved, err := o.Resolve(value, nil, Everything)
	if err != nil {
		return false, err
	}
	if resolved != nil && legacyLineIsUnreadable(variable, *resolved) {
		return true, nil
	}
	if o.isApplication() {
		if o.Text("build_pack") != "dockercompose" {
			return false, nil
		}
		settings, err := o.applicationSettings()
		if err != nil || settings != nil && settings.IsRawComposeDeploymentEnabled {
			return false, err
		}
	}
	return slices.Contains(compose.StoredValueKeys(o.Text("docker_compose_raw")), variable.Key), nil
}

// legacyLineIsUnreadable is legacyEnvFileLineIsUnreadable(): Docker Compose cannot read the old line.
func legacyLineIsUnreadable(variable *models.EnvironmentVariable, value string) bool {
	switch {
	case isJSONDocument(value):
		return strings.Contains(value, "\n")
	case isQuoted(variable):
		return strings.Contains(value, "'")
	}
	return strings.Contains(php.TrimRight(value), "\n")
}

// HasSameValue is hasSameValueAs().
func (o *Owner) HasSameValue(a, b *models.EnvironmentVariable) (bool, error) {
	left, err := Value(o.unit, a)
	if err != nil {
		return false, err
	}
	right, err := Value(o.unit, b)
	if err != nil || same(left, right) {
		return err == nil, err
	}
	if left, err = o.Resolve(left, nil, Everything); err != nil {
		return false, err
	}
	right, err = o.Resolve(right, nil, Everything)
	return err == nil && same(left, right), err
}

func same(a, b *string) bool { return (a == nil) == (b == nil) && deref(a) == deref(b) }

// ReferencedValue is resolveReferencedValue(): the value of the variable that "$NAME" or "${NAME}" names.
func (o *Owner) ReferencedValue(variable *models.EnvironmentVariable) (*string, error) {
	value, err := Value(o.unit, variable)
	if err != nil || value == nil || variable.IsLiteral || php.Blank(*value) || !strings.HasPrefix(*value, "$") {
		return value, err
	}
	found, err := o.load("resourceable_type=$1 AND resourceable_id=$2 AND is_preview=$3 AND NOT is_shown_once AND key=$4",
		o.Model.Class, o.ID(), variable.IsPreview, strings.Trim((*value)[1:], "{}"))
	if err != nil || found == nil {
		return value, err
	}
	other, err := Value(o.unit, found)
	if err != nil || other == nil {
		return value, err
	}
	return other, nil
}

// IsShared is $variable->is_shared: the value is only references to shared variables.
func IsShared(u *apiwrite.Unit, variable *models.EnvironmentVariable) (bool, error) {
	value, err := Value(u, variable)
	return isShared(value), err
}
