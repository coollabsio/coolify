package teams

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/identity"
	"app/internal/webauth"
)

// inviteAccount gives the account of an email address a new temporary password. It makes the account when there is none.
func inviteAccount(c *webauth.Context, u *apiwrite.Unit, email, password string) error {
	user, err := u.Load("user", "email=$1", email)
	if err != nil {
		return err
	}
	if user == nil {
		name, _, _ := strings.Cut(email, "@")
		id, _, err := c.CreateUser(u, name, email, password, false)
		if err != nil {
			return err
		}
		_, err = u.Tx.ExecContext(u.Ctx, `UPDATE users SET force_password_reset=true,created_by_invitation=true WHERE id=$1`, id)
		return err
	}
	hashed, err := identity.HashPassword(password)
	if err != nil {
		return err
	}
	user.SetRaw("password", hashed)
	return u.Save(user)
}
