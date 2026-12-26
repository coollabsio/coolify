package resourcepage

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/envvars"
	"app/internal/inertia"
	"app/internal/remote"
	"app/internal/services"
	"app/internal/sitearchive"
	"app/internal/webauth"
)

// Reason is Shown for the pages of variables, volumes, files and backups. These pages show other errors to the user.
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
func Caught(p *resources.Page, err error, data ...any) (*webauth.Response, error) {
	message, ok := Reason(err)
	if !ok {
		return nil, err
	}
	return resources.Toasts(p.Context, inertia.P(data...), Failure(resources.E(message)))
}

// Toast is a toast with the title Success or Error.
func Toast(kind, text string) resources.Toast {
	return resources.Toast{Type: kind, Title: strings.ToUpper(kind[:1]) + kind[1:], Text: text}
}

func Success(text string) resources.Toast { return Toast("success", text) }

func Failure(text string) resources.Toast { return Toast("error", text) }

// FieldError is the answer of a form for one field that is wrong after the rules.
func FieldError(c *webauth.Context, field, message string) (*webauth.Response, error) {
	return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", message, "errors", inertia.P(field, []string{message})))
}

// Answer is SectionResponse::toasts($toasts, $data).
func Answer(c *webauth.Context, data inertia.Props, toasts ...resources.Toast) (*webauth.Response, error) {
	return resources.Toasts(c, slices.Clone(data), toasts...)
}

// Shown is the text of an exception that PHP shows to the user. Other errors are internal and give a 500.
func Shown(err error) (string, bool) {
	if abort, ok := errors.AsType[*webauth.Abort](err); ok {
		return abort.Message, true
	}
	if invalid, ok := errors.AsType[*webauth.Invalid](err); ok {
		message := invalid.Errors[0].Message
		if more := len(invalid.Errors) - 1; more == 1 {
			message += " (and 1 more error)"
		} else if more > 1 {
			message += " (and " + strconv.Itoa(more) + " more errors)"
		}
		return message, true
	}
	if failed, ok := errors.AsType[*remote.Error](err); ok {
		return failed.Message, true
	}
	if refused, ok := errors.AsType[*sitearchive.Refused](err); ok {
		return refused.Message, true
	}
	if reply, ok := apiwrite.Failure(err); ok {
		if body, ok := reply.Body.(*apiwrite.Map); ok {
			if errs, ok := body.Get("errors").(*apiwrite.Errors); ok {
				return errs.First(), true
			}
			return apiwrite.String(body.Get("message")), true
		}
	}
	var invalid *apiwrite.ValidationError
	if errors.As(err, &invalid) {
		return invalid.Message, true
	}
	return "", false
}

// Refusal is the text of an exception that a page of a service shows in a toast. Other errors are internal.
func Refusal(err error) (string, bool) {
	if refused, ok := errors.AsType[*compose.Error](err); ok {
		return refused.Message, true
	}
	if message, ok := services.Rejected(err); ok {
		return message, true
	}
	// The queue refuses a preview that does not exist.
	if message := `No query results for model [App\Models\ApplicationPreview].`; err.Error() == message {
		return message, true
	}
	return Shown(err)
}
