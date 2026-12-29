package compose

import (
	"regexp"
	"strings"
)

const namePattern = `[A-Za-z_][A-Za-z0-9_]*`

func isNameStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isNameByte(c byte) bool { return isNameStart(c) || (c >= '0' && c <= '9') }

func nameLength(s string) int {
	if s == "" || !isNameStart(s[0]) {
		return 0
	}
	n := 1
	for n < len(s) && isNameByte(s[n]) {
		n++
	}
	return n
}

// variableReference is "${NAME}", "${NAME-default}" or "${NAME:-default}" with nested defaults.
type variableReference struct {
	text       string // the whole reference
	name       string
	fallback   string
	hasDefault bool
}

// readVariable matches COMPOSE_VOLUME_VARIABLE_PATTERN at the start of s.
func readVariable(s string) (variableReference, bool) {
	var reference variableReference
	if !strings.HasPrefix(s, "${") {
		return reference, false
	}
	n := nameLength(s[2:])
	if n == 0 {
		return reference, false
	}
	reference.name = s[2 : 2+n]
	i := 2 + n
	rest := strings.TrimPrefix(s[i:], ":")
	if strings.HasPrefix(rest, "-") {
		start := len(s) - len(rest) + 1
		i = start
		for i < len(s) && s[i] != '{' && s[i] != '}' {
			if strings.HasPrefix(s[i:], "${") {
				nested, ok := readVariable(s[i:])
				if !ok {
					return reference, false
				}
				i += len(nested.text)
				continue
			}
			i++
		}
		reference.hasDefault = true
		reference.fallback = s[start:i]
	}
	if i >= len(s) || s[i] != '}' {
		return reference, false
	}
	reference.text = s[:i+1]
	return reference, true
}

// replaceReferences calls replace for each outermost reference.
func replaceReferences(s string, replace func(variableReference) string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if reference, ok := readVariable(s[i:]); ok {
			b.WriteString(replace(reference))
			i += len(reference.text)
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// resolveVariables is resolveComposeVolumeVariables(). A variable without a
// value and a default stays in the text.
func resolveVariables(s string, values map[string]string, keepEmptyDefault bool) string {
	return replaceReferences(s, func(reference variableReference) string {
		if value := values[reference.name]; value != "" {
			return value
		}
		fallback := resolveVariables(reference.fallback, values, keepEmptyDefault)
		if fallback != "" || (reference.hasDefault && keepEmptyDefault) {
			return fallback
		}
		return "${" + reference.name + "}"
	})
}

// braces is the result of extractBalancedBraceContent(). end is the position of the closing brace.
type braces struct {
	content string
	end     int
}

func balancedBraces(s string, start int) (braces, bool) {
	if start >= len(s) {
		return braces{}, false
	}
	open := strings.IndexByte(s[start:], '{')
	if open < 0 {
		return braces{}, false
	}
	open += start
	depth := 1
	for i := open + 1; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return braces{content: s[open+1 : i], end: i}, true
			}
		}
	}
	return braces{}, false
}

// operation is the result of splitOnOperatorOutsideNested().
type operation struct {
	variable, operator, operand string
}

func splitOperator(content string) (operation, bool) {
	depth := 0
	for i := range len(content) {
		switch content[i] {
		case '{':
			depth++
		case '}':
			depth--
		default:
			if depth != 0 {
				continue
			}
			for _, operator := range []string{":-", "-", ":?", "?", ":+", "+"} {
				if strings.HasPrefix(content[i:], operator) {
					return operation{content[:i], operator, content[i+len(operator):]}, true
				}
			}
		}
	}
	return operation{}, false
}

// variableName is replaceVariables(): the text inside "${...}", "{...}" or after "$".
func variableName(s string) string {
	switch {
	case strings.HasPrefix(s, "${"):
		if result, ok := balancedBraces(s, 0); ok {
			return result.content
		}
		s = strings.Replace(before(s, "}"), "$", "", 1)
		return strings.Replace(s, "{", "", 1)
	case strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}"):
		return strings.TrimSuffix(s[1:], "}")
	case strings.HasPrefix(s, "{"):
		if result, ok := balancedBraces(s, 0); ok {
			return result.content
		}
		return before(s[1:], "}")
	}
	return strings.TrimPrefix(s, "$")
}

// magicNames returns the SERVICE_ variables in a value. PHP matches bytes, so every byte above 0x7f is part of a name.
func magicNames(value string) []string {
	isStart := func(c byte) bool { return isNameStart(c) || c >= 0x80 }
	var names []string
	for i := 0; i < len(value); {
		if value[i] != '$' {
			i++
			continue
		}
		start := i + 1
		if start < len(value) && value[start] == '{' {
			start++
		}
		if start >= len(value) || !isStart(value[start]) {
			i++
			continue
		}
		end := start + 1
		for end < len(value) && (isStart(value[end]) || (value[end] >= '0' && value[end] <= '9')) {
			end++
		}
		if name := value[start:end]; strings.HasPrefix(name, "SERVICE_") {
			names = append(names, name)
		}
		i = end
	}
	return names
}

// referencedVariables is extractDockerComposeEnvironmentVariableReferences().
// It returns the names in braces first. "$$" escapes a reference.
func referencedVariables(value string) []string {
	var braced, bare []string
	for i := range len(value) {
		if value[i] != '$' || (i > 0 && value[i-1] == '$') || i+1 >= len(value) {
			continue
		}
		if value[i+1] == '{' {
			if n := nameLength(value[i+2:]); n > 0 {
				braced = append(braced, value[i+2:i+2+n])
			}
		} else if n := nameLength(value[i+1:]); n > 0 {
			bare = append(bare, value[i+1:i+1+n])
		}
	}
	return unique(append(braced, bare...))
}

func unique(values []string) []string {
	seen := make(map[string]bool, len(values))
	var result []string
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}

// isRequiredIn is dockerComposeEnvironmentVariableIsRequired().
func isRequiredIn(document *string, key string) bool {
	if blank(document) {
		return false
	}
	pattern := regexp.MustCompile(`(?:^|[^$])\$\{` + regexp.QuoteMeta(key) + `(?::\?|\?)`)
	return pattern.MatchString(*document)
}

// bareReferenceDefault is dockerComposeBareReferenceDefault(): the default of
// "$KEY" when all other references to KEY agree on one.
func bareReferenceDefault(document, key string) string {
	if !hasBareReference(document, key) {
		return ""
	}
	defaults := make(map[string]bool)
	var last string
	for i := 0; ; {
		position := strings.Index(document[i:], "${"+key)
		if position < 0 {
			break
		}
		position += i
		i = position + 2
		if position > 0 && document[position-1] == '$' {
			continue
		}
		reference, ok := balancedBraces(document, position)
		if !ok {
			continue
		}
		split, ok := splitOperator(reference.content)
		if !ok || split.variable != key {
			continue
		}
		if strings.Contains(split.operator, "?") {
			return ""
		}
		if strings.Contains(split.operator, "+") {
			continue
		}
		last = split.operand
		defaults[last] = true
	}
	if len(defaults) != 1 {
		return ""
	}
	return last
}

func hasBareReference(document, key string) bool {
	for i := range len(document) {
		if document[i] != '$' || (i > 0 && document[i-1] == '$') {
			continue
		}
		rest := document[i+1:]
		if strings.HasPrefix(rest, "{"+key+"}") {
			return true
		}
		if tail, ok := strings.CutPrefix(rest, key); ok && (tail == "" || !isNameByte(tail[0])) {
			return true
		}
	}
	return false
}
