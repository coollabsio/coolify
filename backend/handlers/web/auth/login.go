// Package auth serves the sign-in, the registration, the reset of a password, two-factor authentication, passkeys, OAuth and invitations.
package auth

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"app/internal/cryptreader"
	"app/internal/identity"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/websession"

	"go.laravel.com/hash"
	"go.laravel.com/str"
)

// Answers of the Fortify controllers.
const (
	credentialsRefused  = "These credentials do not match our records."
	codeRefused         = "The provided two factor authentication code was invalid."
	recoveryCodeRefused = "The provided two factor recovery code was invalid."
)

// A refused login takes at least this time. The duration then does not tell whether the account exists.
const loginTime = 200 * time.Millisecond

// texts validates string inputs. nullable accepts a missing value.
func texts(c *webauth.Context, nullable bool, names ...string) error {
	invalid := &webauth.Invalid{}
	for _, name := range names {
		value := c.Input[name]
		label := strings.ReplaceAll(name, "_", " ")
		if text, ok := value.(string); !nullable && (value == nil || ok && !phpvalue.Filled(text)) {
			invalid.Errors = append(invalid.Errors, websession.FieldError{Field: name, Message: "The " + label + " field is required."})
		} else if value != nil && !ok {
			invalid.Errors = append(invalid.Errors, websession.FieldError{Field: name, Message: "The " + label + " field must be a string."})
		}
	}
	if len(invalid.Errors) > 0 {
		return invalid
	}
	return nil
}

func StoreLogin(c *webauth.Context) (*webauth.Response, error) {
	if err := texts(c, false, "email", "password"); err != nil {
		return nil, err
	}
	started := time.Now()
	email := phpvalue.ASCIILower(c.Input.String("email"))
	user, err := webauth.LoadUser(c, c.App.DB, "email=$1", email)
	if err != nil {
		return nil, err
	}
	password := c.Input.String("password")
	valid := false
	if user != nil && user.HasPassword() {
		valid = user.Check(password)
	} else {
		hash.Check(password, identity.AbsentPassword())
	}
	if !valid {
		c.AuditFailedLogin(c.Input.String("email"))
		select {
		case <-time.After(loginTime - time.Since(started)):
		case <-c.Done():
		}
		return nil, webauth.Fail("email", credentialsRefused)
	}
	if _, err := c.App.DB.ExecContext(c, `UPDATE users SET updated_at=$2 WHERE id=$1`, user.ID, c.App.Timestamp()); err != nil {
		return nil, err
	}
	if len(user.Teams()) == 0 {
		if err := c.RecreatePersonalTeam(user); err != nil {
			return nil, err
		}
	}
	if team := user.ResolveStoredTeam(); team != nil {
		c.Session.SetTeamID(team.ID)
	}
	remember := c.Input.Bool("remember")
	if user.NeedsCode() {
		c.Challenge(user, remember)
		if c.WantsJSON() {
			return c.JSON(http.StatusOK, map[string]bool{"two_factor": true})
		}
		return c.Redirect(c.Path("two-factor.login")), nil
	}
	if err := c.Login(user, remember); err != nil {
		return nil, err
	}
	if c.WantsJSON() {
		return c.JSON(http.StatusOK, map[string]bool{"two_factor": false})
	}
	return c.Intended(), nil
}

func DestroyLogin(c *webauth.Context) (*webauth.Response, error) {
	if err := c.Logout(); err != nil {
		return nil, err
	}
	if c.WantsJSON() {
		return c.Empty(http.StatusNoContent), nil
	}
	return c.Redirect("/"), nil
}

func refuseTwoFactor(c *webauth.Context) (*webauth.Response, error) {
	field, message := "code", codeRefused
	if value := c.Input["recovery_code"]; value != nil {
		field, message = "recovery_code", recoveryCodeRefused
	}
	if c.WantsJSON() {
		return nil, webauth.Fail(field, message)
	}
	c.Session.FlashErrors("", websession.FieldError{Field: field, Message: message})
	return c.Redirect(c.Path("two-factor.login")), nil
}

func StoreTwoFactor(c *webauth.Context) (*webauth.Response, error) {
	if err := texts(c, true, "code", "recovery_code"); err != nil {
		return nil, err
	}
	user, err := c.Challenged()
	if err != nil {
		return nil, err
	}
	if user == nil {
		return refuseTwoFactor(c)
	}
	valid := false
	if code := c.Input.String("recovery_code"); code != "" {
		valid, err = useRecoveryCode(c, user, code)
	}
	if code := c.Input.String("code"); err == nil && !valid && code != "" {
		valid, err = c.UseCode(user, code)
	}
	if err != nil {
		return nil, err
	}
	if !valid {
		c.AuditLogin("auth.user.two_factor_failed", "warning", user)
		return refuseTwoFactor(c)
	}
	remember := c.Session.Get("login.remember").Truthy()
	c.Session.Forget("login.id", "login.remember")
	if err := c.Login(user, remember); err != nil {
		return nil, err
	}
	if c.WantsJSON() {
		return c.Empty(http.StatusNoContent), nil
	}
	return c.Intended(), nil
}

// useRecoveryCode replaces the code in the same transaction that reads it, so that two requests cannot use it.
func useRecoveryCode(c *webauth.Context, user *webauth.User, given string) (bool, error) {
	tx, err := c.App.DB.BeginTx(c, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var stored string
	if err := tx.QueryRowContext(c, `SELECT COALESCE(two_factor_recovery_codes,'') FROM users WHERE id=$1 FOR UPDATE`, user.ID).Scan(&stored); err != nil {
		return false, err
	}
	if stored == "" {
		return false, nil
	}
	text, err := cryptreader.SerializedString(c.App.Crypt, stored)
	if err != nil {
		return false, err
	}
	var codes []string
	if err := json.Unmarshal([]byte(text), &codes); err != nil {
		return false, errors.New("the recovery codes are not valid")
	}
	used := -1
	for i, code := range codes {
		if webauth.Same(code, given) && used < 0 {
			used = i
		}
	}
	if used < 0 {
		return false, nil
	}
	codes[used] = str.Random(10) + "-" + str.Random(10)
	raw, err := json.Marshal(codes)
	if err != nil {
		return false, err
	}
	sealed := c.App.Crypt.EncryptString(phpserialize.Text(string(raw)).Encode())
	if _, err := tx.ExecContext(c, `UPDATE users SET two_factor_recovery_codes=$2,updated_at=$3 WHERE id=$1`, user.ID, sealed, c.App.Timestamp()); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func StoreConfirmation(c *webauth.Context) (*webauth.Response, error) {
	if err := texts(c, true, "password"); err != nil {
		return nil, err
	}
	err := c.ConfirmPassword(c.Input.String("password"))
	var invalid *webauth.Invalid
	if errors.As(err, &invalid) && invalid.Status == 0 && !c.WantsJSON() {
		c.Session.FlashErrors("", invalid.Errors...)
		return c.Back(), nil
	}
	if err != nil {
		return nil, err
	}
	c.Session.Put("auth.password_confirmed_at", c.App.Now().Unix())
	if c.WantsJSON() {
		return c.Empty(http.StatusCreated), nil
	}
	return c.Intended(), nil
}

func ConfirmationStatus(c *webauth.Context) (*webauth.Response, error) {
	at, _ := c.Session.Int("auth.password_confirmed_at")
	seconds := int64(c.App.PasswordTimeout / time.Second)
	switch value := c.Input["seconds"].(type) {
	case string:
		seconds, _ = strconv.ParseInt(value, 10, 64)
	case json.Number:
		seconds, _ = value.Int64()
	}
	age := c.App.Now().Unix() - at
	confirmed := age < seconds
	response, err := c.JSON(http.StatusOK, map[string]bool{"confirmed": confirmed})
	if err == nil && confirmed && age != 0 {
		response.Header.Set("X-Retry-After", strconv.FormatInt(age, 10))
	}
	return response, err
}
