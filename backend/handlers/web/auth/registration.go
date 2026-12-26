package auth

import (
	"crypto/sha1"
	"fmt"
	"net/http"

	"app/internal/apiwrite"
	"app/internal/identity"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

type registrationLimit struct {
	key          string
	max, seconds int64
}

// limitRegistration checks both limits before it counts, so that a refused address does not use up the limit of a client.
func limitRegistration(c *webauth.Context) error {
	refused := &webauth.Abort{Status: http.StatusTooManyRequests, Message: "Too many registration attempts. Please try again later."}
	limits := []registrationLimit{{fmt.Sprintf("registration:ip:%x", sha1.Sum([]byte(c.ClientIP()))), 3, 600}}
	if identity := webauth.EmailIdentity(c.Input.String("email")); identity != "" {
		limits = append(limits, registrationLimit{fmt.Sprintf("registration:email-identity:%x", sha1.Sum([]byte(identity))), 3, 3600})
	}
	for _, l := range limits {
		key := c.App.CachePrefix + l.key
		values, err := c.App.Redis.MGet(c, key, key+":timer").Result()
		if err != nil {
			return err
		}
		if count, ok := values[0].(string); ok && values[1] != nil && phpvalue.ScanInt(count) >= l.max {
			return refused
		}
	}
	for _, l := range limits {
		allowed, _, _, err := c.AttemptIn(l.key, l.max, l.seconds)
		if err != nil {
			return err
		}
		if !allowed {
			return refused
		}
	}
	return nil
}

func StoreRegistration(c *webauth.Context) (*webauth.Response, error) {
	settings, err := c.Settings()
	if err != nil {
		return nil, err
	}
	if !settings.PasswordRegistration {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	users, err := hasUsers(c)
	if err != nil {
		return nil, err
	}
	if !users {
		window, err := c.SetupWindow()
		switch {
		case err != nil:
			return nil, err
		case window.Predefined:
			return nil, webauth.Fail("email", "Coolify creates the root account from the ROOT_USER_* values in /data/coolify/source/.env, but it rejected them. Read the reason in docker logs coolify, then run the installer again with corrected values.")
		case window.Pending:
			return nil, webauth.Fail("email", "Coolify has not finished starting. Wait a few seconds, then try again.")
		case !window.Open:
			return nil, webauth.Fail("email", "The setup window for the root account is closed. Restart Coolify on the server (docker restart coolify) to open it again.")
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
		if failed = c.App.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM users WHERE email=$1)`, apiwrite.Lower(email)).Scan(&taken); failed != nil {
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
		return nil, webauth.Errors(invalid)
	}
	var id, team int64
	err = c.App.Write.InTx(c, func(u *apiwrite.Unit) (err error) {
		id, team, err = c.CreateUser(u, c.Input.String("name"), c.Input.String("email"), c.Input.String("password"), !users)
		if err == nil {
			identity.VerifyNewAccount(u, id)
		}
		return err
	})
	if apiwrite.IsUniqueViolation(err) {
		return nil, webauth.Fail("email", "The email has already been taken.")
	}
	if err != nil {
		return nil, err
	}
	user, err := webauth.LoadUser(c, c.App.DB, "id=$1", id)
	if err != nil {
		return nil, err
	}
	c.Session.SetTeamID(team)
	c.AuditLogin("auth.user.registered", "info", user)
	if err := c.Login(user, c.Input.Bool("remember")); err != nil {
		return nil, err
	}
	if team == 0 {
		return c.Redirect(c.Path("settings.index")), nil
	}
	return c.Redirect("/"), nil
}
