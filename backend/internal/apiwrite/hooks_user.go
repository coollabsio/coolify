package apiwrite

import "slices"

func init() {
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
