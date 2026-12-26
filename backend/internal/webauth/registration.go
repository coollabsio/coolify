package webauth

import (
	"crypto/sha1"
	"fmt"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/websession"
)

func registerAccounts(a *App) {
	a.Handle("register.store", StoreRegistration)
	a.Handle("password.forgot", SendResetLink)
	a.Handle("password.update", StoreReset)
	a.Handle("user-password.update", UpdatePassword)
	a.Handle("auth.force-password-reset", ForcedReset)
	a.Handle("auth.force-password-reset.store", StoreForcedReset)
	a.Handle("verify.resend", ResendVerification)
	a.Handle("verify.verify", ConfirmEmail)
}

// limitRegistration checks both limits before it counts, so that a refused address does not use up the limit of a client.
func limitRegistration(c *Context) error {
	refused := &Abort{Status: http.StatusTooManyRequests, Message: "Too many registration attempts. Please try again later."}
	limits := []limit{{fmt.Sprintf("registration:ip:%x", sha1.Sum([]byte(c.ClientIP()))), 3, 600}}
	if identity := emailIdentity(c.Input.String("email")); identity != "" {
		limits = append(limits, limit{fmt.Sprintf("registration:email-identity:%x", sha1.Sum([]byte(identity))), 3, 3600})
	}
	for _, l := range limits {
		key := c.App.CachePrefix + l.key
		values, err := c.App.Redis.MGet(c, key, key+":timer").Result()
		if err != nil {
			return err
		}
		if count, ok := values[0].(string); ok && values[1] != nil && atoi(count) >= l.max {
			return refused
		}
	}
	for _, l := range limits {
		allowed, _, _, err := c.attemptIn(l.key, l.max, l.seconds)
		if err != nil {
			return err
		}
		if !allowed {
			return refused
		}
	}
	return nil
}

func StoreRegistration(c *Context) (*Response, error) {
	settings, err := c.Settings()
	if err != nil {
		return nil, err
	}
	if !settings.PasswordRegistration {
		return nil, &Abort{Status: http.StatusForbidden}
	}
	users, err := hasUsers(c)
	if err != nil {
		return nil, err
	}
	if !users {
		window, err := c.setupWindow()
		switch {
		case err != nil:
			return nil, err
		case window.predefined:
			return nil, Fail("email", "Coolify creates the root account from the ROOT_USER_* values in /data/coolify/source/.env, but it rejected them. Read the reason in docker logs coolify, then run the installer again with corrected values.")
		case window.pending:
			return nil, Fail("email", "Coolify has not finished starting. Wait a few seconds, then try again.")
		case !window.open:
			return nil, Fail("email", "The setup window for the root account is closed. Restart Coolify on the server (docker restart coolify) to open it again.")
		}
	}
	if err := limitRegistration(c); err != nil {
		return nil, err
	}
	var failed error
	invalid := c.Form().Validate(nil, apiwrite.F("name", "required|string|max:255"), apiwrite.F("email", "required|string|email|max:255"))
	if email := c.Input.String("email"); !invalid.Has("email") {
		// The column has only lower-case addresses. PHP compares the address as it was typed.
		var taken bool
		if failed = c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM users WHERE email=$1)`, asciiLower(email)).Scan(&taken); failed != nil {
			return nil, failed
		}
		if taken {
			invalid.Add("email", "The email has already been taken.")
		}
	}
	for _, message := range c.NewPassword("password", c.Input["password"], c.Input["password_confirmation"]) {
		invalid.Add("password", message)
	}
	if invalid.Any() {
		return nil, Errors(invalid)
	}
	var id, team int64
	err = c.App.Write.InTx(c, func(u *apiwrite.Unit) (err error) {
		id, team, err = c.createUser(u, c.Input.String("name"), c.Input.String("email"), c.Input.String("password"), !users)
		if err == nil {
			verifyNewAccount(u, id)
		}
		return err
	})
	if apiwrite.IsUniqueViolation(err) {
		return nil, Fail("email", "The email has already been taken.")
	}
	if err != nil {
		return nil, err
	}
	user, err := loadUser(c, c.App.DB, "id=$1", id)
	if err != nil {
		return nil, err
	}
	c.Session.SetTeamID(team)
	c.auditLogin("auth.user.registered", "info", user)
	if err := c.login(user, c.Input.Bool("remember")); err != nil {
		return nil, err
	}
	if team == 0 {
		return c.Redirect(c.Path("settings.index")), nil
	}
	return c.Redirect("/"), nil
}

// verifyNewAccount is SendVerificationEmailJob::dispatchForNewAccount(). A new account does not prove its address, whatever the
// way of the sign-up, and Coolify Cloud opens only for a user with a proved one. The root user (id 0) needs no link.
func verifyNewAccount(u *apiwrite.Unit, id int64) {
	if u.Cloud && id != 0 {
		u.Dispatch(handoff.Job{Class: `App\Jobs\SendVerificationEmailJob`, Args: handoff.Args{"user": handoff.Model("User", id)}})
	}
}

func atoi(text string) (n int64) {
	_, _ = fmt.Sscan(text, &n)
	return n
}

// newRememberToken ends the remember-me cookies of a user.
func newRememberToken() string { return websession.Random(60) }
