package webaction

import (
	"errors"
	"log"
	"net/http"

	"app/internal/accounts"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/pictures"
	"app/internal/webauth"
	"app/internal/webshell"
)

// FormErrorText is the text of an error for the pages of the account, the team, the Git sources and the subscription. They show only
// refusals, wrong form values and a denied policy. Any other error is a defect: it gives a 500 and goes to the log.
func FormErrorText(c *webauth.Context, err error) (string, bool) {
	var (
		text    webauth.Refusal
		picture pictures.Text
		invalid *webauth.Invalid
		abort   *webauth.Abort
	)
	switch {
	case errors.As(err, &text), errors.As(err, &picture), errors.Is(err, accounts.ErrLastRootMember):
		return err.Error(), true
	case errors.As(err, &invalid):
		return invalid.Summary(), true
	case errors.As(err, &abort) && abort.Status == http.StatusForbidden:
		return "This action is unauthorized.", true
	}
	log.Printf("web: %s: %v", c.Route.Name, err)
	return "", false
}

// AnswerError is the error toast of an action that answers JSON.
func AnswerError(c *webauth.Context, err error) (*webauth.Response, error) {
	text, ok := FormErrorText(c, err)
	if !ok {
		return nil, err
	}
	return webshell.AnswerToast(c, webshell.Toast("error", text))
}

// InvalidFields has the first message of each field of an InvalidForm. It is nil for another error.
func InvalidFields(err error) inertia.Props {
	var invalid InvalidForm
	if !errors.As(err, &invalid) {
		return nil
	}
	return FirstMessages(invalid.Errors)
}

// FirstMessages maps each field to its first message.
func FirstMessages(errs *apiwrite.Errors) inertia.Props {
	out := inertia.Props{}
	for _, field := range errs.Fields() {
		out = append(out, inertia.Prop{Name: field, Value: errs.FirstOf(field)})
	}
	return out
}

// Refused is abort(403).
var Refused = &webauth.Abort{Status: http.StatusForbidden}
