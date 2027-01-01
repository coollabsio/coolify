package yaml

import (
	"encoding/base64"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

var (
	integerPattern   = regexp.MustCompile(`^[+-]?[0-9][0-9_]*$`)
	decimalPattern   = regexp.MustCompile(`^[+-]?[0-9][0-9_]*(\.[0-9_]+)?$`)
	octalPattern     = regexp.MustCompile(`^[+-]?0o([0-7_]+)$`)
	hexPattern       = regexp.MustCompile(`^0x[0-9a-fA-F_]+$`)
	timestampPattern = regexp.MustCompile(`^([0-9]{4})-([0-9][0-9]?)-([0-9][0-9]?)(?:(?:[Tt]|[ \t]+)([0-9][0-9]?):([0-9][0-9]):([0-9][0-9])(?:\.([0-9]*))?(?:[ \t]*(Z|([-+])([0-9][0-9]?)(?::([0-9][0-9]))?))?)?$`)
	anchorPattern    = regexp.MustCompile(`^&([^ \t,\[\]\{\}\n]+)[\s\v]*`)
	inlineComment    = regexp.MustCompile(`^[\s\v]*#.*$`)
	base64Pattern    = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)
	flowToken        = regexp.MustCompile(`^(?s:[ \t:]+|"[^"\\]*(?:\\.[^"\\]*)*"|'[^']*'|[&*][^ \t,\[\]{}]*|[^ \t:"'&*,\[\]{}][^:,\[\]{}]*)`)
	digitsPattern    = regexp.MustCompile(`^-?[0-9]+$`)
)

// inline is Inline::parse.
func (p *parser) inline(value string) any {
	value = phpvalue.Trim(value)
	if value == "" {
		return ""
	}
	i := 0
	tag, _ := p.inlineTag(value, &i)
	if tag != "" && (i >= len(value) || value[i] == '#') {
		if strings.HasPrefix(tag, "php/") {
			fail(p.state.line+1, value, `Missing value for tag "%s".`, tag)
		}
		return Tagged{Tag: tag, Value: ""}
	}
	var result any
	switch value[i] {
	case '[':
		result = p.flowSequence(value, &i)
		i++
	case '{':
		result = p.flowMapping(value, &i)
		i++
	default:
		result, _ = p.scalar(value, "", &i, true)
	}
	if rest := php.Substr(value, i); rest != "" && rest != "0" && !inlineComment.MatchString(rest) {
		fail(p.state.line+1, value, `Unexpected characters near "%s".`, rest)
	}
	return withTag(tag, result)
}

func withTag(tag string, value any) any {
	if tag == "" {
		return value
	}
	return Tagged{Tag: tag, Value: value}
}

// scalar reads a quoted or plain scalar that ends at one of the delimiters, or at the end of the text.
func (p *parser) scalar(text, delimiters string, i *int, evaluate bool) (value any, quoted bool) {
	if c := charAt(text, *i); c == '"' || c == '\'' {
		output := p.quotedScalar(text, i)
		if delimiters != "" {
			rest := strings.TrimLeft(text[*i:], " \n")
			if rest == "" {
				fail(p.state.line+1, text, `Unexpected end of line, expected one of "%s".`, delimiters)
			}
			if strings.IndexByte(delimiters, rest[0]) < 0 {
				fail(p.state.line+1, text, "Unexpected characters (%s).", text[*i:])
			}
		}
		return output, true
	}
	var output string
	if delimiters == "" {
		output = text[*i:]
		*i = len(text)
		output = stripComment(output)
	} else {
		length := strings.IndexAny(text[*i:], delimiters+"\n")
		if length < 0 || strings.IndexByte(delimiters, text[*i+length]) < 0 {
			fail(p.state.line+1, "", `Malformed inline YAML string: "%s".`, text)
		}
		output = phpvalue.Trim(text[*i : *i+length])
		*i += length
	}
	if output != "" && strings.IndexByte("@`|>%", output[0]) >= 0 {
		fail(p.state.line+1, output, `The reserved indicator "%s" cannot start a plain scalar; you need to quote the scalar.`, output[:1])
	}
	if !evaluate {
		return output, false
	}
	return p.evaluate(output)
}

func (p *parser) quotedScalar(text string, i *int) string {
	end := quotedEnd(text, *i)
	if end < 0 {
		fail(p.state.line+1, text, `Malformed inline YAML string: "%s".`, text[*i:])
	}
	content := text[*i+1 : end-1]
	double := text[*i] == '"'
	*i = end
	if double {
		return unescape(content)
	}
	return strings.ReplaceAll(content, "''", "'")
}

func (p *parser) flowSequence(text string, i *int) *php.Array {
	p.enter(p.state.line+1, "")
	output := php.NewArray()
	*i++
	separated := true
	for *i < len(text) {
		if text[*i] == ']' {
			p.leave()
			return output
		}
		if text[*i] == ',' || text[*i] == ' ' {
			if text[*i] == ',' {
				if separated {
					output.Append(nil)
				}
				separated = true
			}
			*i++
			continue
		}
		tag, tagged := p.inlineTag(text, i)
		anchor, hasAnchor := inlineAnchor(text, i)
		if hasAnchor && !tagged {
			tag, tagged = p.inlineTag(text, i)
		}
		if hasAnchor && (*i >= len(text) || text[*i] == ',' || text[*i] == ']') {
			p.refs[anchor] = nil
			output.Append(withTag(tag, nil))
			separated = false
			continue
		}
		if *i >= len(text) {
			break
		}
		var value any
		switch text[*i] {
		case '[':
			value = p.flowSequence(text, i)
		case '{':
			value = p.flowMapping(text, i)
		default:
			start := *i
			var quoted bool
			value, quoted = p.scalar(text, ",]", i, !tagged)
			if s, ok := value.(string); ok && !quoted && strings.Contains(s, ": ") {
				mapping := "{" + s
				if end := embeddedMappingEnd(text, start); *i < end {
					mapping += text[*i:end]
					*i = end
				}
				position := 0
				value = p.flowMapping(mapping+"}", &position)
			}
			*i--
		}
		if hasAnchor {
			p.refs[anchor] = php.CloneValue(value)
		}
		output.Append(withTag(tag, value))
		separated = false
		*i++
	}
	fail(p.state.line+1, "", `Malformed inline YAML string: "%s".`, text)
	return nil
}

func spanUntil(text string, i int, chars string) int {
	if i >= len(text) {
		return 0
	}
	if n := strings.IndexAny(text[i:], chars); n >= 0 {
		return n
	}
	return len(text) - i
}

func embeddedMappingEnd(text string, i int) int {
	var closers []byte
	start := i
	for i < len(text) {
		switch c := text[i]; c {
		case '[', '{':
			closers = append(closers, closing(c))
			i++
			start = i
		case ',':
			if len(closers) == 0 {
				return i
			}
			i++
			start = i
		case ']', '}':
			if len(closers) == 0 || closers[len(closers)-1] != c {
				return i
			}
			closers = closers[:len(closers)-1]
			i++
			start = i
		case '"', '\'', '&', '*':
			end := i
			for i = start; i <= end && i < len(text); start = i {
				matched := false
				for range 100 {
					token := flowToken.FindString(text[i:])
					if token == "" {
						break
					}
					i += len(token)
					matched = true
				}
				if matched {
					continue
				}
				switch q := text[i]; q {
				case '"', '\'':
					for i++; i < len(text) && text[i] != q; i++ {
						if text[i] == '\\' && q == '"' {
							i++
						}
					}
					i++
				default:
					i += max(1, spanUntil(text, i, ",:[]{}"))
				}
			}
		default:
			i += spanUntil(text, i, ",[]{}\"'&*")
		}
	}
	return len(text)
}

func (p *parser) flowMapping(text string, i *int) any {
	p.enter(p.state.line+1, "")
	output := php.NewArray()
	*i++
	allowOverwrite := false
	malformed := func() { fail(p.state.line+1, "", `Malformed inline YAML string: "%s".`, text) }
	for *i < len(text) {
		switch text[*i] {
		case ' ', ',', '\n':
			*i++
			continue
		case '}':
			p.leave()
			if p.emptyMaps && output.Len() == 0 {
				return EmptyMap{}
			}
			return output
		}
		start := *i
		keyValue, keyQuoted := p.scalar(text, ": ", i, false)
		key := keyValue.(string)
		if start == *i {
			fail(p.state.line+1, text, "Missing mapping key.")
		}
		if key == "!php/const" || key == "!php/enum" {
			fail(p.state.line+1, text, "Non-string keys are not supported. Quote your evaluable mapping keys instead.")
		}
		colon := strings.IndexByte(php.Substr(text, *i), ':')
		if colon < 0 {
			malformed()
		}
		*i += colon
		if !keyQuoted {
			evaluated, _ := p.evaluate(key)
			_, isString := evaluated.(string)
			if key != "" && evaluated != any(key) && (!isString || key[0] == '!') && !php.IsInt(evaluated) {
				fail(p.state.line+1, text, "Implicit casting of incompatible mapping keys to strings is not supported. Quote your evaluable mapping keys instead.")
			}
			if *i+1 >= len(text) || strings.IndexByte(" ,[]{}\n", text[*i+1]) < 0 {
				fail(p.state.line+1, text, `Colons must be followed by a space or an indication character (i.e. " ", ",", "[", "]", "{", "}").`)
			}
		}
		mergeKey := !keyQuoted && key == "<<"
		allowOverwrite = allowOverwrite || mergeKey
		*i += len(text[*i:]) - len(strings.TrimLeft(text[*i:], ": \n"))
		if *i >= len(text) {
			malformed()
		}
		set := func(value any) {
			if !allowOverwrite && output.Get(key) != nil {
				fail(p.state.line+1, text, `Duplicate key "%s" detected.`, key)
			}
			output.Set(key, value)
		}

		tag, tagged := p.inlineTag(text, i)
		anchor, hasAnchor := inlineAnchor(text, i)
		if hasAnchor && !tagged {
			tag, tagged = p.inlineTag(text, i)
		}
		if hasAnchor && (*i >= len(text) || strings.IndexByte(",}\n", text[*i]) >= 0) {
			p.refs[anchor] = nil
			if !mergeKey {
				set(withTag(tag, nil))
			}
			continue
		}
		if *i >= len(text) {
			malformed()
		}
		var value any
		isSequence := text[*i] == '['
		switch text[*i] {
		case '[':
			value = p.flowSequence(text, i)
		case '{':
			value = p.flowMapping(text, i)
		default:
			value, _ = p.scalar(text, ",}\n", i, !tagged)
			*i--
		}
		if hasAnchor {
			p.refs[anchor] = php.CloneValue(value)
		}
		switch {
		case mergeKey && isSequence:
			for _, item := range value.(*php.Array).Values() {
				array, ok := mergeable(item)
				if !ok {
					fail(p.state.line+1, text, "Merge items must be arrays.")
				}
				output.Union(array)
			}
		case mergeKey:
			array, ok := mergeable(value)
			if !ok {
				fail(p.state.line+1, text, "YAML merge keys used with a scalar value instead of an array.")
			}
			output.Union(array)
		default:
			set(withTag(tag, value))
		}
		*i++
	}
	malformed()
	return nil
}

func mergeable(value any) (*php.Array, bool) {
	if _, empty := value.(EmptyMap); empty {
		return php.NewArray(), true
	}
	array, ok := value.(*php.Array)
	return array, ok
}

// evaluate gives a plain scalar its type.
func (p *parser) evaluate(scalar string) (value any, quoted bool) {
	scalar = phpvalue.Trim(scalar)
	if strings.HasPrefix(scalar, "*") {
		name := stripComment(scalar[1:])
		if name == "" {
			fail(p.state.line+1, "", "A reference must contain at least one character.")
		}
		refValue, ok := p.refs[name]
		if !ok {
			fail(p.state.line+1, name, `Reference "%s" does not exist.`, name)
		}
		p.countAlias(refValue, p.state.line+1, "")
		return php.CloneValue(refValue), false
	}
	lower := phpvalue.ASCIILower(scalar)
	switch lower {
	case "null", "", "~":
		return nil, false
	case "true":
		return true, false
	case "false":
		return false, false
	}
	if scalar[0] == '!' {
		return p.evaluateTagged(scalar)
	}
	if match := octalPattern.FindStringSubmatch(scalar); match != nil {
		return parseBase(match[1], 8, scalar[0] == '-'), false
	}
	if c := scalar[0]; c == '+' || c == '-' || c == '.' || (c >= '0' && c <= '9') {
		return p.evaluateNumber(scalar, lower), false
	}
	return scalar, false
}

func parseBase(digits string, base int, negative bool) any {
	digits = strings.ReplaceAll(digits, "_", "")
	if n, err := strconv.ParseInt(digits, base, 64); err == nil {
		if negative {
			n = -n
		}
		return int(n)
	}
	f := 0.0
	for _, digit := range digits {
		n, _ := strconv.ParseInt(string(digit), base, 64)
		f = f*float64(base) + float64(n)
	}
	if negative {
		f = -f
	}
	return f
}

func (p *parser) evaluateNumber(scalar, lower string) any {
	if integerPattern.MatchString(scalar) {
		scalar = strings.TrimPrefix(strings.ReplaceAll(scalar, "_", ""), "+")
	}
	switch {
	case digitsPattern.MatchString(scalar):
		if n, err := strconv.Atoi(scalar); err == nil && strconv.Itoa(n) == scalar {
			return n
		}
		return scalar
	case hexPattern.MatchString(scalar):
		digits := strings.ReplaceAll(scalar, "_", "")[2:]
		if digits == "" {
			return 0
		}
		return parseBase(digits, 16, false)
	case php.IsNumeric(scalar):
		return php.Float(scalar)
	case lower == ".inf":
		return infinity
	case lower == "-.inf":
		return -infinity
	case lower == ".nan":
		return math.NaN()
	case decimalPattern.MatchString(scalar):
		return php.Float(strings.ReplaceAll(scalar, "_", ""))
	}
	if match := timestampPattern.FindStringSubmatch(scalar); match != nil {
		return p.timestamp(scalar, match)
	}
	return scalar
}

func (p *parser) timestamp(scalar string, match []string) any {
	n := func(i int) int { return php.Int(match[i]) }
	if n(2) < 1 || n(2) > 12 || n(3) > 31 || n(4) > 24 || n(5) > 59 || n(6) > 59 || (n(4) == 24 && n(5)+n(6) > 0) {
		fail(p.state.line+1, scalar, `The date "%s" could not be parsed as it is an invalid date.`, scalar)
	}
	offset := n(10)*3600 + n(11)*60
	if match[9] == "-" {
		offset = -offset
	}
	seconds := int(time.Date(n(1), time.Month(n(2)), n(3), n(4), n(5), n(6), 0, time.UTC).Unix()) - offset
	if fraction := strings.TrimRight(match[7], "0"); fraction != "" {
		return float64(seconds) + php.Float("0."+(match[7] + "000000")[:6])
	}
	return seconds
}

func (p *parser) evaluateTagged(scalar string) (value any, quoted bool) {
	switch {
	case scalar == "!!str" || scalar == "!!binary":
		return "", false
	case strings.HasPrefix(scalar, "!!str "):
		text := scalar[6:]
		if c := charAt(text, 0); c == '"' || c == '\'' {
			i := 0
			return p.quotedScalar(text, &i), true
		}
		return text, false
	case strings.HasPrefix(scalar, "! "):
		return scalar[2:], false
	case strings.HasPrefix(scalar, "!php/object"), strings.HasPrefix(scalar, "!php/const"), strings.HasPrefix(scalar, "!php/enum"):
		return nil, false
	case strings.HasPrefix(scalar, "!!float "):
		return php.Float(scalar[8:]), false
	case strings.HasPrefix(scalar, "!!binary "):
		return p.binary(scalar[9:]), false
	}
	fail(p.state.line, scalar, `The string "%s" could not be parsed as it uses an unsupported built-in tag.`, scalar)
	return nil, false
}

func (p *parser) binary(scalar string) string {
	text := strings.Map(func(r rune) rune {
		if strings.ContainsRune(" \t\n\r\v\f", r) {
			return -1
		}
		return r
	}, scalar)
	if text == "" {
		return ""
	}
	i := 0
	value, _ := p.scalar(text, "", &i, true)
	text = php.String(value)
	if text == "" {
		return ""
	}
	if len(text)%4 != 0 {
		fail(p.state.line+1, scalar, "The normalized base64 encoded data (data without whitespace characters) length must be a multiple of four (%d bytes given).", len(text))
	}
	if !base64Pattern.MatchString(text) {
		fail(p.state.line+1, scalar, "The base64 encoded data (%s) contains invalid characters.", text)
	}
	decoded, _ := base64.StdEncoding.DecodeString(text)
	return string(decoded)
}

func inlineAnchor(text string, i *int) (string, bool) {
	match := anchorPattern.FindStringSubmatch(php.Substr(text, *i))
	if match == nil {
		return "", false
	}
	*i += len(match[0])
	return match[1], true
}

// inlineTag reads a tag. It skips a non-specific tag "!", and fails for a custom tag when these are off.
// Built-in tags of a scalar are left for evaluateTagged.
func (p *parser) inlineTag(text string, i *int) (tag string, found bool) {
	if charAt(text, *i) != '!' {
		return "", false
	}
	length := spanUntil(text, *i+1, " \t\n[]{},")
	tag = text[*i+1 : *i+1+length]
	next := *i + 1 + length
	next += len(text[next:]) - len(strings.TrimLeft(text[next:], " "))
	if tag == "" && (next >= len(text) || strings.IndexByte("]},", text[next]) >= 0) {
		fail(p.state.line+1, text, `Using the unquoted scalar value "!" is not supported. You must quote it.`)
	}
	collection := next < len(text) && (text[next] == '[' || text[next] == '{')
	if tag != "" && !collection && (tag[0] == '!' || tag == "str" || tag == "php/const" || tag == "php/enum" || tag == "php/object") {
		return "", false
	}
	*i = next
	if tag == "" {
		return "", true
	}
	if tag[0] == '!' {
		fail(p.state.line+1, text, `The built-in tag "!%s" is not implemented.`, tag)
	}
	if !p.tags {
		fail(p.state.line+1, text, `Tags support is not enabled. Enable the "Yaml::PARSE_CUSTOM_TAGS" flag to use "!%s".`, tag)
	}
	return tag, true
}
