package apiwrite

import (
	"slices"

	"app/internal/phpvalue"
)

func init() {
	for _, field := range []struct{ kind, name string }{{"user", "email"}, {"user", "pending_email"}, {"team_invitation", "email"}} {
		RegisterMutator(field.kind, field.name, func(_ *Unit, _ *Record, value any) (any, error) {
			if value == nil {
				return nil, nil
			}
			return phpvalue.ASCIILower(String(value)), nil
		})
	}
	// DeletesUserSessions. A web request that changes its own password also needs webauth.Context.SignOutEverywhere, which
	// ends the session in memory.
	RegisterHook("user", "updated", func(u *Unit, user *Record) error {
		if !slices.Contains(user.ChangedFields(), "password") {
			return nil
		}
		return u.EndSessions(`SELECT $1::bigint`, user.ID())
	})
}
