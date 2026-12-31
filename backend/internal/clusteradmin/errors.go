// Package clusteradmin holds the actions of the cluster pages and the REST API. Each action validates its input, changes
// the cluster, and queues the network work. The callers check the access of the user or the token.
package clusteradmin

import (
	"fmt"

	"app/internal/apiwrite"
)

// FieldError is one message of a form field, with the snake_case field name of the actions.
type FieldError struct{ Field, Message string }

// Invalid is a ValidationException of a cluster action. The web action maps the fields to the form fields; the API
// answers 422 with these fields.
type Invalid struct{ Errors []FieldError }

func (e *Invalid) Error() string {
	if len(e.Errors) == 0 {
		return "invalid input"
	}
	return e.Errors[0].Message
}

// Refusal is a DomainException or RuntimeException that the user sees: a toast on the page, and a 400 with the message
// from the API.
type Refusal string

func (r Refusal) Error() string { return string(r) }

func refuse(format string, args ...any) error { return Refusal(fmt.Sprintf(format, args...)) }

func invalidField(field, message string) error {
	return &Invalid{Errors: []FieldError{{field, message}}}
}

func invalid(errs *apiwrite.Errors) error {
	out := &Invalid{}
	errs.All(func(field, message string) {
		out.Errors = append(out.Errors, FieldError{field, message})
	})
	return out
}

func check(in apiwrite.Input, messages apiwrite.Messages, fields ...apiwrite.FieldRules) error {
	if errs := in.Validate(messages, fields...); errs.Any() {
		return invalid(errs)
	}
	return nil
}
