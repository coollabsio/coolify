package webresource

import (
	"html"
	"net/http"
	"strings"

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
