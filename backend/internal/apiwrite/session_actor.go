package apiwrite

import (
	"errors"
	"net/http"

	"app/internal/access"
)

// ActingAsUser is a service whose InTx works for a signed-in browser user. Audit events then have the actor type user,
// and the team of their context, else the session team p.TeamID.
func (s *Service) ActingAsUser(r *http.Request, p access.Principal) *Service {
	acting := *s
	acting.actor = &actor{R: r, P: p, session: true, team: p.TeamID}
	return &acting
}

// ActIn gives the user the rights in the team of an open record, which can be another one than the session team.
func (u *Unit) ActIn(p access.Principal) { u.actor.P = p }

// OfSession tells whether a user of the web UI makes the changes, and not an API token.
func (u *Unit) OfSession() bool { return u.actor != nil && u.actor.session }

// All returns the messages by attribute, in the order they were added.
func (e *Errors) All(each func(attribute, message string)) {
	for _, key := range e.fields.Keys() {
		for _, message := range e.fields.Get(key).([]string) {
			each(key, message)
		}
	}
}

// Failure returns the reply inside an error of Fail, FailMessage, Invalid, NotFound or Denied.
func Failure(err error) (*Response, bool) {
	var failed *failure
	if !errors.As(err, &failed) {
		return nil, false
	}
	return &failed.Response, true
}
