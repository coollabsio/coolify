package webshell

import (
	"errors"
	"log"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

const duplicateEntry = "Duplicate entry found. Please use a different name."

// ErrorText is the text that handleError() gives for an exception, for the project, tag and shared variable pages. They show every
// error: an unknown one gives a general text and goes to the log. Only a missing record stays an error, as abort(404) does.
func ErrorText(c *webauth.Context, err error) (string, error) {
	var invalid *webauth.Invalid
	var abort *webauth.Abort
	var refusal webauth.Refusal
	switch {
	case errors.As(err, &refusal):
		return string(refusal), nil
	case errors.As(err, &invalid):
		return invalid.Summary(), nil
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

// Toast is one toast of a page. The page shows HTML, so the text is escaped.
func Toast(kind, text string) inertia.Props { return HtmlToast(kind, phpvalue.EscapeHTML(text)) }

// HtmlToast is Toast for a text that is HTML already. kind is "success", "error", "warning" or "info", and also the title.
func HtmlToast(kind, html string) inertia.Props {
	return TitledToast(kind, phpvalue.UCFirst(kind), html)
}

// TitledToast is HtmlToast with its own title.
func TitledToast(kind, title, html string) inertia.Props {
	return inertia.P("type", kind, "title", title, "description", html)
}

// AnswerToast is the JSON answer of a dialog or a button: one toast.
func AnswerToast(c *webauth.Context, toast inertia.Props) (*webauth.Response, error) {
	return c.JSON(http.StatusOK, inertia.P("toast", toast))
}

// FlashToast is Inertia::flash('toast', ...).
func FlashToast(c *webauth.Context, toast inertia.Props) { c.Flash("toast", stored(toast)) }

// FlashToasts is Inertia::flash('toasts', ...).
func FlashToasts(c *webauth.Context, toasts ...inertia.Props) {
	list := phpserialize.List()
	for _, toast := range toasts {
		list.Append(stored(toast))
	}
	c.Flash("toasts", list)
}

func stored(toast inertia.Props) *phpserialize.Value {
	value := phpserialize.List()
	for _, prop := range toast {
		value.Set(prop.Name, phpserialize.From(prop.Value))
	}
	return value
}
