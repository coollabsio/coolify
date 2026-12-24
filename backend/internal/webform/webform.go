// Package webform has the answers that the settings, notification, security and storage pages share: most actions render the
// page again with a toast.
package webform

import (
	"errors"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/remote"
	"app/internal/webauth"
)

// Escape is e().
var Escape = strings.NewReplacer("&", "&amp;", `"`, "&quot;", "'", "&#039;", "<", "&lt;", ">", "&gt;").Replace

// Toast flashes a message of kind "success", "error", "warning" or "info".
func Toast(c *webauth.Context, kind, text string) { ToastHTML(c, kind, Escape(text)) }

// ToastHTML is Toast for a text that is HTML already.
func ToastHTML(c *webauth.Context, kind, html string) {
	c.Flash("toast", Notice(kind, html))
}

// TitledToast is a toast with its own title. The text is HTML.
func TitledToast(c *webauth.Context, kind, title, html string) {
	notice := Notice(kind, html)
	notice.Set("title", phpserialize.Text(title))
	c.Flash("toast", notice)
}

// Notice is one toast. The text is HTML.
func Notice(kind, html string) *phpserialize.Value {
	notice := phpserialize.List()
	notice.Set("type", phpserialize.Text(kind))
	notice.Set("title", phpserialize.Text(strings.ToUpper(kind[:1])+kind[1:]))
	notice.Set("description", phpserialize.Text(html))
	return notice
}

// Blank is blank(): null, or a text without visible characters.
func Blank(value any) bool {
	text, isText := value.(string)
	return value == nil || isText && apiwrite.Trim(text) == ""
}

// ToastJSON is the toast of a JSON answer. The text is HTML.
func ToastJSON(kind, html string) inertia.Props {
	return inertia.P("type", kind, "title", strings.ToUpper(kind[:1])+kind[1:], "description", html)
}

// Link is an entry of a settings menu.
type Link struct{ Label, Route string }

// SearchItems is settingsSearchItems() for one group of pages. params are the names and values of the route parameters.
func SearchItems(c *webauth.Context, group string, links []Link, params ...string) ([]inertia.Props, error) {
	var navigate bool
	if err := c.App.DB.QueryRowContext(c, `SELECT is_wire_navigate_enabled FROM instance_settings WHERE id=0`).Scan(&navigate); err != nil {
		return nil, err
	}
	items := []inertia.Props{}
	for _, link := range links {
		items = append(items, inertia.P("label", link.Label, "breadcrumb", group, "search_text", link.Label+" "+group, "href", c.RouteURL(link.Route, params...), "navigate", navigate))
	}
	return items, nil
}

// Errors is the errors prop of a page: the first message of each field.
func Errors(errs *apiwrite.Errors) inertia.Props {
	out := inertia.Props{}
	for _, field := range errs.Fields() {
		out = append(out, inertia.Prop{Name: field, Value: errs.FirstOf(field)})
	}
	return out
}

// Refusal is an exception of PHP code with a text for the user.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// Message is $e->getMessage() for the errors that PHP shows to the user. Any other error is a defect: return it, so that the
// page answers with a 500 and the log has the reason.
func Message(err error) (string, bool) {
	var (
		text    Refusal
		command *remote.Error
	)
	switch {
	case errors.As(err, &text):
		return string(text), true
	case errors.As(err, &command):
		return command.Message, true
	}
	return "", false
}
