package yaml

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"app/internal/phpvalue"
)

var (
	needsDoubleQuotes = regexp.MustCompile(`[\x00-\x1f\x7f\x{85}\x{a0}\x{2028}\x{2029}]`)
	needsSingleQuotes = regexp.MustCompile(`[\s\v\x{85}\p{Z}'":{}\[\],&*#?]|^[\-?|<>=!%@` + "`" + `\x{FEFF}]`)
	escapeSequences   = map[rune]string{
		'\\': `\\`, '"': `\"`, 0: `\0`, 7: `\a`, 8: `\b`, '\t': `\t`, '\n': `\n`, '\v': `\v`, '\f': `\f`, '\r': `\r`,
		0x1b: `\e`, 0x85: `\N`, 0xa0: `\_`, 0x2028: `\L`, 0x2029: `\P`,
	}
	unescapeCharacters = map[byte]string{
		'0': "\x00", 'a': "\x07", 'b': "\x08", 't': "\t", '\t': "\t", 'n': "\n", 'v': "\v", 'f': "\f", 'r': "\r", 'e': "\x1b",
		' ': " ", '"': `"`, '/': "/", '\\': `\`, 'N': "\u0085", '_': " ", 'L': " ", 'P': " ",
	}
)

func requiresSingleQuotes(value string) bool {
	switch phpvalue.ASCIILower(value) {
	case "null", "~", "true", "false", "y", "n", "yes", "no", "on", "off", ".inf", ".nan", "...":
		return true
	}
	return needsSingleQuotes.MatchString(value)
}

func singleQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }

func doubleQuote(value string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range value {
		if sequence, ok := escapeSequences[r]; ok {
			b.WriteString(sequence)
		} else if r < 0x20 || r == 0x7f {
			fmt.Fprintf(&b, `\x%02x`, r)
		} else {
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func unescape(value string) string {
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] != '\\' || i+1 >= len(value) || value[i+1] == '\n' {
			b.WriteByte(value[i])
			continue
		}
		i++
		if text, ok := unescapeCharacters[value[i]]; ok {
			b.WriteString(text)
			continue
		}
		digits := map[byte]int{'x': 2, 'u': 4, 'U': 8}[value[i]]
		if digits > 0 && i+digits < len(value) {
			if n, err := strconv.ParseUint(value[i+1:i+1+digits], 16, 32); err == nil {
				b.WriteString(encodeRune(int(n % 0x200000)))
				i += digits
				continue
			}
		}
		_, size := utf8.DecodeRuneInString(value[i:])
		fail(-1, "", `Found unknown escape character "%s".`, `\`+value[i:i+size])
	}
	return b.String()
}

// encodeRune also encodes surrogates, which utf8.AppendRune replaces.
func encodeRune(c int) string {
	switch {
	case c < 0x80:
		return string([]byte{byte(c)})
	case c < 0x800:
		return string([]byte{byte(0xC0 | c>>6), byte(0x80 | c&0x3F)})
	case c < 0x10000:
		return string([]byte{byte(0xE0 | c>>12), byte(0x80 | c>>6&0x3F), byte(0x80 | c&0x3F)})
	}
	return string([]byte{byte(0xF0 | c>>18), byte(0x80 | c>>12&0x3F), byte(0x80 | c>>6&0x3F), byte(0x80 | c&0x3F)})
}
