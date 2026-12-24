package compose

import (
	"slices"
	"strings"

	"app/internal/compose/php"
)

// Assignment is one variable that a Compose service sets, in extractHardcodedEnvironmentVariables().
type Assignment struct {
	Key string
	// Value is nil for a variable without a value. It can be a number or a boolean.
	Value         any
	Comment       string
	Service       string
	IsPassthrough bool
}

// Assignments is extractHardcodedEnvironmentVariables(): the variables of all services in the order of the file. A file
// that is not valid YAML has none.
func Assignments(source string) (list []Assignment, err error) {
	defer recoverError(&err)
	if php.Blank(source) {
		return nil, nil
	}
	document, parseErr := ParseDocument(source)
	if parseErr != nil {
		return nil, nil
	}
	services, ok := get(document, "services").(*php.Array)
	if !ok {
		return nil, nil
	}
	comments := environmentComments(source)
	for _, name := range services.Keys() {
		environment := collect(get(services.Get(name), "environment"))
		passthrough := passthroughKeys(environment)
		values := keyValues(environment)
		for _, key := range values.StringKeys() {
			list = append(list, Assignment{Key: key, Value: values.Get(key), Comment: comments[key], Service: php.String(name), IsPassthrough: slices.Contains(passthrough, key)})
		}
	}
	return list, nil
}

// passthroughKeys is extractDockerComposePassthroughKeys(): the variables that a service takes from the .env file.
func passthroughKeys(environment *php.Array) []string {
	var keys []string
	for _, key := range environment.Keys() {
		value := environment.Get(key)
		name := ""
		if !php.IsNumeric(key) {
			if value == nil {
				name = php.String(key)
			}
		} else if text, ok := value.(string); ok && !strings.Contains(text, "=") {
			name = text
		}
		if php.Truthy(name) {
			keys = append(keys, name)
		}
	}
	return keys
}

// VariableInfo tells how a Compose file uses a variable of the .env file.
type VariableInfo struct {
	Services []string
	// Default and Operator are nil when no reference has them.
	Default, Operator *string
	Required          bool
}

// VariableInfoOf is dockerComposeEnvironmentVariableInfo(). It is nil when no service uses the variable.
func VariableInfoOf(source, key string) (*VariableInfo, error) {
	assignments, err := Assignments(source)
	if err != nil {
		return nil, err
	}
	info := &VariableInfo{}
	for _, assignment := range assignments {
		value, isText := assignment.Value.(string)
		if !(assignment.IsPassthrough && assignment.Key == key) && !slices.Contains(referencedVariables(value), key) {
			continue
		}
		if !php.Blank(assignment.Service) && !slices.Contains(info.Services, assignment.Service) {
			info.Services = append(info.Services, assignment.Service)
		}
		if isText {
			info.read(value, key)
		}
	}
	if len(info.Services) == 0 {
		return nil, nil
	}
	return info, nil
}

func (info *VariableInfo) read(value, key string) {
	for offset := 0; ; {
		start := strings.Index(value[offset:], "${")
		if start < 0 {
			return
		}
		start += offset
		offset = start + 2
		if start > 0 && value[start-1] == '$' {
			continue
		}
		reference, ok := balancedBraces(value, start)
		if !ok {
			return
		}
		split, ok := splitOperator(reference.content)
		if !ok || split.variable != key {
			continue
		}
		if info.Operator == nil {
			info.Operator = &split.operator
		}
		if strings.Contains(split.operator, "-") && info.Default == nil {
			info.Default = &split.operand
		}
		info.Required = info.Required || strings.Contains(split.operator, "?")
	}
}

// UsesVariable is isEnvironmentVariableUsedInDockerCompose(): a service sets the variable, or refers to it as $NAME.
func UsesVariable(source, key string) bool {
	document, err := ParseDocument(source)
	if err != nil || php.Blank(source) {
		return false
	}
	services, _ := get(document, "services").(*php.Array)
	for _, name := range services.Keys() {
		environment, ok := get(services.Get(name), "environment").(*php.Array)
		if !ok {
			continue
		}
		for _, variable := range environment.Keys() {
			value, isText := environment.Get(variable).(string)
			if variable == any(key) || isText && strings.Contains(value, "$"+key) {
				return true
			}
		}
	}
	return false
}

// EndpointVariables is Service::endpointVariableKeys(): the variables with the URLs that the Domains page edits.
func EndpointVariables(s *Service) (keys []string, err error) {
	defer recoverError(&err)
	p := newServiceParser(s)
	for _, part := range s.applications() {
		for _, e := range p.endpoints(part) {
			if !slices.Contains(keys, e.variable) {
				keys = append(keys, e.variable)
			}
		}
	}
	return keys, nil
}

// DirectReference is the variable of a value that is one reference and nothing else, for example "$KEY" or
// "${KEY:-default}". It is empty for any other value.
func DirectReference(value string) string {
	if name, ok := strings.CutPrefix(value, "$"); ok && name != "" && nameLength(name) == len(strings.TrimSuffix(name, "\n")) && nameLength(name) > 0 {
		return name[:nameLength(name)]
	}
	reference, ok := balancedBraces(value, 0)
	if !ok || strings.IndexByte(value, '{') != 1 || reference.end != len(value)-1 {
		return ""
	}
	if split, ok := splitOperator(reference.content); ok {
		return split.variable
	}
	return reference.content
}
