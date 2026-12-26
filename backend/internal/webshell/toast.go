package webshell

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/serversetup"
	"app/internal/webauth"
	"app/internal/websession"
)

const duplicateEntry = "Duplicate entry found. Please use a different name."

// ErrorText is the text that handleError() gives for an exception. A missing record stays an error, as abort(404) does.
func ErrorText(c *webauth.Context, err error) (string, error) {
	var invalid *webauth.Invalid
	var abort *webauth.Abort
	var plain PlainText
	switch {
	case errors.As(err, &plain):
		return string(plain), nil
	case errors.As(err, &invalid):
		return Summary(invalid.Errors), nil
	case errors.As(err, &abort) && abort.Status == http.StatusNotFound:
		return "", err
	case errors.As(err, &abort):
		return abort.Message, nil
	case apiwrite.IsUniqueViolation(err):
		return duplicateEntry, nil
	}
	// PHP shows the text of the exception, which can contain SQL.
	log.Printf("web: %s: %v", c.Route.Name, err)
	return "The action failed. See the logs of Coolify for the reason.", nil
}

// Summary is the message of a ValidationException.
func Summary(messages []websession.FieldError) string {
	text := messages[0].Message
	switch more := len(messages) - 1; {
	case more == 1:
		text += " (and 1 more error)"
	case more > 1:
		text += " (and " + strconv.Itoa(more) + " more errors)"
	}
	return text
}

// Toast is the toast of a page. PHP escapes the text, because the page shows it as HTML.
func Toast(kind, text string) inertia.Props { return HtmlToast(kind, serversetup.EscapeHTML(text)) }

func HtmlToast(kind, html string) inertia.Props {
	title := "Success"
	if kind == "error" {
		title = "Error"
	}
	return inertia.P("type", kind, "title", title, "description", html)
}

// FlashToast is Inertia::flash('toast', ...).
func FlashToast(c *webauth.Context, props inertia.Props) {
	value := map[string]any{}
	for _, prop := range props {
		value[prop.Name] = prop.Value
	}
	c.Flash("toast", value)
}

// PlainText is an exception with a text for the user.
type PlainText string

func (t PlainText) Error() string { return string(t) }
