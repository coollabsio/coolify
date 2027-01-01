// Package yaml is a port of the parser and dumper of symfony/yaml 8.1.
// Coolify writes its dumps to servers, so key order, scalar types, quoting
// and error messages must be the same as in PHP.
package yaml

import (
	"math"
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

const (
	maxNestingLevel = 128
	// DefaultMaxAliases is the default limit of Yaml::parse.
	DefaultMaxAliases = 128
	// maxAliasBytes is about what all aliases of a document can add to it. A few nested aliases can stand for more than the
	// memory has. PHP stops there with its memory limit, which ends only the request.
	maxAliasBytes = 64 << 20
	// valueBytes is what a value takes besides its text.
	valueBytes = 64

	tagPattern         = `(?P<tag>![\w!.\/:-]+)`
	blockScalarPattern = `(?P<separator>\||>)(?P<modifiers>\+|\-|\d+|\+\d+|\-\d+|\d+\+|\d+\-)?(?P<comments>[ \t]+#.*)?`
)

// Tagged is a value with a custom tag.
type Tagged struct {
	Tag   string
	Value any
}

// WithoutTags gives each tagged value without its tag. Docker Compose reads "!override x" as x.
func WithoutTags(value any) any {
	switch v := value.(type) {
	case Tagged:
		return WithoutTags(v.Value)
	case *php.Array:
		out := php.NewArray()
		for _, key := range v.Keys() {
			out.Set(key, WithoutTags(v.Get(key)))
		}
		return out
	}
	return value
}

var (
	leadingLines        = regexp.MustCompile(`^(?:[ \t]*(?:#[^\n]*)?\n)*(?:%YAML[: ][\d.]+[^\n]*\n(?:[ \t]*(?:#[^\n]*)?\n)*)?`)
	leadingEmptyLines   = regexp.MustCompile(`^(?:[ \t]*(?:#[^\n]*)?\n)+`)
	rootAnchor          = regexp.MustCompile(`^((?:![^! \t\n][^ \t\n]*[ \t]+)?)&[^ \t\n]+[ \t]*`)
	documentEnd         = regexp.MustCompile(`(?m)^\.\.\.(?:[ \t]+(?:#[^\n]*)?)?(?:\n[ \t]*(?:#[^\n]*)?)*\z`)
	documentMarker      = regexp.MustCompile(`(?m)^(?:---|\.\.\.)(?:[ \t][^\n]*)?$`)
	reference           = regexp.MustCompile(`^&([^ ]+) *(.*)`)
	tagWithBlockScalar  = regexp.MustCompile(`^` + tagPattern + `[ \t]+` + blockScalarPattern + `$`)
	blockScalar         = regexp.MustCompile(`^(?:` + tagPattern + `[ \t]+)?` + blockScalarPattern + `$`)
	blockScalarInValue  = regexp.MustCompile(`:[ \t]+(?:` + tagPattern + `[ \t]+)?` + blockScalarPattern + `$`)
	lineTag             = regexp.MustCompile(`^` + tagPattern + `(?: +(?:#.*)?)?$`)
	anchorAfterTag      = regexp.MustCompile(`^(![\w!.\/:-]+) +(&[^ ]+)`)
	mergeSequence       = regexp.MustCompile(`^(?:[ \t]*(?:#.*)?\n)*[ \t]*(?:\[|-(?:[\s\v]|$))`)
	modifierDigits      = regexp.MustCompile(`\d+`)
	nonDigits           = regexp.MustCompile(`\D+`)
	optionalLineComment = regexp.MustCompile(`^[\s\v]*(?:#.*)?$`)
)

// EmptyMap is {} in a document that was read with ParseOptions.EmptyMaps.
type EmptyMap struct{}

// ParseOptions are the flags of Yaml::parse.
type ParseOptions struct {
	MaxAliases int  // 0 is DefaultMaxAliases.
	Tags       bool // PARSE_CUSTOM_TAGS: a custom tag gives a Tagged value.
	// EmptyMaps gives EmptyMap for {}, so that it differs from []. It is PARSE_OBJECT_FOR_MAP for a caller
	// that changes the other maps back to arrays.
	EmptyMaps bool
}

type state struct {
	tags, emptyMaps bool

	depth, aliases, maxAliases int
	aliasBytes                 int // what the aliases can still add
	// line is the last line that the inline parser was told about.
	line int
}

func (s *state) enter(line int, snippet string) {
	if s.depth++; s.depth > maxNestingLevel {
		fail(line, snippet, "Maximum nesting depth of %d exceeded.", maxNestingLevel)
	}
}

func (s *state) leave() { s.depth-- }

func (s *state) countAlias(value any, line int, snippet string) {
	if s.aliasBytes = without(s.aliasBytes, value); s.aliasBytes < 0 {
		fail(line, snippet, "The aliases of the document stand for too much data.")
	}
	if tagged, ok := value.(Tagged); ok {
		value = tagged.Value
	}
	if _, empty := value.(EmptyMap); !empty && !php.IsArray(value) {
		return
	}
	if s.aliases++; s.aliases > s.maxAliases {
		fail(line, snippet, "Maximum number of collection aliases (%d) exceeded. This limit can be increased via the Parser constructor.", s.maxAliases)
	}
}

// without returns what is left of the bytes after a value. It stops below zero.
func without(left int, value any) int {
	left -= valueBytes
	switch v := value.(type) {
	case string:
		left -= len(v)
	case Tagged:
		return without(left, v.Value)
	case *php.Array:
		for _, key := range v.Keys() {
			if left < 0 {
				return left
			}
			if text, ok := key.(string); ok {
				left -= len(text)
			}
			left = without(left, v.Get(key))
		}
	}
	return left
}

type parser struct {
	*state
	offset  int
	total   int // -1 until the root document is cleaned up
	lines   []string
	current int
	line    string
	refs    map[string]any
	parsing []string // anchors whose value is being parsed
}

// Parse is Yaml::parse with a limit for aliases that stand for a collection.
func Parse(text string, maxAliases int) (value any, err error) {
	return parse(text, &state{maxAliases: maxAliases, line: -1})
}

// ParseWith is Yaml::parse with flags.
func ParseWith(text string, options ParseOptions) (value any, err error) {
	if options.MaxAliases == 0 {
		options.MaxAliases = DefaultMaxAliases
	}
	return parse(text, &state{tags: options.Tags, emptyMaps: options.EmptyMaps, maxAliases: options.MaxAliases, line: -1})
}

func parse(text string, options *state) (value any, err error) {
	if !php.ValidUTF8(text) {
		return nil, &ParseError{raw: "The YAML value does not appear to be valid UTF-8.", line: -1}
	}
	options.aliasBytes = maxAliasBytes
	p := &parser{state: options, total: -1, refs: map[string]any{}}
	if parseError := attempt(func() { value = p.parse(text) }); parseError != nil {
		return nil, parseError
	}
	return value, nil
}

func (p *parser) realLine() int { return p.current + p.offset }

func (p *parser) failHere(format string, args ...any) {
	fail(p.realLine()+1, p.line, format, args...)
}

// located gives an error of the inline parser the current line.
func (p *parser) located(run func()) {
	if err := attempt(run); err != nil {
		err.line, err.snippet = p.realLine()+1, p.line
		panic(err)
	}
}

func isSpace(r rune) bool { return regexUnicodeSpace.MatchString(string(r)) }

var regexUnicodeSpace = regexp.MustCompile(`[\s\v\x{85}\p{Z}]`)

func trimSpaces(s string) string { return strings.TrimLeft(s, " ") }

func charAt(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

func isBlankAt(s string, i int) bool { return i >= len(s) || s[i] == ' ' || s[i] == '\t' }

// quotedEnd returns the end of the quoted string at i, or -1.
func quotedEnd(s string, i int) int {
	quote := s[i]
	for i++; i < len(s); i++ {
		switch {
		case s[i] == '\\' && quote == '"':
			if i++; i >= len(s) || s[i] == '\n' {
				return -1
			}
		case s[i] == quote:
			if quote == '\'' && charAt(s, i+1) == '\'' {
				i++
				continue
			}
			return i + 1
		}
	}
	return -1
}

// plainKeyEnd returns the end of a plain key: it stops before " :" or ":" that ends a key.
func plainKeyEnd(s string, i int, endsKey func(int) bool) int {
	i++
	for i < len(s) {
		switch s[i] {
		case ' ':
			j := i
			for charAt(s, j) == ' ' {
				j++
			}
			if charAt(s, j) == ':' && endsKey(j+1) {
				return i
			}
			i = j
		case ':':
			if endsKey(i + 1) {
				return i
			}
			i++
		default:
			i++
		}
	}
	return i
}

// splitMapping matches a line of a block mapping. ok is false when the line is something else.
func splitMapping(line string) (key, value string, hasValue, ok bool) {
	if line == "" {
		return
	}
	start := 0
	if line[0] == '!' {
		end := strings.IndexFunc(line, isSpace)
		if end < 2 {
			return
		}
		rest := strings.TrimLeftFunc(line[end:], isSpace)
		start = len(line) - len(rest)
		if rest == "" || strings.ContainsRune(" [{!:", rune(rest[0])) {
			if !strings.HasPrefix(trimSpaces(line[end:]), ":") {
				return
			}
			start = -end
		}
	}
	end := -start
	endsKey := func(i int) bool { return isBlankAt(line, i) }
	if start >= 0 {
		switch line[start] {
		case '"', '\'':
			if end = quotedEnd(line, start); end < 0 {
				return
			}
		case ' ', '[', '{', '!':
			return
		default:
			end = plainKeyEnd(line, start, endsKey)
		}
	}
	key = line[:end]
	rest := trimSpaces(line[end:])
	if !strings.HasPrefix(rest, ":") {
		return
	}
	rest = rest[1:]
	if rest == "" {
		return key, "", false, true
	}
	value = strings.TrimLeft(rest, " \t")
	if len(value) == len(rest) || value == "" {
		return
	}
	return key, value, true, true
}

// startsMapping tells whether a sequence item starts with a mapping key.
func startsMapping(value string) bool {
	if value == "" || strings.ContainsRune(" {[", rune(value[0])) {
		return false
	}
	endsKey := func(i int) bool {
		if i >= len(value) {
			return true
		}
		for _, r := range value[i:] {
			return isSpace(r)
		}
		return false
	}
	end := 0
	if value[0] == '"' || value[0] == '\'' {
		if end = quotedEnd(value, 0); end < 0 {
			return false
		}
	} else {
		end = plainKeyEnd(value, 0, endsKey)
	}
	rest := trimSpaces(value[end:])
	return strings.HasPrefix(rest, ":") && endsKey(len(value)-len(rest)+1)
}

func (p *parser) parse(text string) any {
	p.current, p.line = -1, ""
	text, contentOnStartMarker := p.cleanup(text)
	p.lines = strings.Split(text, "\n")
	if p.total < 0 {
		p.total = len(p.lines)
	}
	if !p.next() {
		return nil
	}
	for p.isEmpty() {
		if !p.next() {
			return nil
		}
	}
	tag, tagged := p.lineTag(p.line, false)
	if tagged {
		for more := true; more; more = p.isEmpty() {
			if !p.next() {
				return Tagged{Tag: tag, Value: ""}
			}
		}
	}

	data := php.NewArray()
	context := ""
	allowOverwrite := false
	for more := true; more; more = p.next() {
		if p.isEmpty() {
			continue
		}
		if p.line[0] == '\t' {
			p.failHere("A YAML file cannot contain tabs as indentation.")
		}
		p.state.line = p.realLine()
		line := phpvalue.TrimRight(p.line)

		if leading, value, ok := splitSequenceItem(line); ok {
			if context == "mapping" {
				p.failHere("You cannot define a sequence item when in a mapping.")
			}
			context = "sequence"
			if contentOnStartMarker && p.current == 0 {
				p.failHere("A block collection cannot start on the line of the document start marker (---).")
			}
			data.Append(p.sequenceItem(leading, value))
			continue
		}

		key, value, hasValue, ok := splitMapping(line)
		if ok && (!strings.Contains(key, " #") || key[0] == '"' || key[0] == '\'') {
			if context == "sequence" {
				fail(p.current+1, p.line, "You cannot define a mapping item when in a sequence.")
			}
			context = "mapping"
			if contentOnStartMarker && p.current == 0 {
				p.failHere("A block collection cannot start on the line of the document start marker (---).")
			}
			p.mappingItem(data, key, value, hasValue, &allowOverwrite)
			continue
		}

		if first := p.line[0]; first == '"' || first == '\'' || first == '{' || first == '[' {
			return p.flowDocument(first, context != "")
		}
		return p.plainDocument(text)
	}
	if tagged {
		return Tagged{Tag: tag, Value: data}
	}
	if data.Len() == 0 {
		if p.emptyMaps && context == "mapping" {
			return EmptyMap{}
		}
		return nil
	}
	return data
}

func splitSequenceItem(line string) (leading int, value string, ok bool) {
	if line == "" || line[0] != '-' {
		return 0, "", false
	}
	if line == "-" {
		return -1, "", true
	}
	value = strings.TrimLeftFunc(line[1:], isSpace)
	leading = len(line) - 1 - len(value)
	return leading, value, leading > 0 && value != ""
}

// flowDocument parses a document that is one quoted string, mapping or sequence.
func (p *parser) flowDocument(first byte, inCollection bool) (value any) {
	if inCollection {
		p.failHere("Unable to parse.")
	}
	p.located(func() {
		cursor := 0
		if first == '"' || first == '\'' {
			value = p.inline(p.lexQuoted(&cursor))
			return
		}
		value = p.inline(p.lexStructure(&cursor, closing(first), true))
		for p.next() {
			if !p.isEmpty() {
				p.failHere("Unable to parse.")
			}
		}
	})
	return value
}

func closing(first byte) byte {
	if first == '{' {
		return '}'
	}
	return ']'
}

func (p *parser) plainDocument(text string) (value any) {
	if strings.HasPrefix(p.line, "? ") {
		p.failHere("Complex mappings are not supported.")
	}
	if p.lines[0] == phpvalue.Trim(text) {
		p.located(func() { value = p.inline(p.lines[0]) })
		return value
	}
	if p.current == 0 {
		var joined strings.Builder
		newline, backslash := false, false
		for _, line := range p.lines {
			trimmed := phpvalue.Trim(line)
			if strings.HasPrefix(trimmed, "#") {
				continue
			}
			if p.offset == 0 && strings.HasPrefix(line, " ") {
				p.failHere("Unable to parse.")
			}
			if strings.Contains(line, ": ") {
				p.failHere("Mapping values are not allowed in multi-line blocks.")
			}
			if trimmed == "" {
				joined.WriteByte('\n')
			} else if !newline && !backslash {
				joined.WriteByte(' ')
			}
			endsWithBackslash := strings.HasSuffix(line, `\`)
			if trimmed != "" && endsWithBackslash {
				joined.WriteString(phpvalue.TrimLeft(line[:len(line)-1]))
			} else {
				joined.WriteString(trimmed)
			}
			newline = trimmed == ""
			backslash = !newline && endsWithBackslash
		}
		if attempt(func() { value = p.inline(phpvalue.Trim(joined.String())) }) == nil {
			return value
		}
	}
	p.failHere("Unable to parse.")
	return nil
}

func (p *parser) sequenceItem(leading int, value string) (item any) {
	if strings.HasPrefix(value, "!") {
		value = moveAnchorBeforeTag(value)
	}
	ref, isRef := "", false
	if match := reference.FindStringSubmatch(value); match != nil {
		ref, value, isRef = match[1], match[2], true
		p.parsing = append(p.parsing, ref)
	}
	if strings.HasPrefix(value, "? ") {
		p.failHere("Complex mappings are not supported.")
	}
	trimmed := trimSpaces(value)
	switch {
	case strings.HasPrefix(trimmed, "-"):
		number := p.realLine()
		indentation := leading + 1
		block := php.Substr(p.line, indentation)
		embedded := p.nextBlock(indentation, true)
		if number != p.realLine() {
			block += "\n" + embedded
		}
		item = p.parseBlock(number, block)
	case trimmed == "" || trimmed[0] == '#':
		number := p.realLine() + 1
		item = p.parseBlock(number, p.nextBlock(-1, true))
	default:
		tag, tagged := p.lineTag(trimmed, true)
		switch {
		case tagged:
			number := p.realLine() + 1
			item = Tagged{Tag: tag, Value: p.parseBlock(number, p.nextBlock(-1, true))}
		case tagWithBlockScalar.MatchString(value):
			item = p.value(value, "sequence")
		case value[0] == '!' || startsMapping(value):
			number := p.realLine()
			block := value
			if p.nextIsIndented() || p.nextIsInBlockScalar(block) {
				block += "\n" + p.nextBlock(p.indentation()+leading+1, false)
			}
			item = p.parseBlock(number, block)
		default:
			item = p.value(value, "sequence")
		}
	}
	if isRef {
		p.refs[ref] = php.CloneValue(item)
		p.parsing = p.parsing[:len(p.parsing)-1]
	}
	return item
}

func (p *parser) mappingItem(data *php.Array, rawKey, value string, hasValue bool, allowOverwrite *bool) {
	if strings.HasPrefix(value, "!") {
		value = moveAnchorBeforeTag(value)
	}
	var key any
	p.located(func() {
		i := 0
		key, _ = p.scalar(rawKey, "", &i, true)
	})
	switch key.(type) {
	case string, int:
	case float64:
		p.failHere("Numeric keys are not supported. Quote your evaluable mapping keys instead.")
	default:
		p.failHere("Non-string keys are not supported. Quote your evaluable mapping keys instead.")
	}

	mergeKey := phpvalue.TrimRight(rawKey) == "<<"
	match := reference.FindStringSubmatch(value)
	if mergeKey && match == nil {
		*allowOverwrite = true
		p.mergeValue(data, value, hasValue)
		return
	}
	ref, isRef := "", false
	if !mergeKey && match != nil {
		ref, value, isRef = match[1], match[2], true
		p.parsing = append(p.parsing, ref)
	}

	set := func(line int, item any) {
		if !*allowOverwrite && data.Has(key) {
			fail(line+1, p.line, `Duplicate key "%s" detected.`, php.String(key))
		}
		data.Set(key, item)
	}
	nested := value == "" || value[0] == '#'
	tag, tagged := "", false
	if !nested {
		tag, tagged = p.lineTag(value, true)
		nested = tagged || mergeKey
	}
	switch {
	case !nested:
		item := p.value(phpvalue.TrimRight(value), "mapping")
		set(p.realLine(), item)
	case !p.nextIsIndented() && !p.nextIsUnindentedCollection():
		if tagged {
			set(p.realLine(), Tagged{Tag: tag, Value: ""})
		} else {
			set(p.realLine(), nil)
		}
	default:
		number := p.realLine()
		item := p.parseBlock(number+1, p.nextBlock(-1, false))
		if mergeKey {
			p.refs[match[1]] = php.CloneValue(item)
			nestedArray, ok := mergeable(item)
			if !ok {
				p.failHere("YAML merge keys used with a scalar value instead of an array.")
			}
			data.Union(nestedArray)
			return
		}
		if data.Get(key) == nil {
			number = p.realLine()
		}
		if tagged {
			item = Tagged{Tag: tag, Value: item}
		}
		set(number, item)
	}
	if isRef {
		p.refs[ref] = php.CloneValue(data.Get(key))
		p.parsing = p.parsing[:len(p.parsing)-1]
	}
}

func (p *parser) mergeValue(data *php.Array, value string, hasValue bool) {
	if strings.HasPrefix(value, "*") {
		refName := stripComment(phpvalue.TrimRight(value)[1:])
		p.requireReference(refName, p.realLine()+1)
		refValue := p.refs[refName]
		p.countAlias(refValue, p.realLine()+1, p.line)
		refArray, ok := mergeable(refValue)
		if !ok {
			p.failHere("YAML merge keys used with a scalar value instead of an array.")
		}
		data.Union(refArray.Clone())
		return
	}
	number := p.realLine()
	if !hasValue || value == "" {
		value = p.nextBlock(-1, false)
	}
	parsed, ok := mergeable(p.parseBlock(number+1, value))
	if !ok {
		p.failHere("YAML merge keys used with a scalar value instead of an array.")
	}
	if !mergeSequence.MatchString(value) {
		data.Union(parsed)
		return
	}
	for _, item := range parsed.Values() {
		array, ok := mergeable(item)
		if !ok {
			snippet := ""
			if php.IsScalar(item) {
				snippet = php.String(item)
			}
			fail(p.realLine()+1, snippet, "Merge items must be arrays.")
		}
		data.Union(array)
	}
}

func (p *parser) requireReference(name string, line int) {
	if _, ok := p.refs[name]; ok {
		return
	}
	if position := slices.Index(p.parsing, name); position >= 0 {
		circle := append(slices.Clone(p.parsing[position:]), name)
		fail(p.current+1, p.line, `Circular reference [%s] detected for reference "%s".`, strings.Join(circle, ", "), name)
	}
	fail(line, p.line, `Reference "%s" does not exist.`, name)
}

func (p *parser) parseBlock(offset int, text string) any {
	child := &parser{state: p.state, offset: offset, total: p.total, refs: p.refs, parsing: slices.Clone(p.parsing)}
	p.enter(offset+1, p.line)
	value := child.parse(text)
	p.leave()
	return value
}

func (p *parser) indentation() int { return len(p.line) - len(trimSpaces(p.line)) }

// nextBlock returns the lines that are nested below the current line. Pass -1
// to take the indentation of the first line with content.
func (p *parser) nextBlock(indentation int, inSequence bool) string {
	oldIndentation := p.indentation()
	if !p.next() {
		return ""
	}
	contentLine, hasContentLine := "", false
	newIndent := indentation
	if indentation < 0 {
		movements := 0
		for {
			if !p.isEmpty() {
				newIndent = p.indentation()
				contentLine, hasContentLine = p.line[newIndent:], true
				break
			}
			if !p.next() {
				break
			}
			movements++
		}
		for range movements {
			p.previous()
		}
		if !p.isEmpty() && newIndent == 0 && !p.isUnindentedItem() {
			p.failHere("Indentation problem.")
		}
	}
	cut := max(newIndent, 0)
	var data []string
	switch {
	case p.indentation() >= newIndent:
		data = append(data, php.Substr(p.line, cut))
	case p.isEmpty():
		data = append(data, p.line)
	default:
		p.previous()
		return ""
	}
	if !hasContentLine {
		contentLine = data[0]
	}
	if inSequence && oldIndentation == newIndent && strings.HasPrefix(contentLine, "-") {
		p.previous()
		return ""
	}
	unindented := p.isUnindentedItem()
	comment := p.isComment()
	for p.next() {
		if comment && !unindented {
			unindented = p.isUnindentedItem()
			comment = p.isComment()
		}
		indent := p.indentation()
		if unindented && !p.isEmpty() && !p.isUnindentedItem() && newIndent == indent {
			p.previous()
			break
		}
		if p.isBlank() || indent >= newIndent {
			data = append(data, php.Substr(p.line, cut))
			continue
		}
		if p.isComment() {
			data = append(data, p.line)
			continue
		}
		if indent != 0 {
			p.failHere("Indentation problem.")
		}
		p.previous()
		break
	}
	return strings.Join(data, "\n")
}

func (p *parser) hasMore() bool { return len(p.lines)-1 > p.current }

func (p *parser) next() bool {
	if !p.hasMore() {
		return false
	}
	p.current++
	p.line = p.lines[p.current]
	return true
}

func (p *parser) previous() {
	if p.current >= 1 {
		p.current--
		p.line = p.lines[p.current]
	}
}

func (p *parser) value(value, context string) (result any) {
	if strings.HasPrefix(value, "*") {
		name := stripComment(value[1:])
		p.requireReference(name, p.current+1)
		p.countAlias(p.refs[name], p.realLine()+1, p.line)
		return php.CloneValue(p.refs[name])
	}
	if match := blockScalar.FindStringSubmatch(value); match != nil {
		modifiers := match[3]
		text := p.blockScalar(match[2], modifierDigits.ReplaceAllString(modifiers, ""), php.Int(nonDigits.ReplaceAllString(modifiers, "")))
		switch match[1] {
		case "", "!!str":
			return text
		case "!!binary":
			return p.binary(text)
		case "!!float":
			return php.Float(text)
		}
		return Tagged{Tag: match[1][1:], Value: text}
	}
	p.located(func() {
		cursor := len(phpvalue.TrimRight(p.line)) - len(phpvalue.TrimRight(value))
		switch charAt(value, 0) {
		case '{', '[':
			result = p.inline(p.lexStructure(&cursor, closing(value[0]), true))
			return
		case '"', '\'':
			result = p.inline(p.lexQuoted(&cursor))
			rest := php.Substr(p.line, cursor)
			if !optionalLineComment.MatchString(rest) && rest != "0" {
				fail(-1, "", `Unexpected characters near "%s".`, rest)
			}
			return
		}
		var lines []string
		for p.next() {
			if p.indentation() == 0 {
				p.previous()
				break
			}
			if p.isComment() {
				break
			}
			if context == "mapping" && strings.Contains(p.line, ": ") {
				p.failHere("A colon cannot be used in an unquoted mapping value.")
			}
			lines = append(lines, phpvalue.Trim(p.line))
		}
		blank := false
		for _, line := range lines {
			switch {
			case line == "":
				value += "\n"
			case blank:
				value += line
			default:
				value += " " + line
			}
			blank = line == ""
		}
		p.state.line = p.realLine()
		result = p.inline(value)
		if text, ok := result.(string); ok && context == "mapping" && charAt(value, 0) != '!' && strings.Contains(text, ": ") {
			p.failHere("A colon cannot be used in an unquoted mapping value.")
		}
	})
	return result
}

func (p *parser) blockScalar(style, chomping string, indentation int) string {
	more := p.next()
	if !more {
		return ""
	}
	blank := p.isBlank()
	var lines []string
	for more && blank && (indentation == 0 || len(p.line) <= indentation) {
		if more = p.next(); more {
			lines = append(lines, "")
			blank = p.isBlank()
		}
	}
	if indentation == 0 {
		indentation = p.indentation()
	}
	if !more || indentation == 0 || p.indentation() < indentation {
		if more {
			p.previous()
		} else if !p.isLastLineOfDocument() {
			lines = append(lines, "")
		}
		if chomping == "+" {
			return strings.Repeat("\n", len(lines))
		}
		return ""
	}
	for more && (blank || p.indentation() >= indentation) {
		lines = append(lines, php.Substr(p.line, indentation))
		if more = p.next(); more {
			blank = p.isBlank()
		}
	}
	if more {
		lines = append(lines, "")
		p.previous()
	} else if !p.isLastLineOfDocument() {
		lines = append(lines, "")
	}

	text := strings.Join(lines, "\n")
	if style == ">" {
		text = fold(lines)
	}
	switch {
	case chomping == "" && strings.HasSuffix(text, "\n"):
		text = strings.TrimRight(text, "\n") + "\n"
	case chomping == "-":
		text = strings.TrimRight(text, "\n")
	}
	return text
}

func fold(lines []string) string {
	var text strings.Builder
	indented, first, blank := false, true, false
	for i, line := range lines {
		switch {
		case line == "":
			text.WriteByte('\n')
			blank = true
			continue
		case line[0] == ' ' || line[0] == '\t':
			if !first {
				text.WriteByte('\n')
			}
			text.WriteString(line)
			indented = true
		case indented:
			text.WriteString("\n" + line)
			indented = false
		case blank || i == 0:
			text.WriteString(line)
		default:
			text.WriteString(" " + line)
		}
		first, blank = false, false
	}
	return text.String()
}

// lookAhead runs check on the next line with content and moves back.
func (p *parser) lookAhead(check func(indentation int) bool) bool {
	indentation := p.indentation()
	movements := 0
	found := false
	for p.next() {
		movements++
		if !p.isEmpty() {
			found = check(indentation)
			break
		}
	}
	for range movements {
		p.previous()
	}
	return found
}

func (p *parser) nextIsIndented() bool {
	return p.lookAhead(func(indentation int) bool { return p.indentation() > indentation })
}

func (p *parser) nextIsUnindentedCollection() bool {
	return p.lookAhead(func(indentation int) bool { return p.indentation() == indentation && p.isUnindentedItem() })
}

func (p *parser) nextIsInBlockScalar(value string) bool {
	if !p.hasMore() || !blockScalarInValue.MatchString(value) {
		return false
	}
	next := p.lines[p.current+1]
	return trimSpaces(next) == "" || len(next)-len(trimSpaces(next)) > p.indentation()
}

func (p *parser) isEmpty() bool   { return p.isBlank() || p.isComment() }
func (p *parser) isBlank() bool   { return trimSpaces(p.line) == "" }
func (p *parser) isComment() bool { return strings.HasPrefix(trimSpaces(p.line), "#") }

func (p *parser) isUnindentedItem() bool {
	return phpvalue.TrimRight(p.line) == "-" || strings.HasPrefix(p.line, "- ")
}

func (p *parser) isLastLineOfDocument() bool { return p.realLine() >= p.total-1 }

func (p *parser) cleanup(text string) (string, bool) {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	if p.total < 0 {
		text = strings.TrimPrefix(text, "\uFEFF")
	}
	text = p.removeLeading(leadingLines, text)
	if p.total >= 0 {
		return text, false
	}
	text, marker := removeStartMarker(text)
	text = rootAnchor.ReplaceAllString(text, "$1")
	offset := p.offset
	text = p.removeLeading(leadingEmptyLines, text)
	contentOnStartMarker := marker && offset == p.offset
	text = documentEnd.ReplaceAllString(text, "")
	if at := documentMarker.FindStringIndex(text); at != nil {
		fail(p.offset+strings.Count(text[:at[0]], "\n")+1, text[at[0]:at[1]], "Multiple documents are not supported.")
	}
	return text, contentOnStartMarker
}

// removeStartMarker removes "---" with a directive or node properties that stand alone behind it.
func removeStartMarker(text string) (string, bool) {
	rest, found := strings.CutPrefix(text, "---")
	if !found {
		return text, false
	}
	if rest == "" || rest[0] == '\n' {
		return rest, true
	}
	content := strings.TrimLeft(rest, " \t")
	if len(content) == len(rest) {
		return text, false
	}
	untilLineEnd := func(s string) string {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			return s[i:]
		}
		return ""
	}
	if strings.HasPrefix(content, "%") {
		return untilLineEnd(content), true
	}
	properties := content
	for {
		length := 0
		switch charAt(properties, 0) {
		case '!', '&':
			if length = strings.IndexAny(properties, " \t\n"); length < 0 {
				length = len(properties)
			}
		case '|', '>':
			length = len(properties) - len(strings.TrimLeft(properties[1:], "-+0123456789"))
		}
		if length == 0 {
			break
		}
		properties = strings.TrimLeft(properties[length:], " \t")
	}
	if properties != content && (properties == "" || properties[0] == '#' || properties[0] == '\n') {
		return properties, true
	}
	return content, true
}

func (p *parser) removeLeading(pattern *regexp.Regexp, text string) string {
	at := pattern.FindStringIndex(text)
	if at == nil {
		return text
	}
	p.offset += strings.Count(text[:at[1]], "\n")
	return text[at[1]:]
}

func moveAnchorBeforeTag(value string) string {
	if strings.HasPrefix(value, "!!") {
		return value
	}
	return anchorAfterTag.ReplaceAllString(value, "$2 $1")
}

// stripComment cuts a value before white space that is followed by "#".
func stripComment(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' && s[i] != '\t' {
			continue
		}
		start := i
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i < len(s) && s[i] == '#' {
			return s[:start]
		}
	}
	return s
}

// lineTag returns a tag that stands alone in front of a nested block. It fails when custom tags are off.
func (p *parser) lineTag(value string, nextLineCheck bool) (tag string, found bool) {
	if !strings.HasPrefix(value, "!") {
		return "", false
	}
	match := lineTag.FindStringSubmatch(value)
	if match == nil {
		return "", false
	}
	if nextLineCheck && !p.nextIsIndented() && (p.isUnindentedItem() || !p.nextIsUnindentedCollection()) {
		return "", false
	}
	tag = match[1][1:]
	if tag[0] == '!' {
		if !nextLineCheck && (tag == "!str" || tag == "!binary") && !p.nextIsIndented() {
			return "", false
		}
		fail(p.realLine()+1, value, `The built-in tag "!%s" is not implemented.`, tag)
	}
	if !p.tags {
		fail(p.realLine()+1, value, `Tags support is not enabled. You must use the flag "Yaml::PARSE_CUSTOM_TAGS" to use "%s".`, match[1])
	}
	return tag, true
}

func (p *parser) lexQuoted(cursor *int) string {
	quote := p.line[*cursor]
	value := string(quote)
	*cursor++
	newline, backslash := true, false
	for number := 1; ; number++ {
		if number > 1 {
			*cursor += len(p.line[*cursor:]) - len(strings.TrimLeft(p.line[*cursor:], " \t"))
		}
		blank := strings.Trim(p.line, " \t") == ""
		if blank {
			value += "\n"
		} else if !newline && !backslash {
			value += " "
		}
		line := ""
		escaped := 0
		for ; *cursor < len(p.line); *cursor++ {
			c := p.line[*cursor]
			if c == '\\' && quote == '"' {
				if *cursor++; *cursor < len(p.line) {
					line += `\` + string(p.line[*cursor:*cursor+1])
					escaped = len(line)
				}
				continue
			}
			if c != quote {
				line += p.line[*cursor : *cursor+1]
				continue
			}
			if quote == '\'' && charAt(p.line, *cursor+1) == '\'' {
				*cursor++
				line += "''"
				continue
			}
			*cursor++
			return value + line + string(quote)
		}
		backslashes := len(p.line) - len(strings.TrimRight(p.line, `\`))
		newline = blank
		backslash = !blank && quote == '"' && backslashes%2 == 1
		if !newline && !backslash {
			line = line[:escaped] + strings.TrimRight(line[escaped:], " \t")
		}
		value += line
		if p.hasMore() {
			*cursor = 0
		}
		if !p.next() {
			fail(-1, "", "Malformed inline YAML string.")
		}
	}
}

func (p *parser) lexStructure(cursor *int, closingTag byte, untilLineEnd bool) string {
	p.enter(p.realLine()+1, p.line)
	defer p.leave()
	value := p.line[*cursor : *cursor+1]
	*cursor++
	for {
		p.skipWhitespace(cursor)
	line:
		for *cursor < len(p.line) {
			switch c := p.line[*cursor]; c {
			case '"', '\'':
				value += p.lexQuoted(cursor)
			case ':', ',':
				value += string(c)
				*cursor++
			case '{', '[':
				value += p.lexStructure(cursor, closing(c), false)
			case '&', '*':
				start := *cursor
				for *cursor++; *cursor < len(p.line) && !strings.ContainsRune(" \t,[]{}", rune(p.line[*cursor])); *cursor++ {
				}
				value += p.line[start:*cursor]
			case closingTag:
				value += string(c)
				*cursor++
				rest := php.Substr(p.line, *cursor)
				if content := trimSpaces(rest); untilLineEnd && content != "" && content[0] != '#' {
					fail(-1, "", `Unexpected token "%s".`, phpvalue.Trim(rest))
				}
				return value
			case '#':
				break line
			default:
				value += p.lexPlain(cursor)
			}
			if p.skipWhitespace(cursor) {
				value += " "
			}
		}
		if p.hasMore() {
			*cursor = 0
		}
		if !p.next() {
			fail(-1, "", "Malformed inline YAML string.")
		}
	}
}

func (p *parser) lexPlain(cursor *int) string {
	start := *cursor
	for ; *cursor < len(p.line); *cursor++ {
		c := p.line[*cursor]
		if strings.ContainsRune("[]{},:", rune(c)) || ((c == ' ' || c == '\t') && charAt(p.line, *cursor+1) == '#') {
			break
		}
	}
	if *cursor == start {
		fail(-1, "", "Malformed unquoted YAML string.")
	}
	return p.line[start:*cursor]
}

func (p *parser) skipWhitespace(cursor *int) bool {
	skipped := false
	for {
		rest := php.Substr(p.line, *cursor)
		length := len(rest) - len(strings.TrimLeft(rest, " \t"))
		skipped = skipped || length > 0
		*cursor += length
		if *cursor < len(p.line) {
			return skipped
		}
		if p.hasMore() {
			*cursor = 0
		}
		if !p.next() {
			return skipped
		}
	}
}

var infinity = math.Inf(1)
