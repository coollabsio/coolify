package webreply

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"

	"app/internal/accounts"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/live"
	"app/internal/pictures"
	"app/internal/serversetup"
	"app/internal/webauth"
)

// Refusal is an exception of PHP code with a text for the user.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// ErrorText is $e->getMessage() for the errors that PHP shows to the user. Any other error is a defect: it gives a 500 and
// goes to the log.
func ErrorText(c *webauth.Context, err error) (string, bool) {
	var (
		text    Refusal
		picture pictures.Text
		invalid *webauth.Invalid
		abort   *webauth.Abort
	)
	switch {
	case errors.As(err, &text), errors.As(err, &picture), errors.Is(err, accounts.ErrLastRootMember):
		return err.Error(), true
	case errors.As(err, &invalid):
		return webauth.Summary(invalid), true
	case errors.As(err, &abort) && abort.Status == http.StatusForbidden:
		return "This action is unauthorized.", true
	}
	log.Printf("web: %s: %v", c.Route.Name, err)
	return "", false
}

func Escaped(text string) string { return serversetup.EscapeHTML(text) }

// Toast is a toast of the page. PHP escapes the text, because the page shows it as HTML.
func Toast(kind, text string) inertia.Props {
	title := "Error"
	if kind == "success" {
		title = "Success"
	}
	return inertia.P("type", kind, "title", title, "description", Escaped(text))
}

func Flash(c *webauth.Context, props inertia.Props) {
	value := map[string]any{}
	for _, prop := range props {
		value[prop.Name] = prop.Value
	}
	c.Flash("toast", value)
}

func AnswerToast(c *webauth.Context, kind, text string) (*webauth.Response, error) {
	return c.JSON(http.StatusOK, inertia.P("toast", Toast(kind, text)))
}

// AnswerError is the error toast of an action that answers JSON.
func AnswerError(c *webauth.Context, err error) (*webauth.Response, error) {
	text, ok := ErrorText(c, err)
	if !ok {
		return nil, err
	}
	return AnswerToast(c, "error", text)
}

// FirstMessages maps each field to its first message.
func FirstMessages(errs *apiwrite.Errors) inertia.Props {
	out := inertia.Props{}
	for _, field := range errs.Fields() {
		out = append(out, inertia.Prop{Name: field, Value: errs.FirstOf(field)})
	}
	return out
}

// Numeric is is_numeric() of an ID in a form, and the ID.
func Numeric(value any) (int64, bool) {
	text, ok := value.(string)
	if !ok {
		if value == nil {
			return 0, false
		}
		if _, isBool := value.(bool); isBool {
			return 0, false
		}
		return apiwrite.Int(value), true
	}
	digits := strings.TrimLeft(strings.TrimSpace(text), "+-")
	whole, part, _ := strings.Cut(digits, ".")
	if whole+part == "" || strings.Trim(whole+part, "0123456789") != "" {
		return 0, false
	}
	return apiwrite.Int(text), true
}

// Truthy is filter_var($value, FILTER_VALIDATE_BOOLEAN).
func Truthy(value any) bool {
	if on, ok := value.(bool); ok {
		return on
	}
	return slices.Contains([]string{"1", "true", "on", "yes"}, strings.ToLower(strings.TrimSpace(apiwrite.String(value))))
}

// Initial is the first letter of a name in upper case.
func Initial(name, instead string) string {
	if name == "" || name == "0" {
		name = instead
	}
	for _, letter := range name {
		return strings.ToUpper(string(letter))
	}
	return ""
}

// AsciiLower is strtolower().
func AsciiLower(text string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, text)
}

// Elements returns the values of a PHP array.
func Elements(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	case *apiwrite.Map:
		out := []any{}
		for _, key := range v.Keys() {
			out = append(out, v.Get(key))
		}
		return out
	}
	return nil
}

// HTMLToast is a toast whose text is HTML of Coolify itself.
func HTMLToast(kind, html string) inertia.Props {
	return Toast(kind, "").With("description", html)
}

// Jobs are the parts of the program that shared code for background work needs. The program sets it.
var Jobs func(*webauth.Context) *live.Deps

func RowsTemp(c *webauth.Context, query string, each func(*sql.Rows) error, args ...any) error {
	rows, err := c.App.DB.QueryContext(c, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := each(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Refused is abort(403).
var Refused = &webauth.Abort{Status: http.StatusForbidden}
