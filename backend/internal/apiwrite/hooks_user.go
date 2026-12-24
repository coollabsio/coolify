package apiwrite

import (
	"slices"
	"strings"
)

func init() {
	// strtolower() changes only ASCII letters.
	for _, field := range []struct{ kind, name string }{{"user", "email"}, {"user", "pending_email"}, {"team_invitation", "email"}} {
		RegisterMutator(field.kind, field.name, func(_ *Unit, _ *Record, value any) (any, error) {
			if value == nil {
				return nil, nil
			}
			return strings.Map(func(r rune) rune {
				if 'A' <= r && r <= 'Z' {
					return r + 'a' - 'A'
				}
				return r
			}, String(value)), nil
		})
	}
	// DeletesUserSessions. A web request that changes its own password also needs webauth.Context.SignOutEverywhere, which
	// ends the session in memory.
	RegisterHook("user", "updated", func(u *Unit, user *Record) error {
		if !slices.Contains(user.ChangedFields(), "password") {
			return nil
		}
		_, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM sessions WHERE user_id=$1`, user.ID())
		return err
	})
}
