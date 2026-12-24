package apiwrite

import "app/internal/access"

// Principal is auth()->user() with its token. It is nil in a live job.
func (u *Unit) Principal() *access.Principal {
	if u.actor == nil {
		return nil
	}
	return &u.actor.P
}

// SaveWithoutAudit is $model->withoutAuditLogging(fn () => $model->save()). Hooks still run.
func (u *Unit) SaveWithoutAudit(rec *Record) error {
	model, silent := rec.Model, *rec.Model
	silent.Audited = false
	rec.Model = &silent
	defer func() { rec.Model = model }()
	return u.Save(rec)
}

// DeleteWithoutAudit is $model->withoutAuditLogging(fn () => $model->delete()).
func (u *Unit) DeleteWithoutAudit(rec *Record) error {
	model, silent := rec.Model, *rec.Model
	silent.Audited = false
	rec.Model = &silent
	defer func() { rec.Model = model }()
	return u.Delete(rec)
}

// ValidationError is a ValidationException with one message, thrown by model code. In a request it
// gives the 422 of the Laravel exception handler, which differs from Invalid.
type ValidationError struct{ Field, Message string }

func (e *ValidationError) Error() string { return e.Message }

func (e *ValidationError) Unwrap() error {
	return Fail(422, M("message", e.Message, "errors", M(e.Field, []string{e.Message})))
}

// OriginalRaw is getRawOriginal(): the stored column value before the changes since the last save.
func (r *Record) OriginalRaw(field string) any { return r.original.Get(field) }

// Fields are the names of the attributes that the instance has, as in getAttributes().
func (r *Record) Fields() []string { return r.raw.Keys() }

// Acting is a service whose InTx works for the user of the request. An action that
// also runs as a live job then writes the same audit events and causer as in PHP.
func (c *Call) Acting() *Service {
	s := *c.Service
	s.actor = c.actor
	return &s
}
