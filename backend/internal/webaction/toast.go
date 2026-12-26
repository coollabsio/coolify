package webaction

import (
	"errors"
	"log"
	"net/http"

	"app/internal/accounts"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/pictures"
	"app/internal/serversetup"
	"app/internal/webauth"
)

// ErrorText is Message for the pages of the account, the team, the Git sources and the subscription. These pages show fewer
// errors to the user. Any other error is a defect: it gives a 500 and goes to the log.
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

// Toast is a toast of the page. PHP escapes the text, because the page shows it as HTML.
func Toast(kind, text string) inertia.Props {
	title := "Error"
	if kind == "success" {
		title = "Success"
	}
	return inertia.P("type", kind, "title", title, "description", serversetup.EscapeHTML(text))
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

// HTMLToast is a toast whose text is HTML of Coolify itself.
func HTMLToast(kind, html string) inertia.Props {
	return Toast(kind, "").With("description", html)
}

// Refused is abort(403).
var Refused = &webauth.Abort{Status: http.StatusForbidden}
