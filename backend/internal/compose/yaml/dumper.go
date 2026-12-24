package yaml

import (
	"encoding/base64"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"app/internal/compose/php"
)

// Options are the settings of Yaml::dump.
type Options struct {
	Inline       int // level from which collections are inlined
	Indent       int
	LiteralBlock bool // DUMP_MULTI_LINE_LITERAL_BLOCK
	EmptyList    bool // DUMP_EMPTY_ARRAY_AS_SEQUENCE
}

// Dump is Yaml::dump.
func Dump(value any, options Options) string {
	d := dumper{options}
	return d.dump(value, options.Inline, 0)
}

type dumper struct{ Options }

func (d dumper) dump(value any, inline, indent int) string {
	prefix := strings.Repeat(" ", indent)
	array, isArray := value.(*php.Array)
	if inline <= 0 || !isArray || array.Len() == 0 {
		return prefix + d.inlined(value)
	}
	var output strings.Builder
	lineOpen := false
	asMap := !array.IsList()
	for _, key := range array.Keys() {
		if lineOpen {
			output.WriteByte('\n')
		}
		item := array.Get(key)
		output.WriteString(prefix)
		if asMap {
			output.WriteString(d.inlined(key) + ":")
		} else {
			output.WriteString("-")
		}
		if tagged, ok := item.(Tagged); ok {
			output.WriteString(" !" + tagged.Tag)
			item = tagged.Value
			if array, isArray := item.(*php.Array); inline-1 > 0 && (item == any(EmptyMap{}) || isArray && array.Len() == 0) {
				output.WriteString("\n" + d.dump(item, inline-1, indent+d.Indent))
				lineOpen = true
				continue
			}
		}
		if text, ok := item.(string); ok && d.LiteralBlock && isLiteralBlock(text) {
			output.WriteString(d.literalBlock(text, prefix))
			lineOpen = !strings.HasSuffix(text, "\n")
			continue
		}
		nested, isArray := item.(*php.Array)
		if inline-1 <= 0 || !isArray || nested.Len() == 0 {
			output.WriteString(" " + d.dump(item, inline-1, 0) + "\n")
			lineOpen = false
			continue
		}
		text := d.dump(item, inline-1, indent+d.Indent)
		output.WriteString("\n" + text)
		lineOpen = !strings.HasSuffix(text, "\n")
	}
	return output.String()
}

func isLiteralBlock(value string) bool {
	return strings.Contains(value, "\n") && utf8.ValidString(value) && !strings.ContainsFunc(value, func(r rune) bool {
		return (r < 0x20 && r != '\t' && r != '\n') || r == 0x7f || r == 0x85 || r == 0x2028 || r == 0x2029
	})
}

func (d dumper) literalBlock(value, prefix string) string {
	var b strings.Builder
	b.WriteString(" |")
	if strings.HasPrefix(strings.TrimLeft(value, "\n"), " ") {
		b.WriteString(strconv.Itoa(d.Indent))
	}
	switch {
	case value == "\n" || strings.HasSuffix(value, "\n\n"):
		b.WriteByte('+')
	case !strings.HasSuffix(value, "\n"):
		b.WriteByte('-')
	}
	for row := range strings.SplitSeq(value, "\n") {
		b.WriteByte('\n')
		if row != "" {
			b.WriteString(prefix + strings.Repeat(" ", d.Indent) + row)
		}
	}
	return b.String()
}

func (d dumper) inlined(value any) string {
	switch v := value.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(v)
	case int:
		return strconv.Itoa(v)
	case float64:
		return dumpFloat(v)
	case Tagged:
		return "!" + v.Tag + " " + d.inlined(v.Value)
	case EmptyMap:
		return "{}"
	case *php.Array:
		return d.flow(v)
	}
	return dumpString(php.String(value))
}

func (d dumper) flow(array *php.Array) string {
	if array.Len() == 0 {
		if d.EmptyList {
			return "[]"
		}
		return "{}"
	}
	list := array.IsList()
	items := make([]string, 0, array.Len())
	for _, key := range array.Keys() {
		item := d.inlined(array.Get(key))
		if !list {
			item = d.inlined(key) + ": " + item
		}
		items = append(items, item)
	}
	if list {
		return "[" + strings.Join(items, ", ") + "]"
	}
	return "{ " + strings.Join(items, ", ") + " }"
}

func dumpFloat(f float64) string {
	if math.IsNaN(f) {
		return ".NaN"
	}
	text := php.String(f)
	if math.IsInf(f, 0) {
		return strings.Replace(text, "INF", ".Inf", 1)
	}
	if math.Floor(f) == f && php.Float(text) == f && !strings.Contains(text, "E") {
		text += ".0"
	}
	return text
}

func dumpString(value string) string {
	switch {
	case php.IsNumeric(value) && !strings.ContainsAny(value, "\f\n\r\t\v"):
		return "'" + value + "'"
	case value == "":
		return "''"
	case isBinary(value):
		return "!!binary " + base64.StdEncoding.EncodeToString([]byte(value))
	case needsDoubleQuotes.MatchString(value):
		return doubleQuote(value)
	case requiresSingleQuotes(value):
		single := singleQuote(value)
		if !strings.Contains(value, "'") {
			return single
		}
		if double := doubleQuote(value); len(double) < len(single) {
			return double
		}
		return single
	case decimalPattern.MatchString(value), octalPattern.MatchString(value), hexPattern.MatchString(value), timestampPattern.MatchString(value):
		return singleQuote(value)
	}
	return value
}

func isBinary(value string) bool {
	if !utf8.ValidString(value) {
		return true
	}
	for i := range len(value) {
		if c := value[i]; c < 0x20 && c != 0 && (c < 7 || c > 0x0d) && c != 0x1b {
			return true
		}
	}
	return false
}
