package markdown

import (
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"

	"app/internal/phpvalue"
)

type inlineKind int

const (
	text inlineKind = iota
	softBreak
	hardBreak
	codeSpan
	rawHTML
	emphasis
	strong
	anchor
	image
)

type inline struct {
	kind       inlineKind
	literal    string
	delimiter  bool // Text that can still become markup.
	url, title string
	children   []*inline
}

// delimiter is a run of * or _.
type delimiter struct {
	node              *inline
	char              byte
	length, original  int
	canOpen, canClose bool
	index             int
	previous, next    *delimiter
}

type bracket struct {
	node          *inline
	position      int
	image, active bool
	hasNext       bool
	previous      *bracket
}

type inlineParser struct {
	line     string
	pos      int
	nodes    []*inline
	links    map[string]link
	top      *delimiter
	brackets *bracket
}

func parseInlines(content string, links map[string]link) []*inline {
	p := &inlineParser{line: phpvalue.Trim(content), links: links}
	for p.pos < len(p.line) {
		if !p.special() {
			_, size := utf8.DecodeRuneInString(p.line[p.pos:])
			p.plain(p.line[p.pos : p.pos+size])
			p.pos += size
		}
	}
	p.emphasize(-1)
	return p.nodes
}

func (p *inlineParser) append(node *inline) { p.nodes = append(p.nodes, node) }

func (p *inlineParser) plain(literal string) {
	if n := len(p.nodes); n > 0 && p.nodes[n-1].kind == text && !p.nodes[n-1].delimiter {
		p.nodes[n-1].literal += literal
		return
	}
	p.append(&inline{literal: literal})
}

var (
	entity       = regexp.MustCompile(`(?i)^&(?:#x[a-f0-9]{1,6}|#[0-9]{1,7}|[a-z][a-z0-9]{1,31});`)
	emailLink    = regexp.MustCompile("^<([a-zA-Z0-9.!#$%&'*+\\\\/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*)>")
	urlLink      = regexp.MustCompile(`(?i)^<([A-Z][A-Z0-9.+-]{1,31}:[^<>\x00-\x20]*)>`)
	inlineTag    = regexp.MustCompile(`^` + htmlTag)
	labelPattern = regexp.MustCompile(`^\[((?:[^\\\[\]]|\\.)*)\]`)
	escaped      = regexp.MustCompile("(?i)\\\\([!\"#$%&'()*+,./:;<=>?@\\[\\\\\\]^_`{|}~-])|&(?:#x[a-f0-9]{1,6}|#[0-9]{1,7}|[a-z][a-z0-9]{1,31});")
)

const escapable = "!\"#$%&'()*+,./:;<=>?@[\\]^_`{|}~-"

func canEscape(line string, i int) bool {
	return i < len(line) && strings.IndexByte(escapable, line[i]) >= 0
}

func (p *inlineParser) special() bool {
	rest := p.line[p.pos:]
	switch rest[0] {
	case '\n':
		p.newline()
		return true
	case '`':
		return p.codeSpan()
	case '\\':
		switch {
		case strings.HasPrefix(rest, "\\\n"):
			p.append(&inline{kind: hardBreak})
			p.pos += 2
		case canEscape(rest, 1):
			p.append(&inline{literal: rest[1:2]})
			p.pos += 2
		default:
			p.append(&inline{literal: `\`})
			p.pos++
		}
		return true
	case '&':
		match := entity.FindString(rest)
		if match == "" {
			return false
		}
		p.append(&inline{literal: decodeEntity(match)})
		p.pos += len(match)
		return true
	case '<':
		return p.angle(rest)
	case ']':
		return p.closeBracket()
	case '[':
		p.openBracket("[")
		return true
	case '!':
		if !strings.HasPrefix(rest, "![") {
			return false
		}
		p.openBracket("![")
		return true
	case '*', '_':
		p.delimiters(rest)
		return true
	}
	return false
}

func (p *inlineParser) newline() {
	spaces := 0
	if n := len(p.nodes); n > 0 && p.nodes[n-1].kind == text {
		last := p.nodes[n-1]
		trimmed := strings.TrimRight(last.literal, " ")
		spaces = len(last.literal) - len(trimmed)
		// A space from an entity stays.
		before := p.line[:p.pos]
		if typed := len(before) - len(strings.TrimRight(before, " ")); typed > 0 && typed < spaces {
			trimmed, spaces = trimmed+strings.Repeat(" ", spaces-typed), typed
		}
		last.literal = trimmed
	}
	p.pos++
	if spaces >= 2 {
		p.append(&inline{kind: hardBreak})
	} else {
		p.append(&inline{kind: softBreak})
	}
}

func (p *inlineParser) codeSpan() bool {
	if p.pos > 0 && p.line[p.pos-1] == '`' {
		before := p.line[:p.pos-1]
		if slashes := len(before) - len(strings.TrimRight(before, `\`)); slashes != 1 && slashes != 3 {
			return false
		}
	}
	run := func(from int) int { return len(p.line[from:]) - len(strings.TrimLeft(p.line[from:], "`")) }
	length := run(p.pos)
	start := p.pos + length
	if length <= 1000 {
		for from := start; ; {
			offset := strings.IndexByte(p.line[from:], '`')
			if offset < 0 {
				break
			}
			from += offset
			// Runs count in parts of at most 1000.
			size := min(run(from), 1000)
			if size == length {
				literal := strings.ReplaceAll(p.line[start:from], "\n", " ")
				if len(literal) > 1 && literal[0] == ' ' && literal[len(literal)-1] == ' ' && strings.Trim(literal, " ") != "" {
					literal = literal[1 : len(literal)-1]
				}
				p.append(&inline{kind: codeSpan, literal: literal})
				p.pos = from + size
				return true
			}
			from += size
		}
	}
	p.append(&inline{literal: p.line[p.pos:start]})
	p.pos = start
	return true
}

func (p *inlineParser) angle(rest string) bool {
	if match := emailLink.FindStringSubmatch(rest); match != nil {
		p.append(&inline{kind: anchor, url: "mailto:" + encodeURL(match[1]), children: []*inline{{literal: match[1]}}})
		p.pos += len(match[0])
		return true
	}
	if match := urlLink.FindStringSubmatch(rest); match != nil {
		p.append(&inline{kind: anchor, url: encodeURL(match[1]), children: []*inline{{literal: match[1]}}})
		p.pos += len(match[0])
		return true
	}
	literal := ""
	if len(rest) > 1 && (rest[1] == '!' || rest[1] == '?') {
		literal = declaration(rest)
	} else {
		literal = inlineTag.FindString(rest)
	}
	if literal == "" {
		return false
	}
	p.append(&inline{kind: rawHTML, literal: literal})
	p.pos += len(literal)
	return true
}

func declaration(rest string) string {
	opener, end := 0, ""
	switch {
	case strings.HasPrefix(rest, "<!-->"):
		return "<!-->"
	case strings.HasPrefix(rest, "<!--->"):
		return "<!--->"
	case strings.HasPrefix(rest, "<!--"):
		opener, end = 4, "-->"
	case strings.HasPrefix(rest, "<?"):
		opener, end = 2, "?>"
	case strings.HasPrefix(rest, "<![CDATA["):
		opener, end = 9, "]]>"
	case len(rest) > 2 && (rest[2]|0x20) >= 'a' && (rest[2]|0x20) <= 'z':
		opener, end = 3, ">"
	default:
		return ""
	}
	i := strings.Index(rest[opener:], end)
	if i < 0 {
		return ""
	}
	return rest[:opener+i+len(end)]
}

func (p *inlineParser) openBracket(literal string) {
	node := &inline{literal: literal, delimiter: true}
	p.append(node)
	p.pos += len(literal)
	if p.brackets != nil {
		p.brackets.hasNext = true
	}
	p.brackets = &bracket{node: node, position: p.pos, image: literal == "![", active: true, previous: p.brackets}
}

func (p *inlineParser) removeBracket() {
	p.brackets = p.brackets.previous
	if p.brackets != nil {
		p.brackets.hasNext = false
	}
}

func (p *inlineParser) closeBracket() bool {
	opener := p.brackets
	if opener == nil {
		return false
	}
	if !opener.image && !opener.active {
		p.removeBracket()
		return false
	}
	target, end, found := p.inlineTarget(p.pos + 1)
	if !found {
		target, end, found = p.referenceTarget(opener)
	}
	if !found {
		p.removeBracket()
		return false
	}
	p.pos = end
	node := &inline{kind: anchor, url: target.url, title: target.title}
	if opener.image {
		node.kind = image
	}
	at := slices.Index(p.nodes, opener.node)
	for _, child := range p.nodes[at+1:] {
		if child.kind == anchor {
			node.children = append(node.children, child.children...)
		} else {
			node.children = append(node.children, child)
		}
	}
	p.nodes = append(p.nodes[:at:at], node)
	// The delimiters inside of the brackets belong to the new node.
	outer := p.nodes
	p.nodes = node.children
	p.emphasize(opener.position)
	node.children, p.nodes = p.nodes, outer
	p.removeBracket()
	if !opener.image {
		for b := p.brackets; b != nil && b.active; b = b.previous {
			b.active = false
		}
	}
	return true
}

// inlineTarget reads (destination "title") at from.
func (p *inlineParser) inlineTarget(from int) (target link, end int, found bool) {
	line := p.line
	if from >= len(line) || line[from] != '(' {
		return link{}, 0, false
	}
	i := skipSpaceAndNewline(line, from+1)
	url, i, ok := destination(line, i)
	if !ok {
		return link{}, 0, false
	}
	i = skipSpaceAndNewline(line, i)
	title := ""
	if strings.IndexByte(" \t\n\v\f\r", line[i-1]) >= 0 {
		if size := titleLength(line[i:]); size > 0 {
			title = unescape(line[i+1 : i+size-1])
			i += size
		}
	}
	i = skipSpaceAndNewline(line, i)
	if i >= len(line) || line[i] != ')' {
		return link{}, 0, false
	}
	return link{url: url, title: title}, i + 1, true
}

func skipSpaceAndNewline(line string, i int) int {
	spaces := func() {
		for i < len(line) && line[i] == ' ' {
			i++
		}
	}
	if spaces(); i < len(line) && line[i] == '\n' {
		i++
		spaces()
	}
	return i
}

func (p *inlineParser) referenceTarget(opener *bracket) (link, int, bool) {
	from := p.pos + 1
	size, label := 0, ""
	if match := labelPattern.FindStringSubmatch(p.line[from:]); match != nil && len(match[0]) <= 2002 && labelUnits(match[1]) <= 1000 && utf8.RuneCountInString(match[0]) <= 1001 {
		size, label = len(match[0]), match[1]
	}
	if size <= 2 {
		if opener.hasNext {
			return link{}, 0, false
		}
		label = p.line[opener.position:p.pos]
		if utf8.RuneCountInString(label) > 999 {
			return link{}, 0, false
		}
	}
	target, found := p.links[normalizeLabel(label)]
	return target, from + size, found
}

// labelUnits counts the steps of (?:[^\\\[\]]|\\.) in PCRE, which reads bytes.
func labelUnits(label string) (n int) {
	for i := 0; i < len(label); i++ {
		if label[i] == '\\' {
			i++
		}
		n++
	}
	return n
}

func (p *inlineParser) delimiters(rest string) {
	char := rest[0]
	length := len(rest) - len(strings.TrimLeft(rest, string(char)))
	before, after := '\n', '\n'
	if p.pos > 0 {
		before, _ = utf8.DecodeLastRuneInString(p.line[:p.pos])
	}
	p.pos += length
	if p.pos < len(p.line) {
		after, _ = utf8.DecodeRuneInString(p.line[p.pos:])
	}
	space := func(r rune) bool { return unicode.In(r, unicode.Z) || r >= '\t' && r <= '\r' }
	punctuation := func(r rune) bool { return unicode.In(r, unicode.P, unicode.S) }
	left := !space(after) && (!punctuation(after) || space(before) || punctuation(before))
	right := !space(before) && (!punctuation(before) || space(after) || punctuation(after))
	canOpen, canClose := left, right
	if char == '_' {
		canOpen = left && (!right || punctuation(before))
		canClose = right && (!left || punctuation(after))
	}
	node := &inline{literal: rest[:length]}
	p.append(node)
	if !canOpen && !canClose {
		return
	}
	node.delimiter = true
	d := &delimiter{node: node, char: char, length: length, original: length, canOpen: canOpen, canClose: canClose, index: p.pos, previous: p.top}
	if p.top != nil {
		p.top.next = d
	}
	p.top = d
}

func (p *inlineParser) removeDelimiter(d *delimiter) {
	if d.previous != nil {
		d.previous.next = d.next
	}
	if d.next == nil {
		p.top = d.previous
	} else {
		d.next.previous = d.previous
	}
	d.previous, d.next = nil, nil
}

func (p *inlineParser) removeNode(d *delimiter) {
	i := slices.Index(p.nodes, d.node)
	p.nodes = slices.Delete(p.nodes, i, i+1)
	p.removeDelimiter(d)
}

type bottomKey struct {
	char     byte
	canOpen  bool
	original int
	length   int
}

// emphasize turns the delimiters after bottom into emphasis.
func (p *inlineParser) emphasize(bottom int) {
	bottoms := map[bottomKey]int{}
	var closer *delimiter
	for d := p.top; d != nil && d.index > bottom; d = d.previous {
		closer = d
	}
	for closer != nil {
		if !closer.canClose {
			closer = closer.next
			continue
		}
		key := bottomKey{closer.char, closer.canOpen, closer.original % 3, min(closer.length, 2)}
		use, potential := 0, false
		opener := closer.previous
		for ; opener != nil && opener.index > bottom && opener.index >= bottoms[key]; opener = opener.previous {
			if opener.canOpen && opener.char == closer.char {
				potential = true
				if use = delimiterUse(opener, closer); use > 0 {
					break
				}
			}
		}
		if use == 0 {
			bottoms[key] = closer.index
			next := closer.next
			if !potential && !closer.canOpen {
				p.removeDelimiter(closer)
			}
			closer = next
			continue
		}
		opener.length -= use
		closer.length -= use
		opener.node.literal = opener.node.literal[use:]
		closer.node.literal = closer.node.literal[use:]
		for closer.previous != opener {
			p.removeDelimiter(closer.previous)
		}
		node := &inline{kind: emphasis}
		if use == 2 {
			node.kind = strong
		}
		from, to := slices.Index(p.nodes, opener.node), slices.Index(p.nodes, closer.node)
		node.children = slices.Clone(p.nodes[from+1 : to])
		p.nodes = slices.Replace(p.nodes, from+1, to, node)
		if opener.length == 0 {
			p.removeNode(opener)
		}
		if closer.length == 0 {
			next := closer.next
			p.removeNode(closer)
			closer = next
		}
	}
	for p.top != nil && p.top.index > bottom {
		p.removeDelimiter(p.top)
	}
}

func delimiterUse(opener, closer *delimiter) int {
	if (opener.canClose || closer.canOpen) && closer.original%3 != 0 && (opener.original+closer.original)%3 == 0 {
		return 0
	}
	if opener.length >= 2 && closer.length >= 2 {
		return 2
	}
	return 1
}

func decodeEntity(match string) string {
	if match[1] == '#' {
		digits, base := match[2:len(match)-1], 10
		if digits[0] == 'x' || digits[0] == 'X' {
			digits, base = digits[1:], 16
		}
		n, _ := strconv.ParseInt(digits, base, 32)
		if n <= 0 || n > unicode.MaxRune || n >= 0xD800 && n <= 0xDFFF {
			return "�"
		}
		return string(rune(n))
	}
	if match == "&semi;" {
		return ";"
	}
	// Go also decodes a prefix such as &not in &notit;, and leaves the rest with the semicolon.
	if decoded := html.UnescapeString(match); !strings.HasSuffix(decoded, ";") {
		return decoded
	}
	return match
}

func unescape(value string) string {
	return escaped.ReplaceAllStringFunc(value, func(match string) string {
		if match[0] == '\\' {
			return match[1:]
		}
		return decodeEntity(match)
	})
}

var percentEncoded = regexp.MustCompile(`^%[0-9a-fA-F]{2}`)

func encodeURL(url string) string {
	var out strings.Builder
	for i := 0; i < len(url); i++ {
		char := url[i]
		switch {
		case char == '%' && percentEncoded.MatchString(url[i:]):
			out.WriteByte(char)
		case char <= 0x20 || char >= 0x7F || strings.IndexByte("\"%<>[\\]^`{|}", char) >= 0:
			out.WriteString("%" + strings.ToUpper(strconv.FormatInt(int64(char)+0x100, 16)[1:]))
		default:
			out.WriteByte(char)
		}
	}
	return out.String()
}

// link is a definition, or the target of an inline link.
type link struct{ label, url, title string }

var labelSpace = regexp.MustCompile(`[ \t\r\n]+`)

func normalizeLabel(label string) string {
	return cases.Fold().String(labelSpace.ReplaceAllString(phpvalue.Trim(label), " "))
}

// destination reads a link destination at i and returns the position after it.
func destination(line string, i int) (string, int, bool) {
	start := i
	if i < len(line) && line[i] == '<' {
		for i++; ; i++ {
			if i >= len(line) || strings.IndexByte("<\n\x00", line[i]) >= 0 {
				return "", 0, false
			}
			if line[i] == '>' {
				return encodeURL(unescape(line[start+1 : i])), i + 1, true
			}
			if line[i] == '\\' {
				if i++; i >= len(line) || line[i] == '\n' {
					return "", 0, false
				}
			}
		}
	}
	depth := 0
loop:
	for ; i < len(line); i++ {
		switch char := line[i]; {
		case char == '\\' && canEscape(line, i+1):
			i++
		case char == '(':
			if depth++; depth > 32 {
				return "", 0, false
			}
		case char == ')':
			if depth == 0 {
				break loop
			}
			depth--
		case char == ' ' || char >= '\t' && char <= '\r':
			break loop
		}
	}
	if depth != 0 || i == start && (i >= len(line) || line[i] != ')') {
		return "", 0, false
	}
	return encodeURL(unescape(line[start:i])), i, true
}

// titleLength is the length of the quoted title at the start of line, or 0.
func titleLength(line string) int {
	if line == "" || strings.IndexByte(`"'(`, line[0]) < 0 {
		return 0
	}
	end := closingQuote(line[0])
	size := partialTitle(line[1:], end) + 1
	if size == len(line) || line[size] != end {
		return 0
	}
	return size + 1
}

func closingQuote(open byte) byte {
	if open == '(' {
		return ')'
	}
	return open
}

// partialTitle is the length of the text before end, or before a character that no title can have.
func partialTitle(line string, end byte) int {
	for i := 0; i < len(line); i++ {
		switch char := line[i]; {
		case char == '\\' && canEscape(line, i+1):
			i++
		case char == end || char == 0 || end == ')' && char == '(':
			return i
		}
	}
	return len(line)
}
