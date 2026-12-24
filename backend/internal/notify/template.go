package notify

import (
	_ "embed"
	"regexp"
	"strings"
	"sync"
	"text/template"

	"app/internal/apiwrite"
	"app/internal/markdown"
)

var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;")

// e is e() of Blade.
func e(value string) string { return htmlEscaper.Replace(value) }

// layout is the component <x-emails.layout>. slot is Markdown with escaped values.
func layout(slot string) string {
	return "Hello,\n" + markdown.Render(strings.Trim(slot, " \t\n\r\x00\x0B")) + "\n" + markdown.Render("---") + "\n\nThank you,<br>\n" + e(AppName()) +
		"\n\n" + markdown.Render("[Contact Support](https://coolify.io/docs/contact)") + "\n"
}

// emails.tmpl has the Blade views of the emails. A line that starts with @ is an action, and its line break is not
// part of the email, like in Blade. {{e .name}} writes an escaped value.
//
//go:embed emails.tmpl
var views string

type view struct {
	*template.Template
	bare bool // Without the layout.
}

var (
	actionLine = regexp.MustCompile(`(?m)^( *)@(.*)\n`)
	parsed     = sync.OnceValue(func() map[string]view {
		all := map[string]view{}
		for section := range strings.SplitSeq(strings.TrimPrefix(views, "== "), "\n\n== ") {
			title, body, _ := strings.Cut(section, "\n")
			name, bare := strings.CutSuffix(title, " bare")
			body = actionLine.ReplaceAllString(strings.TrimRight(body, "\n")+"\n", "$1{{$2}}")
			all[name] = view{template.Must(template.New(name).Funcs(template.FuncMap{
				"e":   func(value any) string { return e(apiwrite.String(value)) },
				"set": func(value any) bool { return value != nil },
			}).Parse(body)), bare}
		}
		return all
	})
)

// email renders a view. The values are the variables of the Blade view.
func email(subject, name string, pairs ...any) Mail {
	values := map[string]any{}
	for i := 0; i < len(pairs); i += 2 {
		values[pairs[i].(string)] = pairs[i+1]
	}
	view, found := parsed()[name]
	if !found {
		panic("notify: unknown email " + name)
	}
	var out strings.Builder
	check(view.Execute(&out, values))
	if view.bare {
		return Mail{subject, out.String()}
	}
	return Mail{subject, layout(out.String())}
}
