// Package webaction has what the actions of several web pages share: the errors that the user sees, the environment of the
// server code, and the output of a remote command.
package webaction

import (
	"database/sql"
	"errors"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/cloudprovider"
	"app/internal/compose/yaml"
	"app/internal/inertia"
	"app/internal/jobs/misc"
	jobs "app/internal/jobs/servers"
	"app/internal/outbound"
	"app/internal/privatekeys"
	"app/internal/proxy"
	"app/internal/remote"
	"app/internal/sentinelmetrics"
	"app/internal/serversetup"
	"app/internal/servertransfer"
	"app/internal/webauth"
)

// Refusal is an exception of PHP code with a text for the user.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// RefusedHTML is a Refusal whose text is HTML already.
type RefusedHTML string

func (r RefusedHTML) Error() string { return string(r) }

// InvalidForm is a ValidationException that an action turns into a toast.
type InvalidForm struct{ *apiwrite.Errors }

func (e InvalidForm) Error() string { return e.Summary() }

// First maps each field to its first message.
func (e InvalidForm) First() inertia.Props {
	out := inertia.Props{}
	for _, field := range e.Fields() {
		out = append(out, inertia.Prop{Name: field, Value: e.FirstOf(field)})
	}
	return out
}

// Validate checks in and gives an invalidForm.
func Validate(in apiwrite.Input, messages apiwrite.Messages, rules ...apiwrite.FieldRules) error {
	if errs := in.Validate(messages, rules...); errs.Any() {
		return InvalidForm{errs}
	}
	return nil
}

// Message is $e->getMessage() of the exceptions that PHP shows to the user. ok is false for any other error: that is a
// defect or a lost connection, which gives a 500 and goes to the log.
func Message(err error) (text string, ok bool) {
	var (
		refusal  Refusal
		markup   RefusedHTML
		form     InvalidForm
		command  *remote.Error
		abort    *webauth.Abort
		proxied  proxy.Refusal
		ports    *proxy.ConfigurationError
		name     *proxy.InvalidContainerName
		badYAML  *yaml.ParseError
		rejected *apiwrite.ValidationError
		unsaved  *webauth.Invalid
		runners  misc.RunnerProblem
		sentinel sentinelmetrics.Refusal
		created  privatekeys.Refusal
		install  serversetup.Refusal
		transfer servertransfer.Problem
		step     jobs.StepProblem
		limited  *cloudprovider.RateLimitError
		hosted   *cloudprovider.APIError
		coded    *cloudprovider.CodeError
		lost     *outbound.ConnectionError
	)
	switch {
	case errors.As(err, &command):
		return command.Message, true
	case errors.As(err, &abort):
		if abort.Status == http.StatusForbidden && abort.Message == "" {
			return "This action is unauthorized.", true
		}
		return abort.Message, abort.Status < 500
	case errors.As(err, &rejected):
		return rejected.Message, true
	case errors.As(err, &unsaved):
		return unsaved.Summary(), true
	case errors.As(err, &refusal), errors.As(err, &markup), errors.As(err, &form), errors.As(err, &proxied), errors.As(err, &ports), errors.As(err, &name), errors.As(err, &badYAML),
		errors.As(err, &sentinel), errors.As(err, &created), errors.As(err, &install), errors.As(err, &transfer), errors.As(err, &step), errors.As(err, &runners), errors.As(err, &limited), errors.As(err, &hosted), errors.As(err, &coded):
		return err.Error(), true
	case errors.As(err, &lost):
		return lost.Message, true
	}
	return "", false
}

// Escaped is the message for a toast, which shows HTML.
func Escaped(err error) (string, bool) {
	var markup RefusedHTML
	if errors.As(err, &markup) {
		return string(markup), true
	}
	text, ok := Message(err)
	return serversetup.EscapeHTML(text), ok
}

func IsMissing(err error) bool { return errors.Is(err, sql.ErrNoRows) }
