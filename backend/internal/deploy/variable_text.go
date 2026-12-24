package deploy

import (
	"fmt"
	"regexp"
	"strings"

	"app/internal/phpvalue"
)

var (
	// validKeyPattern is ENVIRONMENT_VARIABLE_KEY_PATTERN.
	validKeyPattern  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*$`)
	shellKeyPattern  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	legacyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

func validKey(key string) bool { return validKeyPattern.MatchString(key) }

// shownKey is displayShellEnvironmentVariableKey(): the name without characters that break the log.
func shownKey(key string) string {
	var b strings.Builder
	for i := range len(key) {
		switch c := key[i]; {
		case c == 0:
			b.WriteString(`\0`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\t':
			b.WriteString(`\t`)
		case c < 0x20 || c == 0x7F:
			fmt.Fprintf(&b, `\x%02X`, c)
		default:
			b.WriteByte(c)
		}
	}
	text := b.String()
	if text == "" {
		return "(empty)"
	}
	if short := phpvalue.Limit(text, 80); short != text {
		return short + "..."
	}
	return text
}

// suggestedKey replaces each byte that a name cannot have.
func suggestedKey(key string) string {
	out := []byte(key)
	for i, c := range out {
		if c != '_' && (c < '0' || c > '9') && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
			out[i] = '_'
		}
	}
	if len(out) > 0 && out[0] >= '0' && out[0] <= '9' {
		return "_" + string(out)
	}
	return string(out)
}

// bashQuoted is escapeBashEnvValue() and escapeShellValue().
func bashQuoted(value string) string { return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'" }

var dotenvEscapes = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

// composeQuoted is escapeComposeEnvFileValue(): a value for an .env file that Docker Compose reads.
func composeQuoted(value string, interpolate bool) string {
	value = dotenvEscapes.Replace(value)
	if !interpolate {
		value = strings.ReplaceAll(value, "$", `\$`)
	}
	return `"` + value + `"`
}

var (
	bashEscapes   = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`")
	bashReference = regexp.MustCompile(`^\$\{[a-zA-Z_][a-zA-Z0-9_]*\}`)
	bashDefault   = regexp.MustCompile(`^\$\{[a-zA-Z_][a-zA-Z0-9_]*:?[-+?]`)
)

// bashDoubleQuoted is escapeBashDoubleQuoted(): Bash replaces $VAR and ${VAR}, and nothing else in the value.
func bashDoubleQuoted(value string) string {
	value = bashEscapes.Replace(value)
	var b strings.Builder
	b.WriteByte('"')
	for i := range len(value) {
		if value[i] == '$' && !isBashReference(value[i:]) {
			b.WriteByte('\\')
		}
		b.WriteByte(value[i])
	}
	b.WriteByte('"')
	return b.String()
}

func isBashName(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

// isBashReference tells if a text that starts with "$" starts with $VAR, $0, ${VAR}, or ${VAR:-word} with a plain word.
// Bash runs commands in every other form.
func isBashReference(text string) bool {
	if len(text) > 1 && isBashName(text[1]) || bashReference.MatchString(text) {
		return true
	}
	for i := len(bashDefault.FindString(text)); i > 0 && i < len(text); {
		next := byte(0)
		if i+1 < len(text) {
			next = text[i+1]
		}
		switch text[i] {
		case '}':
			return true
		case '\\', '\'', '{':
			return false
		case '<', '>':
			if next == '(' {
				return false
			}
			i++
		case '$':
			if n := len(bashReference.FindString(text[i:])); n > 0 {
				i += n
			} else if isBashName(next) {
				i += 2
			} else {
				return false
			}
		default:
			i++
		}
	}
	return false
}
