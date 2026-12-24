package webresource

import (
	"errors"
	"html"
	"net/http"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/inertia"
	"app/internal/webauth"
)

// Toast is one message of SectionResponse. Text is HTML: escape dynamic text with E.
type Toast struct{ Type, Title, Text string }

func (t Toast) props() inertia.Props {
	return inertia.P("type", t.Type, "title", t.Title, "description", t.Text)
}

// Toasts is SectionResponse::toasts(). data has the extra fields of the answer.
func Toasts(c *webauth.Context, data inertia.Props, toasts ...Toast) (*webauth.Response, error) {
	list := []inertia.Props{}
	for _, toast := range toasts {
		list = append(list, toast.props())
	}
	return c.JSON(http.StatusOK, append(data, inertia.Prop{Name: "toasts", Value: list}))
}

// refusal is a failed action that shows an error toast. Text is not escaped yet.
type refusal string

func (r refusal) Error() string { return string(r) }

// thrown is the message of an exception that PHP shows to the user, other than a ValidationException of a form.
func thrown(err error) (string, bool) {
	if text, ok := errors.AsType[refusal](err); ok {
		return string(text), true
	}
	if failed, ok := errors.AsType[*compose.Error](err); ok {
		return failed.Message, true
	}
	if invalid, ok := errors.AsType[*apiwrite.ValidationError](err); ok {
		return invalid.Message, true
	}
	return "", false
}

// Success is SectionResponse::success().
func Success(c *webauth.Context, text string) (*webauth.Response, error) {
	return Toasts(c, nil, Toast{"success", "Success", text})
}

// Error is SectionResponse::error().
func Error(c *webauth.Context, text string) (*webauth.Response, error) {
	return Toasts(c, nil, Toast{"error", "Error", text})
}

var quote = strings.NewReplacer("&#34;", "&quot;", "&#39;", "&#039;")

// E is e().
func E(text string) string { return quote.Replace(html.EscapeString(text)) }
