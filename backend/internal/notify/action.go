package notify

import (
	_ "embed"
	"regexp"
	"strings"
	"text/template"

	"app/internal/markdown"
	"app/internal/phpvalue"
)

// action.html is the default notification email of Laravel: one line of text and a button.
//
//go:embed action.html
var actionHTML string

var actionPage = template.Must(template.New("action").Parse(actionHTML))

// Laravel writes the theme into the style attribute of each element.
const (
	elementStyle   = "box-sizing: border-box; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif, 'Apple Color Emoji', 'Segoe UI Emoji', 'Segoe UI Symbol'; position: relative;"
	paragraphStyle = " font-size: 16px; line-height: 1.5em; margin-top: 0; text-align: left;"
	listStyle      = " line-height: 1.4; text-align: left;"
)

var tagStyles = map[string]string{
	"p": paragraphStyle, "a": " color: #3869d4;", "img": " max-width: 100%;", "ul": listStyle, "ol": listStyle, "li": "", "em": "", "strong": "",
	"h1": " color: #3d4852; font-size: 18px; font-weight: bold; margin-top: 0; text-align: left;",
	"h2": " font-size: 16px; font-weight: bold; margin-top: 0; text-align: left;",
	"h3": " font-size: 14px; font-weight: bold; margin-top: 0; text-align: left;", "h4": "", "h5": "", "h6": "", "hr": "",
}

var openTag = regexp.MustCompile(`<([a-z][a-z0-9]*)([^>]*?)( /)?>`)

// actionMail is (new MailMessage)->line($line)->action($text, $url).
func actionMail(subject, line, text, url, year string) Mail {
	var body strings.Builder
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(line), "\n")
	for i := range lines {
		lines[i] = phpvalue.Trim(lines[i])
	}
	html := markdown.Render(e(phpvalue.Trim(strings.Join(lines, " "))))
	at := 0
	quotes := strings.NewReplacer("&quot;", `"`, "&#039;", "'")
	for _, m := range openTag.FindAllStringSubmatchIndex(html, -1) {
		body.WriteString(quotes.Replace(html[at:m[0]]))
		name := html[m[2]:m[3]]
		body.WriteString("<" + html[m[2]:m[5]])
		if style, found := tagStyles[name]; found {
			body.WriteString(` style="` + elementStyle + style + `"`)
		}
		body.WriteString(">")
		at = m[1]
	}
	body.WriteString(quotes.Replace(html[at:]))
	var out strings.Builder
	check(actionPage.Execute(&out, map[string]string{
		"style": elementStyle, "line": body.String(), "url": e(url), "text": e(text), "app": e(AppName()), "home": e(AppURL()), "year": year,
	}))
	return Mail{subject, out.String()}
}
