package webaccount

import (
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"

	"app/internal/accounts"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/pictures"
	"app/internal/serversetup"
	"app/internal/webauth"
)

// refusal is an exception of PHP code with a text for the user.
type refusal string

func (r refusal) Error() string { return string(r) }

// errorText is $e->getMessage() for the errors that PHP shows to the user. Any other error is a defect: it gives a 500 and
// goes to the log.
func errorText(c *webauth.Context, err error) (string, bool) {
	var (
		text    refusal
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

// notPorted answers an action that only PHP can do. Nothing was saved.
func notPorted(err error) (*webauth.Response, bool) {
	switch {
	case errors.Is(err, accounts.ErrNotPorted):
		return webauth.Unported("an account that owns servers or projects"), true
	case errors.Is(err, pictures.ErrCompress):
		return webauth.Unported("PHP compresses pictures"), true
	}
	return nil, false
}

func escaped(text string) string { return serversetup.EscapeHTML(text) }

// toast is a toast of the page. PHP escapes the text, because the page shows it as HTML.
func toast(kind, text string) inertia.Props {
	title := "Error"
	if kind == "success" {
		title = "Success"
	}
	return inertia.P("type", kind, "title", title, "description", escaped(text))
}

func flash(c *webauth.Context, props inertia.Props) {
	value := map[string]any{}
	for _, prop := range props {
		value[prop.Name] = prop.Value
	}
	c.Flash("toast", value)
}

func answerToast(c *webauth.Context, kind, text string) (*webauth.Response, error) {
	return c.JSON(http.StatusOK, inertia.P("toast", toast(kind, text)))
}

// answerError is the error toast of an action that answers JSON.
func answerError(c *webauth.Context, err error) (*webauth.Response, error) {
	if r, ok := notPorted(err); ok {
		return r, nil
	}
	text, ok := errorText(c, err)
	if !ok {
		return nil, err
	}
	return answerToast(c, "error", text)
}

// firstMessages maps each field to its first message.
func firstMessages(errs *apiwrite.Errors) inertia.Props {
	out := inertia.Props{}
	for _, field := range errs.Fields() {
		out = append(out, inertia.Prop{Name: field, Value: errs.FirstOf(field)})
	}
	return out
}

// numeric is is_numeric() of an ID in a form, and the ID.
func numeric(value any) (int64, bool) {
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

// truthy is filter_var($value, FILTER_VALIDATE_BOOLEAN).
func truthy(value any) bool {
	if on, ok := value.(bool); ok {
		return on
	}
	return slices.Contains([]string{"1", "true", "on", "yes"}, strings.ToLower(strings.TrimSpace(apiwrite.String(value))))
}

// initial is the first letter of a name in upper case.
func initial(name, instead string) string {
	if name == "" || name == "0" {
		name = instead
	}
	for _, letter := range name {
		return strings.ToUpper(string(letter))
	}
	return ""
}

// asciiLower is strtolower().
func asciiLower(text string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, text)
}
