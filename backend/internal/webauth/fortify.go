package webauth

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"app/internal/cryptreader"
	"app/internal/phpserialize"
	"app/internal/websession"

	"github.com/redis/go-redis/v9"
	"go.laravel.com/hash"
	"golang.org/x/crypto/bcrypt"
)

// Answers of the Fortify controllers.
const (
	credentialsRefused  = "These credentials do not match our records."
	codeRefused         = "The provided two factor authentication code was invalid."
	recoveryCodeRefused = "The provided two factor recovery code was invalid."
)

// A refused login takes at least this time. The duration then does not tell whether the account exists.
const loginTime = 200 * time.Millisecond

func (a *App) registerAuth() {
	a.Handle("login.store", (*Context).storeLogin)
	a.Handle("logout", (*Context).destroyLogin)
	a.Handle("two-factor.login.store", (*Context).storeTwoFactor)
	a.Handle("password.confirm.store", (*Context).storeConfirmation)
	a.Handle("password.confirmation", (*Context).confirmationStatus)
}

// texts validates string inputs. nullable accepts a missing value.
func (c *Context) texts(nullable bool, names ...string) error {
	invalid := &Invalid{}
	for _, name := range names {
		value := c.Input[name]
		label := strings.ReplaceAll(name, "_", " ")
		if text, ok := value.(string); !nullable && (value == nil || ok && websession.Trim(text) == "") {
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

// absent is a password hash for accounts that do not exist. Its check takes as long as a real one.
var absent = sync.OnceValue(func() string {
	made, err := bcrypt.GenerateFromPassword([]byte(websession.Random(40)), bcryptRounds())
	if err != nil {
		panic(err)
	}
	return string(made)
})

func bcryptRounds() int {
	if rounds, err := strconv.Atoi(Setting("BCRYPT_ROUNDS", "10")); err == nil && rounds >= bcrypt.MinCost && rounds <= bcrypt.MaxCost {
		return rounds
	}
	return bcrypt.DefaultCost
}

func (c *Context) storeLogin() (*Response, error) {
	if err := c.texts(false, "email", "password"); err != nil {
		return nil, err
	}
	started := time.Now()
	email := asciiLower(c.Input.String("email"))
	user, err := loadUser(c, c.App.DB, "email=$1", email)
	if err != nil {
		return nil, err
	}
	password := c.Input.String("password")
	valid := false
	if user != nil && user.password != "" {
		valid = user.check(password)
	} else {
		hash.Check(password, absent())
	}
	if !valid {
		c.auditFailedLogin(c.Input.String("email"))
		select {
		case <-time.After(loginTime - time.Since(started)):
		case <-c.Done():
		}
		return nil, Fail("email", credentialsRefused)
	}
	if _, err := c.App.DB.ExecContext(c, `UPDATE users SET updated_at=$2 WHERE id=$1`, user.ID, c.App.timestamp()); err != nil {
		return nil, err
	}
	if len(user.teams) == 0 {
		if err := c.recreatePersonalTeam(user); err != nil {
			return nil, err
		}
	}
	if team := user.resolveStoredTeam(); team != nil {
		c.Session.SetTeamID(team.ID)
	}
	remember := c.Input.Bool("remember")
	if user.challenges() {
		c.challenge(user, remember)
		if c.wantsJSON() {
			return c.JSON(http.StatusOK, map[string]bool{"two_factor": true})
		}
		return c.Redirect(c.Path("two-factor.login")), nil
	}
	if err := c.login(user, remember); err != nil {
		return nil, err
	}
	if c.wantsJSON() {
		return c.JSON(http.StatusOK, map[string]bool{"two_factor": false})
	}
	return c.Intended(), nil
}

// challenges tells whether the login of the user needs a second factor.
func (u *User) challenges() bool { return u.secret != "" && u.TwoFactor }

// challenge keeps the user for the page that asks for the second factor. Nobody is signed in yet.
func (c *Context) challenge(user *User, remember bool) {
	c.Session.Put("login.id", user.ID)
	c.Session.Put("login.remember", remember)
	c.Session.Put("login.password_hash", c.App.cookieHash(user.password))
}

// asciiLower is strtolower() of PHP 8, which changes only ASCII letters.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

func (c *Context) destroyLogin() (*Response, error) {
	if err := c.logout(); err != nil {
		return nil, err
	}
	if c.wantsJSON() {
		return c.Empty(http.StatusNoContent), nil
	}
	return c.Redirect("/"), nil
}

// forgetStaleChallenge ends a pending 2FA challenge after a password change. The right old password must not be enough.
func (c *Context) forgetStaleChallenge() error {
	if !c.Session.Has("login.id") {
		return nil
	}
	user, err := c.challenged()
	if err != nil {
		return err
	}
	if user == nil || !same(c.App.cookieHash(user.password), c.Session.String("login.password_hash")) {
		c.Session.Forget("login")
	}
	return nil
}

func (c *Context) challenged() (*User, error) {
	id, ok := c.Session.Int("login.id")
	if !ok {
		return nil, nil
	}
	return loadUser(c, c.App.DB, "id=$1", id)
}

func (c *Context) refuseTwoFactor() (*Response, error) {
	field, message := "code", codeRefused
	if value := c.Input["recovery_code"]; value != nil {
		field, message = "recovery_code", recoveryCodeRefused
	}
	if c.wantsJSON() {
		return nil, Fail(field, message)
	}
	c.Session.FlashErrors("", websession.FieldError{Field: field, Message: message})
	return c.Redirect(c.Path("two-factor.login")), nil
}

func (c *Context) storeTwoFactor() (*Response, error) {
	if err := c.texts(true, "code", "recovery_code"); err != nil {
		return nil, err
	}
	user, err := c.challenged()
	if err != nil {
		return nil, err
	}
	if user == nil {
		return c.refuseTwoFactor()
	}
	valid := false
	if code := c.Input.String("recovery_code"); code != "" {
		valid, err = c.useRecoveryCode(user, code)
	}
	if code := c.Input.String("code"); err == nil && !valid && code != "" {
		valid, err = c.useCode(user, code)
	}
	if err != nil {
		return nil, err
	}
	if !valid {
		c.auditLogin("auth.user.two_factor_failed", "warning", user)
		return c.refuseTwoFactor()
	}
	remember := c.Session.Get("login.remember").Truthy()
	c.Session.Forget("login.id", "login.remember")
	if err := c.login(user, remember); err != nil {
		return nil, err
	}
	if c.wantsJSON() {
		return c.Empty(http.StatusNoContent), nil
	}
	return c.Intended(), nil
}

// The key and its value are the ones of Fortify, so a code that one runtime accepted is refused by the other.
// It stores the step that the code belongs to. Fortify stores the current step, so the code of the next step works twice there.
var claimStep = redis.NewScript(`
local used = tonumber(redis.call('GET', KEYS[1]) or -1)
if used >= tonumber(ARGV[1]) then return 0 end
redis.call('SET', KEYS[1], ARGV[1], 'EX', 120)
return 1
`)

func (c *Context) useCode(user *User, code string) (bool, error) {
	secret, err := cryptreader.SerializedString(c.App.Crypt, user.secret)
	if err != nil {
		return false, err
	}
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(strings.ToUpper(secret), "="))
	if err != nil {
		return false, errors.New("the two-factor secret is not valid")
	}
	step := matchStep(key, code, c.App.Now().Unix()/30)
	if step < 0 {
		return false, nil
	}
	name := fmt.Sprintf("%sfortify.2fa_codes.%x", c.App.CachePrefix, md5.Sum([]byte(code)))
	return claimStep.Run(c, c.App.Redis, []string{name}, step).Bool()
}

// matchStep returns the time step of a code, one step before or after now, or -1. It compares all steps.
func matchStep(key []byte, code string, now int64) int64 {
	found := int64(-1)
	for step := now + 1; step >= now-1; step-- {
		if subtle.ConstantTimeCompare([]byte(totp(key, step)), []byte(code)) == 1 {
			found = step
		}
	}
	return found
}

func totp(key []byte, step int64) string {
	mac := hmac.New(sha1.New, key)
	_ = binary.Write(mac, binary.BigEndian, step)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[offset:])&0x7fffffff)%1_000_000)
}

// useRecoveryCode replaces the code in the same transaction that reads it, so that two requests cannot use it.
func (c *Context) useRecoveryCode(user *User, given string) (bool, error) {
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
		if same(code, given) && used < 0 {
			used = i
		}
	}
	if used < 0 {
		return false, nil
	}
	codes[used] = websession.Random(10) + "-" + websession.Random(10)
	raw, err := json.Marshal(codes)
	if err != nil {
		return false, err
	}
	sealed := c.App.Crypt.EncryptString(phpserialize.Text(string(raw)).Encode())
	if _, err := tx.ExecContext(c, `UPDATE users SET two_factor_recovery_codes=$2,updated_at=$3 WHERE id=$1`, user.ID, sealed, c.App.timestamp()); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (c *Context) storeConfirmation() (*Response, error) {
	if err := c.texts(true, "password"); err != nil {
		return nil, err
	}
	err := c.ConfirmPassword(c.Input.String("password"))
	var invalid *Invalid
	if errors.As(err, &invalid) && invalid.Status == 0 && !c.wantsJSON() {
		c.Session.FlashErrors("", invalid.Errors...)
		return c.Back(), nil
	}
	if err != nil {
		return nil, err
	}
	c.Session.Put("auth.password_confirmed_at", c.App.Now().Unix())
	if c.wantsJSON() {
		return c.Empty(http.StatusCreated), nil
	}
	return c.Intended(), nil
}

func (c *Context) confirmationStatus() (*Response, error) {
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
