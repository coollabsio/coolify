package resourcepage

import (
	"errors"
	"net/http"
	"strings"

	"app/internal/apiwrite"
	"app/internal/envvars"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webresource"
)

// Reason is the message of an exception that PHP shows to the user. It is false for a failure of Coolify itself.
func Reason(err error) (string, bool) {
	var invalid *apiwrite.ValidationError
	var text envvars.InvalidText
	var abort *webauth.Abort
	switch {
	case errors.As(err, &invalid):
		return invalid.Message, true
	case errors.As(err, &text):
		return string(text), true
	case errors.As(err, &abort):
		return abort.Message, true
	}
	if reply, ok := apiwrite.Failure(err); ok {
		if body, ok := reply.Body.(*apiwrite.Map); ok {
			message, isText := body.Get("message").(string)
			return message, isText
		}
	}
	return "", false
}

// Caught is catch (\Throwable $e) { return SectionResponse::error(e($e->getMessage())); }
func Caught(p *webresource.Page, err error, data ...any) (*webauth.Response, error) {
	message, ok := Reason(err)
	if !ok {
		return nil, err
	}
	return webresource.Toasts(p.Context, inertia.P(data...), webresource.Toast{Type: "error", Title: "Error", Text: webresource.E(message)})
}

// Toast is a toast with the title Success or Error.
func Toast(kind, text string) webresource.Toast {
	return webresource.Toast{Type: kind, Title: strings.ToUpper(kind[:1]) + kind[1:], Text: text}
}

// FieldError is the answer of a form for one field that is wrong after the rules.
func FieldError(c *webauth.Context, field, message string) (*webauth.Response, error) {
	return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", message, "errors", inertia.P(field, []string{message})))
}
