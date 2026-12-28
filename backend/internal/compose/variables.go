package compose

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// Variable is an EnvironmentVariable.
type Variable struct {
	ID                 int
	Key                string
	Value              *string
	Comment            *string
	IsPreview          bool
	IsRequired         bool
	IsShared           bool
	IsShownOnce        bool
	IsLiteral          bool
	IsMultiline        bool
	IsRuntime          bool
	IsBuildtime        bool
	IsProductionCopy   bool // is_production_value_copy
	PreserveNull       bool // preserve_compose_null
	UsesLegacyEscaping bool
	Services           []string // compose_services
}

var (
	variableKey     = regexp.MustCompile(`\A[A-Za-z_][A-Za-z0-9_.]*\z`)
	sharedReference = regexp.MustCompile(`\{\{[\s\v]*(\w+)\.([^{}\s\v]+)[\s\v]*\}\}`)
	onlyShared      = regexp.MustCompile(`(?s)^\{\{[\s\v]*(?:team|project|environment|server)\..*\}\}\n?$`)
	remoteReference = regexp.MustCompile(`\{\{[\s\v]*vault\.(?:([a-z0-9][a-z0-9_-]{0,62})\.)?([A-Za-z0-9_]+)[\s\v]*\}\}`)
)

func (r *Resource) variables(preview bool) []*Variable {
	var rows []*Variable
	for _, variable := range r.Variables {
		if variable.IsPreview == preview {
			rows = append(rows, variable)
		}
	}
	return rows
}

func (r *Resource) variable(key string, preview bool) *Variable {
	for _, variable := range r.Variables {
		if variable.IsPreview == preview && variable.Key == key {
			return variable
		}
	}
	return nil
}

// WithoutEdgeLineBreaks removes the outer line breaks of a value with one line, as the get accessor of a variable does.
func WithoutEdgeLineBreaks(value string) string {
	trimmed := strings.Trim(value, "\r\n")
	if strings.Contains(trimmed, "\n") {
		return value
	}
	return trimmed
}

// newVariable holds the attributes of a variable that the parser adds.
type newVariable struct {
	value    *string
	comment  *string
	required bool
}

// addVariable is EnvironmentVariable::create() with its model events.
func (p *parser) addVariable(key string, preview bool, attributes newVariable) *Variable {
	key = phpvalue.StrTrim(key)
	if !variableKey.MatchString(key) {
		failAs("InvalidArgumentException", "The key must start with a letter or underscore and may only contain letters, numbers, underscores, and dots.")
	}
	if p.variable(key, preview) != nil {
		failAs("UniqueConstraintViolationException", "Environment variable "+key+" already exists.")
	}
	variable := &Variable{Key: key, IsPreview: preview, IsRuntime: true, IsBuildtime: true, IsRequired: attributes.required, Comment: attributes.comment}
	variable.setValue(attributes.value)
	p.Variables = append(p.Variables, variable)
	p.record(Created, variable)
	if p.application != nil && !preview && p.variable(key, true) == nil &&
		(p.application.BuildPack != "dockercompose" || !isGeneratedMagic(key)) {
		preview := p.application.previewCopy(variable)
		p.Variables = append(p.Variables, preview)
		p.record(CreatedPreviewCopy, preview)
	}
	return variable
}

// previewCopy is the preview variable that Coolify adds with each production variable.
func (a *Application) previewCopy(variable *Variable) *Variable {
	preview := *variable
	preview.IsPreview = true
	preview.Value = ptr("")
	if a.Settings.ProductionValuesInPreviews {
		preview.Value = variable.Value
		preview.IsProductionCopy = !blank(variable.Value)
	}
	preview.IsShared = isSharedValue(preview.Value)
	return &preview
}

func (v *Variable) setValue(value *string) {
	if value != nil {
		if strings.Contains(*value, "\x00") {
			failAs("ValidationException", "The value cannot contain a NUL character.")
		}
		value = ptr(WithoutEdgeLineBreaks(*value))
	}
	v.Value = value
	v.IsShared = isSharedValue(value)
}

func isSharedValue(value *string) bool {
	return !blank(value) && onlyShared.MatchString(phpvalue.Trim(*value))
}

func sameText(a, b *string) bool {
	return (a == nil) == (b == nil) && phpvalue.OrEmpty(a) == phpvalue.OrEmpty(b)
}

// updateValue is update(['value' => ...]) with the model events.
func (p *parser) updateValue(variable *Variable, value *string) {
	old := variable.Value
	variable.setValue(value)
	if sameText(old, variable.Value) && (variable.Value == nil || !p.RotatesKey) {
		return
	}
	if variable.Value != nil {
		variable.PreserveNull = false
	}
	if variable.IsPreview {
		variable.IsProductionCopy = false
	}
	p.record(Updated, variable)
	p.Changes[len(p.Changes)-1].WritesValue = true
	if p.service != nil && isEndpointVariable(variable.Key) {
		for _, part := range p.service.applications() {
			p.applyEndpointVariable(part, variable.Key, phpvalue.OrEmpty(variable.Value))
		}
	}
	if variable.IsShownOnce {
		p.composeForgotten = true
	}
}

func (p *parser) firstOrAdd(key string, attributes newVariable) *Variable {
	if variable := p.variable(key, false); variable != nil {
		return variable
	}
	return p.addVariable(key, false, attributes)
}

// setVariable is updateOrCreate(). Only services write the comment again.
func (p *parser) setVariable(key string, attributes newVariable) {
	variable := p.variable(key, false)
	if variable == nil {
		p.addVariable(key, false, attributes)
		return
	}
	changes := len(p.Changes)
	isCommentChanged := p.service != nil && !sameText(variable.Comment, attributes.comment)
	if p.service != nil {
		variable.Comment = attributes.comment
	}
	p.updateValue(variable, attributes.value)
	if isCommentChanged && len(p.Changes) == changes {
		p.record(Updated, variable)
	}
}

func (r *Resource) deleteVariables(remove func(*Variable) bool) {
	r.Variables = slices.DeleteFunc(r.Variables, func(variable *Variable) bool {
		if !remove(variable) {
			return false
		}
		r.record(Deleted, variable)
		return true
	})
}

func (r *Resource) setRequired(variable *Variable, required bool) {
	if variable.IsRequired != required {
		variable.IsRequired = required
		r.record(Updated, variable)
	}
}

// resolveShared replaces the {{team.KEY}} references that have a value.
func (r *Resource) resolveShared(value string) string {
	for _, reference := range sharedReference.FindAllStringSubmatch(value, -1) {
		for _, shared := range r.Shared {
			if shared.Type == reference[1] && shared.Key == reference[2] {
				value = strings.ReplaceAll(value, reference[0], shared.Value)
				break
			}
		}
	}
	return value
}

// realValue is the value that a deployment uses.
func (p *parser) realValue(variable *Variable) *string {
	if variable.Value == nil || *variable.Value == "" {
		return variable.Value
	}
	value := p.resolveShared(WithoutEdgeLineBreaks(*variable.Value))
	if variable.UsesLegacyEscaping && !p.useExactEscaping(variable, value) {
		value = variable.legacyEscaped(value)
	}
	return &value
}

func (v *Variable) legacyEscaped(value string) string {
	switch {
	case isJSONDocument(value):
		return value
	case v.IsLiteral || v.IsMultiline:
		return "'" + value + "'"
	}
	for _, pair := range [][2]string{{`\`, `\\`}, {"\r", `\r`}, {"\t", `\t`}, {"\x00", `\0`}, {`"`, `\"`}, {"'", `\'`}} {
		value = strings.ReplaceAll(value, pair[0], pair[1])
	}
	return value
}

func isJSONDocument(value string) bool {
	return hasAnyPrefix(value, "{", "[") && php.ValidJSON(value)
}

func (p *parser) useExactEscaping(variable *Variable, resolved string) bool {
	if value := *variable.Value; !strings.Contains(value, "\n") && value != phpvalue.Trim(value) {
		return true
	}
	var unreadable bool // PHP wrote a line that Docker Compose could not read
	switch {
	case isJSONDocument(resolved):
		unreadable = strings.Contains(resolved, "\n")
	case variable.IsLiteral || variable.IsMultiline:
		unreadable = strings.Contains(resolved, "'")
	default:
		unreadable = strings.Contains(phpvalue.TrimRight(resolved), "\n")
	}
	if unreadable {
		return true
	}
	if a := p.application; a != nil && (a.BuildPack != "dockercompose" || a.Settings.RawComposeDeployment) {
		return false
	}
	return slices.Contains(storedValueKeys(p.ComposeRaw), variable.Key)
}

// storedValueKeys is dockerComposeVariablesWithStoredValueBeforeExactEscaping().
func storedValueKeys(source string) []string {
	document, err := ParseDocument(source)
	if err != nil {
		return nil
	}
	var keys []string
	for _, service := range collect(get(document, "services")).Values() {
		environment := keyValues(collect(get(service, "environment")))
		for _, key := range environment.Keys() {
			value, ok := environment.Get(key).(string)
			if !ok || !strings.HasPrefix(value, "$") || variableName(value) == php.String(key) {
				continue
			}
			reference, ok := balancedBraces(value, 0)
			if !ok {
				if name := value[1:]; name != "" && nameLength(name) == len(name) {
					keys = append(keys, name)
				}
				continue
			}
			if split, ok := splitOperator(reference.content); ok {
				keys = append(append(keys, split.variable), referencedVariables(split.operand)...)
			} else {
				keys = append(keys, reference.content)
			}
		}
	}
	return slices.DeleteFunc(keys, func(key string) bool { return strings.HasPrefix(key, "SERVICE_") })
}

// volumeVariables are the variables that Docker Compose reads for this resource.
func (p *parser) volumeVariables(preview bool) []*Variable {
	if p.application == nil {
		return p.Variables
	}
	return slices.DeleteFunc(p.variables(preview), func(variable *Variable) bool {
		if !variable.IsRuntime {
			return true
		}
		switch variable.Key {
		case "NIXPACKS_PHP_ROOT_DIR", "NIXPACKS_PHP_FALLBACK_PATH", "NIXPACKS_SPA_OUTPUT_DIR", "RAILPACK_SKIP_MIGRATIONS":
			return false
		}
		return hasAnyPrefix(variable.Key, "NIXPACKS_", "RAILPACK_")
	})
}

// volumeValues is composeVolumeSourceVariables(): the values that Coolify can put into a volume path.
func (p *parser) volumeValues(preview bool) map[string]string {
	values := make(map[string]string)
	for _, variable := range p.volumeVariables(preview) {
		value := phpvalue.OrEmpty(p.realValue(variable))
		if value == "" || strings.Contains(value, "$") || remoteReference.MatchString(value) {
			delete(values, variable.Key)
			continue
		}
		values[variable.Key] = value
	}
	return values
}

// loadedVariables is the relation property. It keeps the rows of its first use until forgetLoaded.
func (p *parser) loadedVariables() []Variable {
	if p.loaded == nil {
		p.loaded = []Variable{}
		for _, variable := range p.variables(false) {
			p.loaded = append(p.loaded, *variable)
		}
	}
	return p.loaded
}

func (p *parser) hasLoadedVariable(key string) bool {
	return slices.ContainsFunc(p.loadedVariables(), func(variable Variable) bool { return variable.Key == key })
}

// preserveLegacyNulls is preserveLegacyDockerComposeNullAssignments().
func preserveLegacyNulls(environment *php.Array, variables []Variable) {
	for _, variable := range variables {
		if !variable.PreserveNull || variable.Value != nil || !environment.Has(variable.Key) {
			continue
		}
		value := environment.Get(variable.Key)
		if value == nil || value == "$"+variable.Key {
			environment.Set(variable.Key, "")
			continue
		}
		assigned, ok := value.(string)
		if !ok || !strings.HasPrefix(assigned, "${") {
			continue
		}
		reference, ok := balancedBraces(assigned, 0)
		if !ok || reference.end != len(assigned)-1 {
			continue
		}
		name := reference.content
		if split, ok := splitOperator(name); ok {
			name = split.variable
		}
		if name == variable.Key {
			environment.Set(variable.Key, "")
		}
	}
}

// syncRequired is syncDockerComposeEnvironmentVariableRequiredState().
func (p *parser) syncRequired() {
	for _, variable := range p.Variables {
		p.setRequired(variable, !(variable.PreserveNull && variable.Value == nil) && isRequiredIn(&p.ComposeRaw, variable.Key))
	}
}

// fillBareDefaults is fillDockerComposeDefaultsForBareReferences().
func (p *parser) fillBareDefaults(existing map[string]bool) {
	for _, variable := range slices.Clone(p.Variables) {
		if variable.Value != nil || existing[variable.Key] {
			continue
		}
		fallback := bareReferenceDefault(p.ComposeRaw, variable.Key)
		if !blank(&fallback) && !strings.Contains(fallback, "$") {
			p.updateValue(variable, &fallback)
		}
	}
}
