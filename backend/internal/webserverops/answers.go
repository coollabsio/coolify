package webserverops

import (
	"errors"
	"html"
	"net/http"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/compose/yaml"
	"app/internal/dns"
	"app/internal/inertia"
	"app/internal/live"
	"app/internal/outbound"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/webauth"
	"app/internal/webservers"
)

// escape is e().
func escape(text string) string {
	return strings.NewReplacer("&#34;", "&quot;", "&#39;", "&#039;").Replace(html.EscapeString(strings.ToValidUTF8(text, "�")))
}

// refusal is an exception of PHP code with a text for the user.
type refusal string

func (r refusal) Error() string { return string(r) }

// invalidForm is a ValidationException that an action turns into a toast.
type invalidForm struct{ *apiwrite.Errors }

func (e invalidForm) Error() string { return e.Summary() }

// firstMessages maps each field to its first message.
func firstMessages(errs *apiwrite.Errors) inertia.Props {
	out := inertia.Props{}
	for _, field := range errs.Fields() {
		out = append(out, inertia.Prop{Name: field, Value: errs.FirstOf(field)})
	}
	return out
}

// messageOf is $e->getMessage() for the errors that PHP shows to the user. Any other error is a defect: it gives a 500
// and goes to the log.
func messageOf(err error) (string, bool) {
	var (
		text    refusal
		command *remote.Error
		form    invalidForm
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
	if errors.Is(err, live.ErrRunInPHP) {
		return webauth.Unported("a part of the action that is not ported"), nil
	}
	text, ok := messageOf(err)
	if !ok {
		return nil, err
	}
	var form invalidForm
	if errors.As(err, &form) {
		data = data.With("errors", firstMessages(form.Errors))
	}
	return toasts(c, []toast{{"error", escape(text)}}, data)
}

// dialog is the answer of components/ui/ModalConfirmation.svelte.
func dialog(c *webauth.Context, kind, html string) (*webauth.Response, error) {
	title := "Error"
	if kind == "success" {
		title = "Success"
	}
	return c.JSON(http.StatusOK, inertia.P("toast", inertia.P("type", kind, "title", title, "description", html)))
}

func dialogError(c *webauth.Context, err error) (*webauth.Response, error) {
	text, ok := messageOf(err)
	if !ok {
		return nil, err
	}
	return dialog(c, "error", escape(text))
}

// flashToast is AnswersWithServerPage::flashToast(). The text is HTML.
func flashToast(c *webauth.Context, kind, html string) {
	title := "Error"
	if kind == "success" {
		title = "Success"
	}
	c.Flash("toast", map[string]any{"type": kind, "title": title, "description": html})
}

// moment is a time column of a record of apiwrite, which has a space between the date and the time.
func moment(value any) time.Time {
	return webservers.Time(strings.Replace(apiwrite.String(value), " ", "T", 1))
}
