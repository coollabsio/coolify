package operator

import (
	"cmp"
	"database/sql"
	"fmt"
	"strings"

	"app/handlers/web/auth"
	"app/internal/apiwrite"
	"app/internal/webauth"
)

func init() {
	add(Command{Name: "root:reset-password", Help: "Reset Root Password", Run: resetPassword})
	add(Command{Name: "root:change-email", Help: "Change Root Email", Run: changeEmail})
	add(Command{Name: "user:allow-sso-link", Input: "{email : The email address of the account} {--force : Do not ask for confirmation}",
		Help: "Let the next SSO sign-in link an account that an invitation created, and remove its password, passkeys, two-factor authentication, sessions, API tokens, and the members and invitations of its personal team",
		Run:  allowSSOLink})
	add(Command{Name: "user:reset-2fa", Input: "{email? : The email address of the account, or nothing for the root user} {--force : Do not ask for confirmation}",
		Help: "Remove the authenticator and the recovery codes of an account that cannot sign in", Run: resetTwoFactor})
	add(Command{Name: "oauth:rekey", Input: `{provider : The OAuth provider, e.g. gitlab or azure} {--from= : The previous base URL, tenant, or OIDC issuer}
 {--to= : The new base URL, tenant, or OIDC issuer (defaults to the configured instance)} {--force : Rekey without asking for confirmation}`,
		Help: "Move linked OAuth identities to a new provider instance key after the same instance was renamed", Run: rekeyOAuth})
}

const noRoot = "Root user not found. Create the root account in the browser first."

// updateRoot changes one field of the root user.
func (c *Console) updateRoot(field string, value any) error {
	return c.Write.InTx(c, func(u *apiwrite.Unit) error {
		user, err := u.Load("user", "id=$1", 0)
		if err != nil {
			return err
		}
		if user == nil {
			return c.Fail(noRoot)
		}
		if err := user.Set(field, value); err != nil {
			return err
		}
		return u.Save(user)
	})
}

func (c *Console) needRoot() error {
	var found bool
	if err := c.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM users WHERE id=0)`).Scan(&found); err != nil {
		return err
	}
	if !found {
		return c.Fail(noRoot)
	}
	return nil
}

// resetPassword refuses an empty password. PHP sets one when nobody can answer the questions.
func resetPassword(c *Console) error {
	if err := c.needRoot(); err != nil {
		return err
	}
	c.Line("You are about to reset the root password.")
	password, err := c.Password("Give me a new password for root user")
	if err != nil {
		return err
	}
	if password == "" {
		return c.Fail("The password cannot be empty.")
	}
	again, err := c.Password("Again")
	if err != nil {
		return err
	}
	if password != again {
		return c.Fail("Passwords do not match.")
	}
	c.Line("Updating root password...")
	hashed, err := webauth.HashPassword(password)
	if err != nil {
		return err
	}
	if err := c.updateRoot("password", hashed); err != nil {
		return err
	}
	c.Line("Root password updated successfully.")
	return nil
}

func changeEmail(c *Console) error {
	if err := c.needRoot(); err != nil {
		return err
	}
	c.Line("You are about to change the root user's email.")
	email, err := c.Ask("Give me a new email for root user")
	if err != nil {
		return err
	}
	email = strings.ToLower(email)
	in := apiwrite.Input{Map: apiwrite.M("email", email)}
	if errs := in.Validate(nil, apiwrite.F("email", "required", "email", "max:255")); errs.Any() {
		return c.Fail("%s", errs.First())
	}
	var taken bool
	if err := c.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM users WHERE email=$1 AND id<>0)`, email).Scan(&taken); err != nil {
		return err
	}
	if taken {
		return c.Fail("The email has already been taken.")
	}
	c.Line("Updating root email...")
	if err := c.updateRoot("email", email); err != nil {
		return err
	}
	c.Line("Root user's email updated successfully.")
	return nil
}

func allowSSOLink(c *Console) error {
	var id int64
	var email string
	var invited bool
	err := c.DB.QueryRowContext(c, `SELECT id,email,COALESCE(created_by_invitation,false) FROM users WHERE email=$1`, strings.ToLower(strings.TrimSpace(c.Text("email")))).Scan(&id, &email, &invited)
	if err == sql.ErrNoRows {
		return c.Fail("No account has this email address.")
	}
	if err != nil {
		return err
	}
	if !invited {
		return c.Fail("An invitation did not create this account, or SSO can link it already.")
	}
	c.Line("This removes the password, passkeys, two-factor authentication, sessions, and API tokens of %s, and the other members and pending invitations of its personal team.", email)
	c.Line("Do this only when you know that the owner of this email address asks for it.")
	if !c.Flag("force") {
		if yes, err := c.Confirm("Continue?", false); err != nil || !yes {
			return cmp.Or(err, error(Failed))
		}
	}
	if err := c.Write.InTx(c, func(u *apiwrite.Unit) error {
		user, err := u.Load("user", "id=$1", id)
		if err != nil {
			return err
		}
		if user == nil {
			return c.Fail("No account has this email address.")
		}
		for field, value := range map[string]any{"password": nil, "force_password_reset": false, "created_by_invitation": false} {
			if err := user.Set(field, value); err != nil {
				return err
			}
		}
		if err := u.Save(user); err != nil {
			return err
		}
		if err := webauth.HandOver(u, id, "sso_link_allowed"); err != nil {
			return err
		}
		return u.Audit("cli.user.sso_link_allowed", apiwrite.M("resource", "user", "target_user_id", id, "target_user_email", email))
	}); err != nil {
		return err
	}
	c.Line("The next SSO sign-in of %s links this account.", email)
	return nil
}

// resetTwoFactor replaces the tinker lines of the documentation. The password and the sessions stay.
func resetTwoFactor(c *Console) error {
	where, value := "email=$1", any(strings.ToLower(strings.TrimSpace(c.Text("email"))))
	if value == "" {
		where, value = "id=$1", 0
	}
	var id int64
	var email string
	var enabled bool
	err := c.DB.QueryRowContext(c, `SELECT id,email,two_factor_secret IS NOT NULL OR two_factor_recovery_codes IS NOT NULL OR two_factor_confirmed_at IS NOT NULL FROM users WHERE `+where, value).
		Scan(&id, &email, &enabled)
	if err == sql.ErrNoRows {
		return c.Fail("No account found.")
	}
	if err != nil {
		return err
	}
	if !enabled {
		c.Line("%s has no two-factor authentication.", email)
		return nil
	}
	if !c.Flag("force") {
		if yes, err := c.Confirm("Remove the two-factor authentication of "+email+"?", false); err != nil || !yes {
			return cmp.Or(err, error(Failed))
		}
	}
	if err := c.Write.InTx(c, func(u *apiwrite.Unit) error {
		user, err := u.Load("user", "id=$1", id)
		if err != nil {
			return err
		}
		if user == nil {
			return c.Fail("No account found.")
		}
		for _, field := range []string{"two_factor_secret", "two_factor_recovery_codes", "two_factor_confirmed_at"} {
			if err := user.Set(field, nil); err != nil {
				return err
			}
		}
		if err := u.Save(user); err != nil {
			return err
		}
		return u.Audit("cli.user.two_factor_reset", apiwrite.M("resource", "user", "target_user_id", id, "target_user_email", email))
	}); err != nil {
		return err
	}
	c.Line("%s can sign in with the password alone. Set up two-factor authentication again in the profile.", email)
	return nil
}

func rekeyOAuth(c *Console) error {
	provider := c.Text("provider")
	key := func(value string) string {
		value = strings.TrimSpace(value)
		if value == "" || provider == "oidc" {
			return value
		}
		stored := sql.NullString{String: value, Valid: true}
		return auth.IdentityIssuer(provider, stored, stored)
	}
	from, to := key(c.Text("from")), key(c.Text("to"))
	if strings.TrimSpace(c.Text("to")) == "" && provider != "oidc" {
		var base, tenant sql.NullString
		err := c.DB.QueryRowContext(c, `SELECT base_url,tenant FROM oauth_settings WHERE provider=$1 ORDER BY id LIMIT 1`, provider).Scan(&base, &tenant)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == nil {
			to = auth.IdentityIssuer(provider, base, tenant)
		}
	}
	if from == "" || to == "" {
		return c.Fail("Could not determine the instance key. Pass --from and, if the provider is not configured, --to.")
	}
	if from == to {
		c.Line("The previous and new instance keys are the same.")
		return nil
	}
	var count, conflicts int
	if err := c.DB.QueryRowContext(c, `SELECT COUNT(*),(SELECT COUNT(*) FROM oauth_identities n WHERE n.provider=$1 AND n.issuer=$3
 AND n.provider_user_id IN (SELECT provider_user_id FROM oauth_identities WHERE provider=$1 AND issuer=$2)) FROM oauth_identities WHERE provider=$1 AND issuer=$2`, provider, from, to).Scan(&count, &conflicts); err != nil {
		return err
	}
	if count == 0 {
		c.Line("No %s identities use %s.", provider, from)
		return nil
	}
	word := "identities"
	if count == 1 {
		word = "identity"
	}
	if !c.Flag("force") {
		yes, err := c.Confirm(fmt.Sprintf("Move %d %s %s from %s to %s?", count, provider, word, from, to), false)
		if err != nil || !yes {
			return cmp.Or(err, error(Failed))
		}
	}
	if conflicts > 0 {
		return c.Fail("%d identities already exist under %s. Nothing was changed.", conflicts, to)
	}
	if _, err := c.DB.ExecContext(c, `UPDATE oauth_identities SET issuer=$3,updated_at=$4 WHERE provider=$1 AND issuer=$2`, provider, from, to, c.stamp()); err != nil {
		return err
	}
	c.Line("Moved %d %s %s to %s.", count, provider, word, to)
	return nil
}
