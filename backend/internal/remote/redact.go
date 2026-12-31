package remote

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"app/internal/phpvalue"
)

// Redacted replaces a secret in logs, as the REDACTED constant of PHP.
const Redacted = "<REDACTED>"

const minKnownSecret = 8

var emailAddress = regexp.MustCompile(`[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}`)

var redactPatterns = []struct {
	pattern     *regexp.Regexp
	replacement string
}{
	{regexp.MustCompile(`(?i)((?:Authorization|Proxy-Authorization)\s*:\s*)[^\r\n]+`), "${1}" + Redacted},
	{regexp.MustCompile(`x-access-token:.*?@`), "x-access-token:" + Redacted + "@"},
	{regexp.MustCompile(`oauth2:.*?@`), "oauth2:" + Redacted + "@"},
	{regexp.MustCompile(`(?i)((?:https?|postgres|mysql|mongodb|rediss?|mariadb|ftp|sftp|ssh|amqp|amqps|ldap|ldaps|s3)://[^:\s@/]+:)[^@\s]+(@)`), "${1}" + Redacted + "${2}"},
	{emailAddress, Redacted},
	{regexp.MustCompile(`(?i)Bearer\s+[A-Za-z0-9\-_]+\.[A-Za-z0-9\-_]+\.[A-Za-z0-9\-_]+`), "Bearer " + Redacted},
	{regexp.MustCompile(`(?i)Bearer\s+[^\s,;]+`), "Bearer " + Redacted},
	{regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9.\-_]{36,}`), Redacted},
	{regexp.MustCompile(`\b(?:gl(?:pat|cbt|rt)-[A-Za-z0-9\-_]{20,})\b`), Redacted},
	{regexp.MustCompile(`\b(?:A(?:KIA|BIA|CCA|SIA)[A-Z0-9]{16})\b`), Redacted},
	{regexp.MustCompile(`(?i)(aws_secret_access_key)[=:]\s*['"]?[A-Za-z0-9/+=]{40}['"]?`), "${1}=" + Redacted},
	{regexp.MustCompile(`(?i)(api[_-]?key|apikey|api[_-]?secret|secret[_-]?key)[=:]\s*['"]?[A-Za-z0-9\-_]{16,}['"]?`), "${1}=" + Redacted},
	{regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`), Redacted},
}

var (
	ansiEscape   = regexp.MustCompile(`\x1B(?:[@-Z\-_]|\[[0-?]*[ -/]*[@-~])`)
	controlChar  = regexp.MustCompile(`[\x00-\x08\x0B\x0C\x0E-\x1F\x7F]`)
	sensitiveKey = regexp.MustCompile(`^(?:(?i:(?:[a-z0-9]+[_-])*(?:password|passwd|secret|client_secret|api_key|apikey|access_key|private_key|token|access_token|` +
		`refresh_token|auth_token|cookie|set_cookie|webhook_secret|signing_secret|credential|credentials|connection_string|database_url))|` +
		`[A-Z][A-Z0-9_]*(?:SECRET|PASSWORD|TOKEN|PASSWD|API_KEY|PRIVATE_KEY)[A-Z0-9_]*)$`)
	plainWord   = regexp.MustCompile(`^[A-Za-z][a-z]*$`)
	letters     = regexp.MustCompile(`^[A-Za-z]+$`)
	quotedValue = regexp.MustCompile(`^(?:"(?:[^"\\\r\n]|\\.)*"|'(?:[^'\\\r\n]|\\.)*')`)
	plainValue  = regexp.MustCompile(`^[^\s,;}\]]+`)
	valueEnds   = regexp.MustCompile(`^[^\S\r\n]*(?:$|[\r\n,;}\]])`)
	keyBegin    = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)
	keyEnd      = regexp.MustCompile(`-----END [A-Z ]*PRIVATE KEY-----`)
)

// Redact is SensitiveDataRedactor::redactText(). Known secrets of 8 bytes or more are replaced wherever
// they appear. Locked secrets are always replaced, short ones only as whole words.
func Redact(text string, known, locked []string) string {
	return redact(text, known, locked, false)
}

// RedactKeepingEmails is redactText() of withoutEmailRedaction(), for the audit log.
func RedactKeepingEmails(text string) string { return redact(text, nil, nil, true) }

// HideSecrets hides only the given values, so the rest of a log stays as it is. Short values are hidden as whole words.
func HideSecrets(text string, secrets []string) string { return replaceSecrets(text, nil, secrets) }

func redact(text string, known, locked []string, keepEmails bool) string {
	text = controlChar.ReplaceAllString(ansiEscape.ReplaceAllString(SanitizeUTF8(text), ""), "")
	text = replaceSecrets(text, known, locked)
	for _, rule := range redactPatterns {
		if keepEmails && rule.pattern == emailAddress {
			continue
		}
		text = rule.pattern.ReplaceAllString(text, rule.replacement)
	}
	return redactAssignments(redactQuotedAssignments(text))
}

func replaceSecrets(text string, known, locked []string) string {
	var long, short []string
	add := func(secret string) {
		variants := []string{secret, phpvalue.RawURLEncode(secret), jsonText(secret)}
		if len(secret) < minKnownSecret {
			short = append(short, variants...)
		} else {
			long = append(long, variants...)
		}
	}
	for _, secret := range known {
		if len(secret) >= minKnownSecret && phpvalue.Trim(secret) != "" {
			add(secret)
		}
	}
	for _, secret := range locked {
		if phpvalue.Trim(secret) != "" {
			add(secret)
		}
	}
	for _, variant := range longestFirst(long) {
		text = strings.ReplaceAll(text, variant, Redacted)
	}
	short = longestFirst(slices.DeleteFunc(short, func(v string) bool { return !utf8.ValidString(v) }))
	if len(short) == 0 {
		return text
	}
	var out strings.Builder
	before := ' '
	for i := 0; i < len(text); {
		if !wordRune(before) {
			if variant := wholeWord(text[i:], short); variant != "" {
				out.WriteString(Redacted)
				i += len(variant)
				before, _ = utf8.DecodeLastRuneInString(variant)
				continue
			}
		}
		char, size := utf8.DecodeRuneInString(text[i:])
		out.WriteString(text[i : i+size])
		before = char
		i += size
	}
	return out.String()
}

func longestFirst(variants []string) []string {
	var unique []string
	for _, variant := range variants {
		if variant != "" && !slices.Contains(unique, variant) {
			unique = append(unique, variant)
		}
	}
	slices.SortStableFunc(unique, func(a, b string) int { return len(b) - len(a) })
	return unique
}

func wholeWord(text string, variants []string) string {
	for _, variant := range variants {
		if rest, ok := strings.CutPrefix(text, variant); ok {
			if after, size := utf8.DecodeRuneInString(rest); size == 0 || !wordRune(after) {
				return variant
			}
		}
	}
	return ""
}

func wordRune(char rune) bool {
	return char == '_' || unicode.In(char, unicode.L, unicode.M, unicode.N)
}

// jsonText is json_encode() of PHP without the outer quotes: it escapes slashes and non-ASCII characters.
func jsonText(text string) string {
	var out strings.Builder
	for _, char := range strings.ToValidUTF8(text, "�") {
		switch {
		case char == '/':
			out.WriteString(`\/`)
		case char < utf8.RuneSelf:
			encoded, _ := json.Marshal(string(char))
			switch char {
			case '<', '>', '&', 0x7f:
				out.WriteRune(char)
			default:
				out.Write(encoded[1 : len(encoded)-1])
			}
		case char > 0xFFFF:
			char -= 0x10000
			fmt.Fprintf(&out, `\u%04x\u%04x`, 0xD800+char>>10, 0xDC00+char&0x3FF)
		default:
			fmt.Fprintf(&out, `\u%04x`, char)
		}
	}
	return out.String()
}

func keyByte(char byte) bool {
	return char == '_' || char == '-' || char >= '0' && char <= '9' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z'
}

func spaces(text string) int { return len(text) - len(strings.TrimLeft(text, " \t\n\r\f\v")) }

// keyAt returns the end of the sensitive key that starts at i, or 0.
func keyAt(text string, i int) int {
	end := i
	for end < len(text) && keyByte(text[end]) {
		end++
	}
	if end == i || !sensitiveKey.MatchString(text[i:end]) {
		return 0
	}
	return end
}

// redactQuotedAssignments handles a quote that wraps the whole assignment, as in 'DB_PASSWORD=a b'.
func redactQuotedAssignments(text string) string {
	var out strings.Builder
	copied := 0
scan:
	for i := 0; i < len(text); i++ {
		quote := text[i]
		if quote != '"' && quote != '\'' || i > 0 && keyByte(text[i-1]) {
			continue
		}
		at := keyAt(text, i+1)
		if at == 0 {
			continue
		}
		at += spaces(text[at:])
		if at >= len(text) || text[at] != '=' {
			continue
		}
		at++
		// The pattern gives back spaces when what follows them is already redacted.
		for value := at + spaces(text[at:]); value >= at; value-- {
			if strings.HasPrefix(text[value:], Redacted) {
				continue
			}
			length := strings.IndexAny(text[value:], string(quote)+"\r\n")
			if length < 0 || text[value+length] != quote {
				continue
			}
			out.WriteString(text[copied:value])
			out.WriteString(Redacted)
			copied = value + length
			i = copied
			continue scan
		}
	}
	return out.String() + text[copied:]
}

func redactAssignments(text string) string {
	var out strings.Builder
	copied := 0
	for i := 0; i < len(text); i++ {
		if i > 0 && keyByte(text[i-1]) {
			continue
		}
		start := i
		quoted := text[i] == '"' || text[i] == '\''
		if quoted {
			start++
		}
		at := keyAt(text, start)
		if at == 0 {
			continue
		}
		key := text[start:at]
		if at < len(text) && (text[at] == '"' || text[at] == '\'') {
			at++
		}
		at += spaces(text[at:])
		if at >= len(text) || text[at] != '=' && text[at] != ':' {
			continue
		}
		separator := text[at]
		at++
		at += spaces(text[at:])
		if strings.HasPrefix(text[at:], Redacted) {
			continue
		}
		value := quotedValue.FindString(text[at:])
		if value == "" {
			value = plainValue.FindString(text[at:])
		}
		if value == "" {
			continue
		}
		end := at + len(value)
		quote := ""
		if first := value[0]; len(value) > 1 && (first == '"' || first == '\'') && value[len(value)-1] == first {
			quote = string(first)
		}
		// "Failed to refresh token: Connection refused" is prose, not an assignment.
		prose := quote == "" && separator == ':' && !quoted && plainWord.MatchString(key) && letters.MatchString(value) && !valueEnds.MatchString(text[end:])
		if !prose {
			out.WriteString(text[copied:at])
			out.WriteString(quote + Redacted + quote)
			copied = end
		}
		i = end - 1
	}
	return out.String() + text[copied:]
}

func unfinishedKey(text string) int {
	lastEnd := -1
	if ends := keyEnd.FindAllStringIndex(text, -1); ends != nil {
		lastEnd = ends[len(ends)-1][0]
	}
	for _, begin := range keyBegin.FindAllStringIndex(text, -1) {
		if begin[1] > lastEnd {
			return begin[0]
		}
	}
	return -1
}

// TakeCompleteOutput takes the complete lines from the buffered output of a stream, so a secret that two
// chunks split is redacted as a whole. A private key block stays until its END line. With final it takes
// everything and hides an unfinished private key.
func TakeCompleteOutput(pending *string, final bool) string {
	output := *pending
	if final {
		*pending = ""
		if at := unfinishedKey(output); at >= 0 {
			output = output[:at] + Redacted
		}
		return output
	}
	end := strings.LastIndexAny(output, "\r\n")
	if end == 0 && output[0] == '\r' {
		// PHP waits here, because max(false, 0) is false. The next chunk or the end releases the text.
		return ""
	}
	output = output[:end+1]
	if at := unfinishedKey(output); at >= 0 {
		output = output[:at]
	}
	*pending = (*pending)[len(output):]
	return output
}
