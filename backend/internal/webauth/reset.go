package webauth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/websession"

	"go.laravel.com/hash"
)

const (
	resetSent    = "If an account exists with this email address, you will receive a password reset link shortly."
	resetRefused = "This password reset token is invalid."
	resetDone    = "Your password has been reset."
	resetExpires = 600 * time.Second
	resetPause   = 60 * time.Second
)

func SendResetLink(c *Context) (*Response, error) {
	settings, err := c.Settings()
	if err != nil {
		return nil, err
	}
	if !settings.Mail {
		return c.JSON(http.StatusBadRequest, map[string]string{"message": "Transactional emails are not active"})
	}
	if invalid := c.Form().Validate(nil, apiwrite.F("email", "required|email")); invalid.Any() {
		return nil, Errors(invalid)
	}
	// The answer comes first. Its time and an error of the email do not tell whether the account exists.
	background, email := context.WithoutCancel(c), asciiLower(c.Input.String("email"))
	Background("send a password reset link", func() {
		ctx, cancel := context.WithTimeout(background, 2*time.Minute)
		defer cancel()
		if err := sendResetLink(c.App, ctx, email); err != nil {
			logError("send a password reset link", err)
		}
	})
	if c.WantsJSONTemp() {
		return c.JSON(http.StatusOK, map[string]string{"message": resetSent})
	}
	c.Session.Flash("status", resetSent)
	return c.Back(), nil
}

// sendResetLink is PasswordBroker::sendResetLink(): one link in a minute. PHP and Go accept the links of each other.
func sendResetLink(a *App, ctx context.Context, email string) error {
	var known bool
	if err := a.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE email=$1)`, email).Scan(&known); err != nil || !known {
		return err
	}
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	token := hex.EncodeToString(secret)
	hashed, err := HashPasswordTemp(token)
	if err != nil {
		return err
	}
	now := a.Now()
	result, err := a.DB.ExecContext(ctx, `INSERT INTO password_reset_tokens(email,token,created_at) VALUES($1,$2,$3)
 ON CONFLICT(email) DO UPDATE SET token=EXCLUDED.token,created_at=EXCLUDED.created_at WHERE password_reset_tokens.created_at IS NULL OR password_reset_tokens.created_at<=$4`,
		email, hashed, now.UTC().Format(time.DateTime), now.Add(-resetPause).UTC().Format(time.DateTime))
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return err
	}
	return a.Mail.ResetPassword(ctx, email, token)
}

// refuseReset is one answer for an unknown address, a wrong token and an expired token. It takes the same time for all.
func refuseReset(c *Context, started time.Time) (*Response, error) {
	select {
	case <-time.After(loginTime - time.Since(started)):
	case <-c.Done():
	}
	if c.WantsJSONTemp() {
		return nil, Fail("email", resetRefused)
	}
	c.Session.FlashInput(map[string]any{"email": c.Input["email"]})
	c.Session.FlashErrors("", websession.FieldError{Field: "email", Message: resetRefused})
	return c.Back(), nil
}

func StoreReset(c *Context) (*Response, error) {
	started := time.Now()
	if invalid := c.Form().Validate(nil, apiwrite.F("token", "required"), apiwrite.F("email", "required|email"), apiwrite.F("password", "required")); invalid.Any() {
		return nil, Errors(invalid)
	}
	email, token := c.Input.String("email"), c.Input.String("token")
	user, err := loadUser(c, c.App.DB, "email=$1", email)
	if err != nil {
		return nil, err
	}
	stored := ""
	if user != nil {
		err := c.App.DB.QueryRowContext(c, `SELECT token FROM password_reset_tokens WHERE email=$1 AND created_at>$2`, user.Email,
			c.App.Now().Add(-resetExpires).UTC().Format(time.DateTime)).Scan(&stored)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if stored == "" {
		hash.Check(token, AbsentPassword())
		return refuseReset(c, started)
	}
	if !hash.Check(token, stored) {
		return refuseReset(c, started)
	}
	// A weak password does not use up the link.
	if messages := c.NewPassword("password", c.Input["password"], c.Input["password_confirmation"]); len(messages) > 0 {
		return nil, fieldMessages("password", messages)
	}
	hashed, err := HashPasswordTemp(c.Input.String("password"))
	if err != nil {
		return nil, err
	}
	used, verifies := false, false
	var taken *RemovedAccess
	err = c.App.Write.InTx(c, func(u *apiwrite.Unit) error {
		result, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM password_reset_tokens WHERE email=$1 AND token=$2`, user.Email, stored)
		if err != nil {
			return err
		}
		if rows, err := result.RowsAffected(); err != nil || rows == 0 {
			return err
		}
		used = true
		var invited, verified bool
		if err := u.Tx.QueryRowContext(u.Ctx, `SELECT COALESCE(created_by_invitation,false),email_verified_at IS NOT NULL FROM users WHERE id=$1 FOR UPDATE`, user.ID).Scan(&invited, &verified); err != nil {
			return err
		}
		verifies = invited && !verified
		// The hand-over removes every other way into the account of an invitation, so only the owner of the address uses it now.
		if _, err := u.Tx.ExecContext(u.Ctx, `UPDATE users SET password=$2,force_password_reset=false,created_by_invitation=false,remember_token=$3,updated_at=$4,
 email_verified_at=CASE WHEN $5 THEN $4 ELSE email_verified_at END WHERE id=$1`,
			user.ID, hashed, newRememberToken(), c.App.timestamp(), verifies); err != nil {
			return err
		}
		if invited {
			taken, err = handOver(c, u, user.ID, "invitation_account_password_reset")
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if !used {
		return refuseReset(c, started)
	}
	if verifies {
		c.auditLogin("auth.user.email_verified", "info", user)
	}
	if err := finishHandover(c, taken); err != nil {
		return nil, err
	}
	if err := c.SignOutEverywhere(user.ID); err != nil {
		return nil, err
	}
	c.auditLogin("auth.user.password_reset", "info", user)
	if c.WantsJSONTemp() {
		return c.JSON(http.StatusOK, map[string]string{"message": resetDone})
	}
	c.Session.Flash("status", resetDone)
	return c.Redirect(c.Path("login")), nil
}

func fieldMessages(field string, messages []string) *Invalid {
	out := &Invalid{}
	for _, message := range messages {
		out.Errors = append(out.Errors, websession.FieldError{Field: field, Message: message})
	}
	return out
}

// ChangePassword saves the new password of the signed-in user and ends all of the sessions, also this one. reason goes to
// the audit log when it is not empty.
func (c *Context) ChangePassword(password, reason string) error {
	hashed, err := HashPasswordTemp(password)
	if err != nil {
		return err
	}
	if _, err := c.App.DB.ExecContext(c, `UPDATE users SET password=$2,force_password_reset=CASE WHEN $3 THEN false ELSE force_password_reset END,updated_at=$4 WHERE id=$1`,
		c.User.ID, hashed, reason == "forced_reset", c.App.timestamp()); err != nil {
		return err
	}
	var team any
	if c.Team != nil {
		team = c.Team.ID
	}
	context := apiwrite.M("team_id", team, "resource", "user", "user_name", c.User.Name)
	if reason != "" {
		context.Set("reason", reason)
	}
	c.Audit("ui.user.password_changed", "info", context)
	return c.SignOutEverywhere(c.User.ID)
}

// currentPasswordWait is currentUserPasswordThrottleMessage(): it does not count an attempt.
func (c *Context) currentPasswordWait() (string, error) {
	key := c.App.CachePrefix + "current-password:" + strconv.FormatInt(c.User.ID, 10)
	values, err := c.App.Redis.MGet(c, key, key+":timer").Result()
	if err != nil {
		return "", err
	}
	count, _ := values[0].(string)
	reset, _ := values[1].(string)
	if reset == "" || atoi(count) < 5 {
		return "", nil
	}
	return fmt.Sprintf("Too many attempts. Try again in %d seconds.", max(0, atoi(reset)-c.App.Now().Unix())), nil
}

func UpdatePassword(c *Context) (*Response, error) {
	c.Input["_error_bag"] = "updatePassword"
	wait, err := c.currentPasswordWait()
	if err != nil {
		return nil, err
	}
	if wait != "" {
		invalid := Fail("current_password", wait)
		invalid.Status = http.StatusTooManyRequests
		return nil, invalid
	}
	invalid := c.Form().Validate(nil, apiwrite.F("current_password", "required|string"))
	if given, ok := c.Input["current_password"].(string); ok && websession.Trim(given) != "" {
		var refused *Invalid
		if err := c.ConfirmPassword(given); errors.As(err, &refused) {
			invalid.Add("current_password", "The provided password does not match your current password.")
		} else if err != nil {
			return nil, err
		}
	}
	for _, message := range c.NewPassword("password", c.Input["password"], c.Input["password_confirmation"]) {
		invalid.Add("password", message)
	}
	if invalid.Any() {
		return nil, Errors(invalid)
	}
	email := c.User.Email
	if err := c.ChangePassword(c.Input.String("password"), ""); err != nil {
		return nil, err
	}
	if _, err := c.App.DB.ExecContext(c, `DELETE FROM password_reset_tokens WHERE email=$1`, email); err != nil {
		return nil, err
	}
	return Fortified(c, http.StatusOK, "password-updated"), nil
}

// Fortified is the answer of the Fortify actions: an empty JSON body, or the page of the form with a status.
func Fortified(c *Context, status int, flash string) *Response {
	if c.WantsJSONTemp() {
		return c.Empty(status)
	}
	c.Session.Flash("status", flash)
	return c.Back()
}

func ForcedReset(c *Context) (*Response, error) {
	if !c.User.ForcePasswordReset {
		return c.Redirect(c.Path("dashboard")), nil
	}
	return c.Render("Account/ForcePasswordReset", inertia.P("email", c.User.Email, "url", c.Path("auth.force-password-reset.store")))
}

func StoreForcedReset(c *Context) (*Response, error) {
	if !c.User.ForcePasswordReset {
		return c.Redirect(c.Path("dashboard")), nil
	}
	message, err := c.LimitForm("forced-password-reset", 10, 60)
	if err != nil {
		return nil, err
	}
	if message == "" {
		messages := c.NewPassword("password", c.Input["password"], c.Input["password_confirmation"])
		if len(messages) == 0 {
			if err := c.ChangePassword(c.Input.String("password"), "forced_reset"); err != nil {
				return nil, err
			}
			return c.Redirect(c.Path("dashboard")), nil
		}
		message = messages[0]
		if more := len(messages) - 1; more == 1 {
			message += " (and 1 more error)"
		} else if more > 1 {
			message += fmt.Sprintf(" (and %d more errors)", more)
		}
	}
	c.Flash("toast", map[string]any{"type": "error", "title": "Error", "description": strings.ReplaceAll(html.EscapeString(message), "&#34;", "&quot;")})
	c.ShownAsTemp = c.Path("auth.force-password-reset")
	if ui := c.Query("ui"); ui != "" && ui != "0" {
		c.ShownAsTemp += "?ui=" + ui
	}
	return ForcedReset(c)
}

func ResendVerification(c *Context) (*Response, error) {
	toast := func(status int, kind, title string) (*Response, error) {
		return c.JSON(status, inertia.P("toast", inertia.P("type", kind, "title", title)))
	}
	keys := []string{"verify-email-resend:" + strconv.FormatInt(c.User.ID, 10), "verify-email-resend-ip:" + c.ClientIP()}
	for _, key := range keys {
		name := c.App.CachePrefix + key
		values, err := c.App.Redis.MGet(c, name, name+":timer").Result()
		if err != nil {
			return nil, err
		}
		count, _ := values[0].(string)
		if reset, ok := values[1].(string); ok && atoi(count) >= 1 {
			return toast(http.StatusTooManyRequests, "error", fmt.Sprintf("Too many requests. Please try again in %d seconds.", max(0, atoi(reset)-c.App.Now().Unix())))
		}
	}
	for _, key := range keys {
		allowed, wait, err := c.Limit(key, 1, 300)
		if err != nil {
			return nil, err
		}
		if !allowed {
			return toast(http.StatusTooManyRequests, "error", fmt.Sprintf("Too many requests. Please try again in %d seconds.", wait))
		}
	}
	if err := c.App.Mail.VerifyEmail(c, c.User.ID); err != nil {
		logError("send a verification email", err)
		return toast(http.StatusInternalServerError, "error", err.Error())
	}
	return toast(http.StatusOK, "success", "Email verification link sent!")
}

func ConfirmEmail(c *Context) (*Response, error) {
	digest := sha256.Sum256([]byte(c.User.Email))
	if !validSignature(c) || !same(c.Params["id"], strconv.FormatInt(c.User.ID, 10)) || !same(c.Params["hash"], hex.EncodeToString(digest[:])) {
		return nil, &Abort{Status: http.StatusForbidden}
	}
	result, err := c.App.DB.ExecContext(c, `UPDATE users SET email_verified_at=$2,updated_at=$2 WHERE id=$1 AND email=$3 AND email_verified_at IS NULL`,
		c.User.ID, c.App.timestamp(), c.User.Email)
	if err != nil {
		return nil, err
	}
	if changed, err := result.RowsAffected(); err == nil && changed > 0 {
		c.auditLogin("auth.user.email_verified", "info", c.User)
	}
	return c.Redirect("/"), nil
}

// validSignature is $request->hasValidSignature(). The query stays as the browser sent it.
func validSignature(c *Context) bool {
	var kept []string
	for _, part := range strings.Split(c.R.URL.RawQuery, "&") {
		if part != "" && !strings.HasPrefix(part, "signature=") {
			kept = append(kept, part)
		}
	}
	signed := strings.TrimRight(c.root()+strings.TrimRight(c.R.URL.EscapedPath(), "/")+"?"+strings.Join(kept, "&"), "?")
	mac := hmac.New(sha256.New, []byte(c.App.Key))
	mac.Write([]byte(signed))
	given, err := hex.DecodeString(c.Query("signature"))
	if err != nil || subtle.ConstantTimeCompare(mac.Sum(nil), given) != 1 {
		return false
	}
	expires := c.Query("expires")
	return expires == "" || c.App.Now().Unix() <= atoi(expires)
}
