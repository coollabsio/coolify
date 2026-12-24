package webauth

import (
	"encoding/json"
	"errors"
	"net/http"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/websession"
)

// Acting is the write service for the signed-in user. Pass it to a shared action that opens its own transactions.
func (c *Context) Acting() *apiwrite.Service {
	p := access.Principal{UserID: c.User.ID}
	if c.Team != nil {
		// The grants of a member decide which shared variables a value can name.
		p = c.member(c.Team)
	}
	return c.App.Write.ActingAsUser(c.R, p)
}

func (c *Context) member(team *Team) access.Principal {
	return access.Member(c.User.ID, team.ID, team.Role, team.access)
}

// ActIn gives a transaction the rights that the user has in the team of its record. A page can stay open after the user
// switched to another team, where the role can be higher.
func (c *Context) ActIn(u *apiwrite.Unit, team int64) {
	p := access.Principal{UserID: c.User.ID}
	if membership := c.User.TeamByID(team); membership != nil {
		p = c.member(membership)
	}
	u.ActIn(p)
}

// Write runs fn in one transaction for the signed-in user. The model audits, queued jobs and cleared caches are those of
// the API routes. An error rolls back, except one from Keep: PHP then keeps the rows that it wrote before a failed answer.
func (c *Context) Write(fn func(*apiwrite.Unit) error) error {
	var kept error
	err := c.Acting().InTx(c, func(u *apiwrite.Unit) error {
		err := fn(u)
		var keep *keptError
		if errors.As(err, &keep) {
			kept = keep.err
			return nil
		}
		return err
	})
	if err == nil {
		err = kept
	}
	return Translated(err)
}

type keptError struct{ err error }

func (k *keptError) Error() string { return k.err.Error() }

// Keep makes Write commit and then return err, for PHP code without a transaction that fails after its first write.
func Keep(err error) error { return &keptError{err} }

// Translated turns the replies of the API code into those of a page: validation errors go back to the form.
func Translated(err error) error {
	var invalid *apiwrite.ValidationError
	if errors.As(err, &invalid) {
		return Fail(invalid.Field, invalid.Message)
	}
	reply, ok := apiwrite.Failure(err)
	if !ok {
		return err
	}
	body, _ := reply.Body.(*apiwrite.Map)
	if errs, ok := body.Get("errors").(*apiwrite.Errors); ok && reply.Status == http.StatusUnprocessableEntity {
		return Errors(errs)
	}
	message, _ := body.Get("message").(string)
	return &Abort{Status: reply.Status, Message: message, forbidden: reply.Status == http.StatusForbidden}
}

// Errors makes an *Invalid of the messages of a validator. Check errs.Any() before.
func Errors(errs *apiwrite.Errors) *Invalid {
	out := &Invalid{}
	errs.All(func(field, message string) {
		out.Errors = append(out.Errors, websession.FieldError{Field: field, Message: message})
	})
	return out
}

// Form is the input for the Laravel validator of apiwrite. Its keys are sorted, because a Go map has no order: name the
// fields in the order of PHP when you fill a model.
func (c *Context) Form() apiwrite.Input {
	fields, _ := toWrite(map[string]any(c.Input)).(*apiwrite.Map)
	return apiwrite.Input{Map: fields}
}

func toWrite(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := apiwrite.M()
		for _, key := range sorted(v) {
			out.Set(key, toWrite(v[key]))
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = toWrite(v[i])
		}
		return out
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
		f, _ := v.Float64()
		return f
	}
	return value
}
