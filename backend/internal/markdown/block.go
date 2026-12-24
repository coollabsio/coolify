// Package markdown renders Markdown like Illuminate\Mail\Markdown::parse(): CommonMark and tables of
// league/commonmark, with raw HTML and without unsafe links.
package markdown

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type kind int

const (
	document kind = iota
	quote
	list
	item
	paragraph
	heading
	code
	fence
	htmlBlock
	rule
	table
)

// block is a node of the document together with its parser state.
type block struct {
	kind        kind
	parent      *block
	children    []*block
	start, end  int
	lines       []string // Content of code, HTML and table rows.
	content     string   // Heading text.
	level       int      // Heading level, fence length or HTML block type.
	marker      byte     // Fence character, or list bullet or delimiter.
	offset      int      // Indent of a fence or a list marker.
	padding     int
	ordered     bool
	first       int
	tight       bool
	done        bool // HTML block found its end.
	lazy        bool // Table: the next line can continue it.
	columns     []string
	header      []string
	definitions references
	onlyLinks   bool // Paragraph with only link definitions.
}

func (b *block) container() bool { return b.kind <= item }

func (b *block) canContain(child *block) bool {
	switch b.kind {
	case document, quote:
		return true
	case list:
		return child.kind == item
	case item:
		return child.kind != item
	}
	return false
}

func (b *block) canContinueLazily() bool { return b.kind == paragraph || b.kind == table && b.lazy }

type parser struct {
	open   []*block
	links  map[string]link
	number int
	tables bool
}

// Render converts text to HTML.
func Render(text string) string { return render(text, true) }

// RenderPage is Spatie\LaravelMarkdown\MarkdownRenderer::toHtml(): CommonMark without tables, with an id for each heading.
// The Coolify image has no Shiki, so PHP cannot highlight code: it gives the code element without <pre>.
func RenderPage(text string) string { return render(text, false) }

func render(text string, mail bool) string {
	p := &parser{links: map[string]link{}, open: []*block{{kind: document}}, tables: mail}
	root := p.open[0]
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for i, line := range lines {
		p.number = i + 1
		p.line(strings.ReplaceAll(line, "\x00", "�"))
	}
	p.close(len(p.open), p.number)
	r := renderer{links: p.links, mail: mail}
	html := r.blocks(root.children, false)
	if html == "" {
		return ""
	}
	return html + "\n"
}

func (p *parser) active() *block { return p.open[len(p.open)-1] }

func (p *parser) line(text string) {
	c := &cursor{line: text}
	matches := 1
	for ; matches < len(p.open); matches++ {
		next := *c
		found, finished := p.open[matches].resume(&next)
		if finished {
			p.close(len(p.open)-matches, p.number)
			return
		}
		if !found {
			break
		}
		*c = next
	}
	unmatched := len(p.open) - matches
	current := p.open[matches-1]
	started := false
	for try := current.kind == paragraph || current.container(); try; {
		if c.blank() {
			c.pos = len(c.line)
			break
		}
		next := *c
		blocks, replace := p.begin(&next, current)
		if blocks == nil {
			c.skipSpace()
			break
		}
		*c = next
		started = true
		if unmatched > 0 {
			p.close(unmatched, p.number-1)
			unmatched = 0
		}
		startLine := p.number
		if replace {
			old := p.active()
			p.open = p.open[:len(p.open)-1]
			p.define(old)
			old.parent.children = old.parent.children[:len(old.parent.children)-1]
			startLine = old.start
		}
		for _, b := range blocks {
			p.add(b, startLine)
			current, try = b, b.container()
		}
	}
	if !started && !c.blank() && p.active().canContinueLazily() {
		p.active().addLine(c.rest())
		return
	}
	if unmatched > 0 {
		p.close(unmatched, p.number-1)
	}
	if !current.container() {
		p.active().addLine(c.rest())
	} else if !c.blank() {
		p.add(&block{kind: paragraph}, p.number)
		p.active().addLine(c.rest())
	}
}

func (p *parser) add(b *block, startLine int) {
	b.start = startLine
	for !p.active().canContain(b) {
		p.close(1, startLine-1)
	}
	b.parent = p.active()
	b.parent.children = append(b.parent.children, b)
	p.open = append(p.open, b)
}

func (p *parser) define(b *block) {
	if b.kind != paragraph {
		return
	}
	for _, found := range b.definitions.finish() {
		if key := normalizeLabel(found.label); p.links[key] == (link{}) {
			p.links[key] = found
		}
	}
}

func (p *parser) close(count, endLine int) {
	for range count {
		b := p.active()
		p.open = p.open[:len(p.open)-1]
		p.define(b)
		b.end = endLine
		b.finish()
	}
}

func (b *block) finish() {
	switch b.kind {
	case paragraph:
		b.onlyLinks = b.definitions.found && b.definitions.paragraph == ""
	case code:
		for len(b.lines) > 0 && strings.Trim(b.lines[len(b.lines)-1], " \t") == "" {
			b.lines = b.lines[:len(b.lines)-1]
		}
		b.end = b.start + len(b.lines) - 1
	case item:
		b.end = b.start
		if n := len(b.children); n > 0 {
			b.end = b.children[n-1].end
		}
	case list:
		b.tight = !b.loose()
		if n := len(b.children); n > 0 {
			b.end = b.children[n-1].end
		}
	}
}

func (b *block) loose() bool {
	blankAfter := func(blocks []*block, i int) bool { return i+1 < len(blocks) && blocks[i].end != blocks[i+1].start-1 }
	for i, child := range b.children {
		if blankAfter(b.children, i) {
			return true
		}
		for j := range child.children {
			if blankAfter(child.children, j) {
				return true
			}
		}
	}
	return false
}

var (
	closingFence = regexp.MustCompile("^(?:`{3,}|~{3,})[ \t]*$")
	htmlClose    = []*regexp.Regexp{
		1: regexp.MustCompile(`(?i)</(?:script|pre|textarea|style)>`), 2: regexp.MustCompile(`-->`),
		3: regexp.MustCompile(`\?>`), 4: regexp.MustCompile(`>`), 5: regexp.MustCompile(`\]\]>`),
	}
)

// resume tells whether the open block continues on this line, or ends with it.
func (b *block) resume(c *cursor) (found, finished bool) {
	switch b.kind {
	case list:
		return true, false
	case quote:
		if c.indented() || c.next() != '>' {
			return false, false
		}
		c.skipQuoteMarker()
		return true, false
	case item:
		if c.blank() {
			c.skipSpace()
			return len(b.children) > 0, false
		}
		if c.indent() < b.offset+b.padding {
			return false, false
		}
		c.advance(b.offset+b.padding, true)
		return true, false
	case paragraph:
		return !c.blank(), false
	case code:
		if c.indented() {
			c.advance(4, true)
			return true, false
		}
		if c.blank() {
			c.skipSpace()
			return true, false
		}
	case fence:
		if !c.indented() && c.next() == b.marker {
			line := c.line[c.nonSpace():]
			if closingFence.MatchString(line) && len(strings.TrimRight(line, " \t")) >= b.level {
				return false, true
			}
		}
		for i := 0; i < b.offset && c.space(); i++ {
		}
		return true, false
	case htmlBlock:
		return !b.done && !(c.blank() && b.level >= 6), false
	case table:
		b.lazy = strings.Trim(c.rest(), " \t") != "|"
	}
	return false, false
}

func (b *block) addLine(line string) {
	switch b.kind {
	case paragraph:
		b.definitions.parse(line)
	case code, fence:
		b.lines = append(b.lines, line)
	case htmlBlock:
		if len(b.lines) == 1 && b.lines[0] == "" {
			b.lines = nil
		}
		b.lines = append(b.lines, line)
		if b.level <= 5 && htmlClose[b.level].MatchString(line) {
			b.done = true
		}
	case table:
		b.lazy = false
		b.lines = append(b.lines, line) // The first line is the separator.
	}
}

const attribute = `(?:[ \t\n\v\f\r]+[A-Za-z_:][A-Za-z0-9:._-]*(?:[ \t\n\v\f\r]*=[ \t\n\v\f\r]*(?:[^"'=<>` + "`" + `\x00-\x20]+|'[^']*'|"[^"]*"))?)`
const htmlTag = `(?:<[A-Za-z][A-Za-z0-9-]*` + attribute + `*[ \t\n\v\f\r]*/?>|</[A-Za-z][A-Za-z0-9-]*[ \t\n\v\f\r]*>)`

var (
	letter       = regexp.MustCompile(`^\pL`)
	atxHeading   = regexp.MustCompile(`^#{1,6}(?:[ \t]+|$)`)
	onlyHashes   = regexp.MustCompile(`^[ \t]*#+[ \t]*$`)
	closingHash  = regexp.MustCompile(`[ \t]+#+[ \t]*$`)
	setext       = regexp.MustCompile(`^(?:=+|-+)[ \t]*$`)
	openingFence = regexp.MustCompile("^[ \t]*(`{3,}|~{3,})")
	orderedList  = regexp.MustCompile(`^(\d{1,9})([.)])`)
	htmlOpen     = []*regexp.Regexp{
		1: regexp.MustCompile(`(?i)^<(?:script|pre|textarea|style)(?:[ \t\n\v\f\r]|>|$)`), 2: regexp.MustCompile(`^<!--`),
		3: regexp.MustCompile(`^<[?]`), 4: regexp.MustCompile(`(?i)^<![A-Z]`), 5: regexp.MustCompile(`(?i)^<!\[CDATA\[`),
		6: regexp.MustCompile(`(?i)^</?(?:address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|details|dialog|dir|div|dl|dt|fieldset|figcaption|figure|footer|form|frame|frameset|h[123456]|head|header|hr|html|iframe|legend|li|link|main|menu|menuitem|nav|noframes|ol|optgroup|option|p|param|section|source|summary|table|tbody|td|tfoot|th|thead|title|tr|track|ul)(?:[ \t\n\v\f\r]|/?>|$)`),
		7: regexp.MustCompile(`(?i)^` + htmlTag + `[ \t\n\v\f\r]*$`),
	}
)

// begin returns the blocks that start here. replace means that they take the place of the open paragraph.
func (p *parser) begin(c *cursor, matched *block) (blocks []*block, replace bool) {
	text := ""
	if matched.kind == paragraph {
		text = matched.definitions.paragraph
	}
	if c.indented() {
		if p.active().kind == paragraph {
			return nil, false
		}
		c.advance(4, true)
		return []*block{{kind: code}}, false
	}
	next := c.next()
	rest := c.line[c.nonSpace():]
	if letter.MatchString(rest) {
		return nil, false
	}
	if next == '>' {
		c.skipQuoteMarker()
		return []*block{{kind: quote}}, false
	}
	if match := atxHeading.FindString(rest); match != "" {
		content := onlyHashes.ReplaceAllString(rest[len(match):], "")
		content = closingHash.ReplaceAllString(content, "")
		c.pos = len(c.line)
		return []*block{{kind: heading, level: len(strings.TrimRight(match, " \t")), content: content}}, false
	}
	if text != "" && setext.MatchString(rest) {
		level := 2
		if next == '=' {
			level = 1
		}
		c.pos = len(c.line)
		return []*block{{kind: heading, level: level, content: text}}, true
	}
	if match := openingFence.FindStringSubmatch(c.rest()); match != nil && (match[1][0] == '~' || !strings.Contains(c.rest()[len(match[0]):], "`")) {
		b := &block{kind: fence, level: len(match[1]), marker: match[1][0], offset: c.indent()}
		c.skipSpace()
		c.advance(len(match[1]), false)
		return []*block{b}, false
	}
	if next == '<' {
		for level := 1; level <= 7; level++ {
			if htmlOpen[level].MatchString(rest) && (level < 7 || matched.kind != paragraph && !p.active().canContinueLazily()) {
				return []*block{{kind: htmlBlock, level: level}}, false
			}
		}
	}
	if next == '*' || next == '-' || next == '_' {
		if strings.Trim(rest, string(next)+" \t") == "" && strings.Count(rest, string(next)) >= 3 {
			c.pos = len(c.line)
			return []*block{{kind: rule}}, false
		}
	}
	if b := listItem(c, rest, matched.kind == paragraph); b != nil {
		if matched.kind == list && matched.ordered == b.ordered && matched.marker == b.marker {
			return []*block{b}, false
		}
		return []*block{{kind: list, ordered: b.ordered, marker: b.marker, first: b.first, offset: b.offset, padding: b.padding}, b}, false
	}
	if p.tables && text != "" {
		if blocks := startTable(rest, text); blocks != nil {
			c.pos = len(c.line)
			return blocks, true
		}
	}
	return nil, false
}

func listItem(c *cursor, rest string, inParagraph bool) *block {
	b := &block{kind: item, offset: c.indent()}
	width := 1
	if next := rest[0]; next == '*' || next == '+' || next == '-' {
		b.marker = next
	} else if match := orderedList.FindStringSubmatch(rest); match != nil {
		b.ordered, b.marker, width = true, match[2][0], len(match[0])
		b.first, _ = strconv.Atoi(match[1])
		if inParagraph && b.first != 1 {
			return nil
		}
	} else {
		return nil
	}
	if len(rest) > width && rest[width] != ' ' && rest[width] != '\t' {
		return nil
	}
	if inParagraph && strings.Trim(rest[width:], " \t\f\v\r\n") == "" {
		return nil
	}
	c.skipSpace()
	c.advance(width, true)
	before := *c
	for c.column-before.column < 5 && c.space() {
	}
	spaces := c.column - before.column
	if spaces >= 5 || spaces < 1 || c.pos >= len(c.line) {
		*c = before
		c.space()
		spaces = 1
	}
	b.padding = width + spaces
	return b
}

func startTable(separator, text string) []*block {
	columns := tableColumns(separator)
	if len(columns) == 0 {
		return nil
	}
	cut := strings.LastIndexByte(text, '\n')
	header := splitRow(text[cut+1:])
	if len(header) != len(columns) {
		return nil
	}
	blocks := []*block{{kind: table, columns: columns, header: header}}
	if cut >= 0 {
		before := &block{kind: paragraph}
		before.addLine(text[:cut])
		blocks = slices.Insert(blocks, 0, before)
	}
	return blocks
}

func tableColumns(line string) (columns []string) {
	pipes, valid := 0, false
	for i := 0; i < len(line); {
		switch line[i] {
		case '|':
			i++
			if pipes++; pipes > 1 {
				return nil
			}
			valid = true
		case '-', ':':
			if pipes == 0 && len(columns) > 0 {
				return nil
			}
			left := line[i] == ':'
			if left {
				i++
			}
			dashes := len(line[i:]) - len(strings.TrimLeft(line[i:], "-"))
			if dashes == 0 {
				return nil
			}
			i += dashes
			right := i < len(line) && line[i] == ':'
			if right {
				i++
			}
			columns = append(columns, map[[2]bool]string{{true, true}: "center", {true, false}: "left", {false, true}: "right"}[[2]bool{left, right}])
			pipes = 0
		case ' ', '\t':
			i++
		default:
			return nil
		}
	}
	if !valid {
		return nil
	}
	return columns
}

func splitRow(line string) (cells []string) {
	line = trim(line)
	var cell strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '|' && i == 0:
		case line[i] == '\\' && i+1 < len(line) && line[i+1] == '|':
			cell.WriteByte('|')
			i++
		case line[i] == '|':
			cells = append(cells, cell.String())
			cell.Reset()
		default:
			cell.WriteByte(line[i])
		}
	}
	if cell.Len() > 0 {
		cells = append(cells, cell.String())
	}
	return cells
}

// trim is trim() of PHP.
func trim(text string) string { return strings.Trim(text, " \t\n\r\x00\x0B") }
