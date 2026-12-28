package webauth

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"app/internal/cryptreader"
	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/qrcode"
	"app/internal/runtimestore"
	"app/internal/websession"

	"go.laravel.com/str"
)

// sealed is encrypt($text), which PHP reads with decrypt().
func (a *App) sealed(text string) string {
	return a.Crypt.EncryptString(phpserialize.Text(text).Encode())
}

func (a *App) recoveryCodes() (string, error) {
	codes := make([]string, 8)
	for i := range codes {
		codes[i] = str.Random(10) + "-" + str.Random(10)
	}
	raw, err := json.Marshal(codes)
	return a.sealed(string(raw)), err
}

// EnableTwoFactor makes a secret. The login asks for a code only after the user confirmed the secret with one.
func (c *Context) EnableTwoFactor(force bool) error {
	if c.User.secret != "" && !force {
		return nil
	}
	random := make([]byte, 10)
	_, _ = rand.Read(random)
	secret := c.App.sealed(base32.StdEncoding.EncodeToString(random))
	codes, err := c.App.recoveryCodes()
	if err != nil {
		return err
	}
	if _, err := c.App.DB.ExecContext(c, `UPDATE users SET two_factor_secret=$2,two_factor_recovery_codes=$3,updated_at=$4 WHERE id=$1`,
		c.User.ID, secret, codes, c.App.Timestamp()); err != nil {
		return err
	}
	c.User.secret, c.User.recovery = secret, codes
	c.AuditLogin("auth.user.two_factor_enabled", "info", c.User)
	return nil
}

func (c *Context) DisableTwoFactor() error {
	result, err := c.App.DB.ExecContext(c, `UPDATE users SET two_factor_secret=NULL,two_factor_recovery_codes=NULL,two_factor_confirmed_at=NULL,updated_at=$2 WHERE id=$1
 AND (two_factor_secret IS NOT NULL OR two_factor_recovery_codes IS NOT NULL OR two_factor_confirmed_at IS NOT NULL)`, c.User.ID, c.App.Timestamp())
	if err != nil {
		return err
	}
	c.User.secret, c.User.recovery, c.User.TwoFactor = "", "", false
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return err
	}
	c.AuditLogin("auth.user.two_factor_disabled", "info", c.User)
	return nil
}

func (c *Context) NewRecoveryCodes() error {
	codes, err := c.App.recoveryCodes()
	if err != nil {
		return err
	}
	if _, err := c.App.DB.ExecContext(c, `UPDATE users SET two_factor_recovery_codes=$2,updated_at=$3 WHERE id=$1`, c.User.ID, codes, c.App.Timestamp()); err != nil {
		return err
	}
	c.User.recovery = codes
	c.AuditLogin("auth.user.recovery_codes_regenerated", "info", c.User)
	return nil
}

// TwoFactorSetup is what an authenticator app needs: a QR code, the secret and its URL.
type TwoFactorSetup struct{ SVG, Secret, URL string }

// TwoFactorSetup returns nil for a user without a secret.
func (c *Context) TwoFactorSetup() (*TwoFactorSetup, error) {
	if c.User.secret == "" {
		return nil, nil
	}
	secret, err := cryptreader.SerializedString(c.App.Crypt, c.User.secret)
	if err != nil {
		return nil, err
	}
	app := phpvalue.RawURLEncode(c.App.Name)
	link := "otpauth://totp/" + app + ":" + phpvalue.RawURLEncode(c.User.Email) + "?secret=" + secret + "&issuer=" + app + "&algorithm=SHA1&digits=6&period=30"
	svg, err := qrcode.SVG(link)
	return &TwoFactorSetup{svg, secret, link}, err
}

// RecoveryCodes returns an empty list for a user without 2FA.
func (c *Context) RecoveryCodes() ([]string, error) {
	codes := []string{}
	if c.User.secret == "" || c.User.recovery == "" {
		return codes, nil
	}
	text, err := cryptreader.SerializedString(c.App.Crypt, c.User.recovery)
	if err != nil {
		return nil, err
	}
	return codes, json.Unmarshal([]byte(text), &codes)
}

// CheckPassword is checkCurrentUserPassword() with the message for a refused password: the seconds to wait after five
// wrong ones, or else wrong.
func (c *Context) CheckPassword(password any, wrong string) (message string, err error) {
	text, _ := password.(string)
	var refused *Invalid
	if err := c.ConfirmPassword(text); !errors.As(err, &refused) {
		return "", err
	}
	if message, err = c.CurrentPasswordWait(); err == nil && message == "" {
		message = wrong
	}
	return message, err
}

// AskPassword is verifyPasswordConfirmation(). The message is empty when the password is right, or not needed.
func (c *Context) AskPassword(password any, honorTwoStepSetting bool) (message string, checked bool, err error) {
	return c.AskPasswordOr(password, honorTwoStepSetting, "The provided password is incorrect.")
}

// AskPasswordOr is AskPassword with another message for a wrong password.
func (c *Context) AskPasswordOr(password any, honorTwoStepSetting bool, wrong string) (message string, checked bool, err error) {
	settings, err := c.Settings()
	if err != nil {
		return "", false, err
	}
	required, err := c.RequiresPassword()
	if err != nil || !required || c.RecentlyConfirmed() || honorTwoStepSetting && settings.DisableTwoStepConfirmation {
		return "", false, err
	}
	message, err = c.CheckPassword(password, wrong)
	return message, true, err
}

// WrongPassword is the answer that the confirmation dialog shows below its password field.
func (c *Context) WrongPassword(message string) (*Response, error) {
	return c.JSON(http.StatusUnprocessableEntity, inertia.P("errors", inertia.P("password", []string{message})))
}

// ChangeOwnPassword is App\Actions\User\ChangeUserPassword of the profile page. The message is empty when the password
// changed. Every session of the user is over then.
func (c *Context) ChangeOwnPassword(current, password, confirmation any) (message string, err error) {
	invalid := &Invalid{}
	if text, ok := current.(string); current == nil || ok && !phpvalue.Filled(text) {
		invalid.Errors = append(invalid.Errors, websession.FieldError{Field: "current_password", Message: "The current password field is required."})
	}
	invalid.Errors = append(invalid.Errors, FieldMessages("new_password", c.NewPassword("new_password", password, confirmation)).Errors...)
	if len(invalid.Errors) > 0 {
		return "", invalid
	}
	if message, err := c.CheckPassword(current, "Current password is incorrect."); err != nil || message != "" {
		return message, err
	}
	return "", c.ChangePassword(password.(string), "")
}

// HasSecret tells whether the user started the setup of an authenticator app.
func (u *User) HasSecret() bool { return u.secret != "" }

// NeedsCode tells whether the login of the user needs a second factor.
func (u *User) NeedsCode() bool { return u.secret != "" && u.TwoFactor }

// Challenge keeps the user for the page that asks for the second factor. Nobody is signed in yet.
func (c *Context) Challenge(user *User, remember bool) {
	c.Session.Put("login.id", user.ID)
	c.Session.Put("login.remember", remember)
	c.Session.Put("login.password_hash", c.App.cookieHash(user.password))
}

// forgetStaleChallenge ends a pending 2FA challenge after a password change. The right old password must not be enough.
func (c *Context) forgetStaleChallenge() error {
	if !c.Session.Has("login.id") {
		return nil
	}
	user, err := c.Challenged()
	if err != nil {
		return err
	}
	if user == nil || !Same(c.App.cookieHash(user.password), c.Session.String("login.password_hash")) {
		c.Session.Forget("login")
	}
	return nil
}

func (c *Context) Challenged() (*User, error) {
	id, ok := c.Session.Int("login.id")
	if !ok {
		return nil, nil
	}
	return LoadUser(c, c.App.DB, "id=$1", id)
}

// The key and its value are the ones of Fortify, so a code that one runtime accepted is refused by the other.
// It stores the step that the code belongs to. Fortify stores the current step, so the code of the next step works twice there.
var claimStep = runtimestore.NewScript(`
local used = tonumber(redis.call('GET', KEYS[1]) or -1)
if used >= tonumber(ARGV[1]) then return 0 end
redis.call('SET', KEYS[1], ARGV[1], 'EX', 120)
return 1
`, func(tx *runtimestore.Tx, keys, args []string) any {
	if tx.Int(keys[0], -1) >= runtimestore.Number(args[0]) {
		return int64(0)
	}
	tx.Set(keys[0], args[0], 2*time.Minute)
	return int64(1)
})

func (c *Context) UseCode(user *User, code string) (bool, error) {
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
