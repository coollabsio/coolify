package serverops

import (
	"errors"
	"net/http"

	"app/internal/compose/yaml"
	"app/internal/dns"
	"app/internal/inertia"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webshell"
)

// messageOf is $e->getMessage() for the errors that PHP shows to the user. Any other error is a defect: it gives a 500
// and goes to the log.
func messageOf(err error) (string, bool) {
	var (
		text    webauth.Refusal
		command *remote.Error
		form    webaction.InvalidForm
		abort   *webauth.Abort
		proxied proxy.Refusal
		ports   *proxy.ConfigurationError
		name    *proxy.InvalidContainerName
		invalid *yaml.ParseError
		managed *dns.Error
		api     *outbound.ConnectionError
	)
	switch {
	case errors.As(err, &text):
		return string(text), true
	case errors.As(err, &command):
		return command.Message, true
	case errors.As(err, &form):
		return form.Summary(), true
	case errors.As(err, &abort) && abort.Status == http.StatusForbidden:
		return "This action is unauthorized.", true
	case errors.As(err, &proxied), errors.As(err, &ports), errors.As(err, &name), errors.As(err, &invalid),
		errors.As(err, &managed), errors.As(err, &api):
		return err.Error(), true
	}
	return "", false
}

// toast has the text as HTML.
type toast struct{ kind, html string }

// toasts is AnswersWithToasts::toasts().
func toasts(c *webauth.Context, list []toast, data inertia.Props) (*webauth.Response, error) {
	rows := [][]any{}
	for _, t := range list {
		rows = append(rows, []any{t.kind, nil, t.html})
	}
	return c.JSON(http.StatusOK, data.With("toasts", rows))
}

func success(c *webauth.Context, text string, data inertia.Props) (*webauth.Response, error) {
	return toasts(c, []toast{{"success", text}}, data)
}

// errorToast is AnswersWithToasts::errorToast().
func errorToast(c *webauth.Context, err error, data inertia.Props) (*webauth.Response, error) {
	text, ok := messageOf(err)
	if !ok {
		return nil, err
	}
	var form webaction.InvalidForm
	if errors.As(err, &form) {
		data = data.With("errors", webaction.FirstMessages(form.Errors))
	}
	return toasts(c, []toast{{"error", phpvalue.EscapeHTML(text)}}, data)
}

func dialogError(c *webauth.Context, err error) (*webauth.Response, error) {
	text, ok := messageOf(err)
	if !ok {
		return nil, err
	}
	return webshell.AnswerToast(c, webshell.Toast("error", text))
}
