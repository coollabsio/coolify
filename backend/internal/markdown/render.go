package markdown

import (
	"fmt"
	"regexp"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

type renderer struct {
	links map[string]link
	mail  bool
}

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

func (r renderer) blocks(blocks []*block, tight bool) string {
	var parts []string
	for _, b := range blocks {
		if b.kind != paragraph || !b.onlyLinks {
			parts = append(parts, r.block(b, tight))
		}
	}
	return strings.Join(parts, "\n")
}

func (r renderer) inlines(content string) string {
	var out strings.Builder
	r.write(&out, parseInlines(content, r.links))
	return out.String()
}

// tight is true for the paragraphs of a tight list.
func (r renderer) block(b *block, tight bool) string {
	switch b.kind {
	case quote:
		if content := r.blocks(b.children, false); content != "" {
			return "<blockquote>\n" + content + "\n</blockquote>"
		}
		return "<blockquote>\n</blockquote>"
	case list:
		tag, start := "ul", ""
		if b.ordered {
			tag = "ol"
			if b.first != 1 {
				start = fmt.Sprintf(` start="%d"`, b.first)
			}
		}
		return "<" + tag + start + ">\n" + r.blocks(b.children, b.tight) + "\n</" + tag + ">"
	case item:
		return "<li>" + r.item(b, tight) + "</li>"
	case paragraph:
		content := r.inlines(b.definitions.paragraph)
		if tight {
			return content
		}
		return "<p>" + content + "</p>"
	case heading:
		content, id := r.inlines(b.content), ""
		if !r.mail {
			id = ` id="` + escaper.Replace(php.Slug(content)) + `"`
		}
		return fmt.Sprintf("<h%d%s>%s</h%d>", b.level, id, content, b.level)
	case code:
		return r.code("<code>" + escaper.Replace(strings.Join(b.lines, "\n")+"\n") + "</code>")
	case fence:
		return r.code(fenced(b))
	case htmlBlock:
		return strings.Join(b.lines, "\n")
	case rule:
		return "<hr />"
	}
	return r.table(b)
}

func (r renderer) code(element string) string {
	if r.mail {
		return "<pre>" + element + "</pre>"
	}
	return element
}

func (r renderer) item(b *block, tight bool) string {
	var children []*block
	for _, child := range b.children {
		if child.kind != paragraph || !child.onlyLinks {
			children = append(children, child)
		}
	}
	if len(children) == 0 {
		return ""
	}
	content := r.blocks(children, tight)
	if children[0].kind != paragraph || !tight {
		content = "\n" + content
	}
	if children[len(children)-1].kind != paragraph || !tight {
		content += "\n"
	}
	return content
}

func fenced(b *block) string {
	info, content := "", ""
	if len(b.lines) > 0 {
		info = unescape(phpvalue.Trim(b.lines[0]))
	}
	if len(b.lines) > 1 {
		content = strings.Join(b.lines[1:], "\n") + "\n"
	}
	class := ""
	if words := infoSpace.Split(info, 2); words[0] != "" {
		class = ` class="` + escaper.Replace("language-"+strings.TrimPrefix(words[0], "language-")) + `"`
	}
	return "<code" + class + ">" + escaper.Replace(content) + "</code>"
}

var infoSpace = regexp.MustCompile(`[ \t\n\v\f\r]+`)

func (r renderer) table(b *block) string {
	row := func(tag string, cells []string) string {
		var out []string
		for i, align := range b.columns {
			cell, attribute := "", ""
			if i < len(cells) {
				cell = r.inlines(cells[i])
			}
			if align != "" {
				attribute = ` align="` + align + `"`
			}
			out = append(out, "<"+tag+attribute+">"+cell+"</"+tag+">")
		}
		return "<tr>\n" + strings.Join(out, "\n") + "\n</tr>"
	}
	out := "<table>\n<thead>\n" + row("th", b.header) + "\n</thead>"
	if len(b.lines) > 1 {
		var rows []string
		for _, line := range b.lines[1:] {
			rows = append(rows, row("td", splitRow(line)))
		}
		out += "\n<tbody>\n" + strings.Join(rows, "\n") + "\n</tbody>"
	}
	return out + "\n</table>"
}

var (
	unsafeURL = regexp.MustCompile(`(?i)^(?:javascript|vbscript|file|data):`)
	safeImage = regexp.MustCompile(`(?i)^data:image/(?:png|gif|jpeg|webp)`)
	lineEnds  = strings.NewReplacer("\t", "", "\n", "", "\r", "")
)

func unsafe(url string) bool {
	url = strings.TrimLeftFunc(lineEnds.Replace(url), func(char rune) bool { return char <= ' ' })
	return unsafeURL.MatchString(url) && !safeImage.MatchString(url)
}

func (r renderer) write(out *strings.Builder, nodes []*inline) {
	element := func(tag, attributes string, children []*inline) {
		out.WriteString("<" + tag + attributes + ">")
		r.write(out, children)
		out.WriteString("</" + tag + ">")
	}
	for _, node := range nodes {
		switch node.kind {
		case text:
			out.WriteString(escaper.Replace(node.literal))
		case softBreak:
			out.WriteString("\n")
		case hardBreak:
			out.WriteString("<br />\n")
		case codeSpan:
			out.WriteString("<code>" + escaper.Replace(node.literal) + "</code>")
		case rawHTML:
			out.WriteString(node.literal)
		case emphasis:
			element("em", "", node.children)
		case strong:
			element("strong", "", node.children)
		case anchor:
			attributes := ""
			if !r.mail || !unsafe(node.url) {
				attributes = ` href="` + escaper.Replace(node.url) + `"`
			}
			element("a", attributes+titleAttribute(node), node.children)
		case image:
			source := node.url
			if r.mail && unsafe(source) {
				source = ""
			}
			out.WriteString(`<img src="` + escaper.Replace(source) + `" alt="` + escaper.Replace(alternative(node.children)) + `"` + titleAttribute(node) + " />")
		}
	}
}

func titleAttribute(node *inline) string {
	if node.title == "" {
		return ""
	}
	return ` title="` + escaper.Replace(node.title) + `"`
}

func alternative(nodes []*inline) string {
	var out strings.Builder
	for _, node := range nodes {
		switch node.kind {
		case softBreak, hardBreak:
			out.WriteString("\n")
		default:
			out.WriteString(node.literal + alternative(node.children))
		}
	}
	return out.String()
}
