package webauth

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"app/internal/cryptreader"
	"app/internal/inertia"
	"app/internal/phpserialize"
	"app/internal/qrcode"
	"app/internal/websession"
)

const twoFactorBag = "confirmTwoFactorAuthentication"

func (a *App) registerTwoFactor() {
	a.Handle("two-factor.enable", func(c *Context) (*Response, error) {
		if err := c.enableTwoFactor(c.Input.Bool("force")); err != nil {
			return nil, err
		}
		if !c.User.TwoFactor {
			c.Session.Forget("two_factor_confirming_at")
		}
		return c.fortified(http.StatusOK, "two-factor-authentication-enabled"), nil
	})
	a.Handle("two-factor.confirm", (*Context).confirmTwoFactor)
	a.Handle("two-factor.disable", func(c *Context) (*Response, error) {
		if err := c.disableTwoFactor(); err != nil {
			return nil, err
		}
		return c.fortified(http.StatusOK, "two-factor-authentication-disabled"), nil
	})
	a.Handle("two-factor.regenerate-recovery-codes", func(c *Context) (*Response, error) {
		if err := c.newRecoveryCodes(); err != nil {
			return nil, err
		}
		return c.fortified(http.StatusOK, "recovery-codes-generated"), nil
	})
	a.Handle("two-factor.qr-code", (*Context).qrCode)
	a.Handle("two-factor.secret-key", (*Context).secretKey)
	a.Handle("two-factor.recovery-codes", func(c *Context) (*Response, error) {
		codes, err := c.RecoveryCodes()
		if err != nil {
			return nil, err
		}
		return c.JSON(http.StatusOK, codes)
	})
	a.Handle("two-factor.required", (*Context).requiredPage)
	a.Handle("two-factor.required.switch-team", (*Context).leaveForTeam)
	a.Handle("profile.two-factor", (*Context).changeTwoFactor)
}

// sealed is encrypt($text), which PHP reads with decrypt().
func (a *App) sealed(text string) string {
	return a.Crypt.EncryptString(phpserialize.Text(text).Encode())
}

func (a *App) recoveryCodes() (string, error) {
	codes := make([]string, 8)
	for i := range codes {
		codes[i] = websession.Random(10) + "-" + websession.Random(10)
	}
	raw, err := json.Marshal(codes)
	return a.sealed(string(raw)), err
}

// enableTwoFactor makes a secret. The login asks for a code only after the user confirmed the secret with one.
func (c *Context) enableTwoFactor(force bool) error {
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
		c.User.ID, secret, codes, c.App.timestamp()); err != nil {
		return err
	}
	c.User.secret, c.User.recovery = secret, codes
	c.auditLogin("auth.user.two_factor_enabled", "info", c.User)
	return nil
}

func (c *Context) disableTwoFactor() error {
	result, err := c.App.DB.ExecContext(c, `UPDATE users SET two_factor_secret=NULL,two_factor_recovery_codes=NULL,two_factor_confirmed_at=NULL,updated_at=$2 WHERE id=$1
 AND (two_factor_secret IS NOT NULL OR two_factor_recovery_codes IS NOT NULL OR two_factor_confirmed_at IS NOT NULL)`, c.User.ID, c.App.timestamp())
	if err != nil {
		return err
	}
	c.User.secret, c.User.recovery, c.User.TwoFactor = "", "", false
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return err
	}
	c.auditLogin("auth.user.two_factor_disabled", "info", c.User)
	return nil
}

func (c *Context) newRecoveryCodes() error {
	codes, err := c.App.recoveryCodes()
	if err != nil {
		return err
	}
	if _, err := c.App.DB.ExecContext(c, `UPDATE users SET two_factor_recovery_codes=$2,updated_at=$3 WHERE id=$1`, c.User.ID, codes, c.App.timestamp()); err != nil {
		return err
	}
	c.User.recovery = codes
	c.auditLogin("auth.user.recovery_codes_regenerated", "info", c.User)
	return nil
}

func (c *Context) confirmTwoFactor() (*Response, error) {
	code, valid := c.Input.String("code"), false
	if c.User.secret != "" && code != "" {
		var err error
		if valid, err = c.useCode(c.User, code); err != nil {
			return nil, err
		}
	}
	if !valid {
		c.Input["_error_bag"] = twoFactorBag
		return nil, Fail("code", codeRefused)
	}
	if _, err := c.App.DB.ExecContext(c, `UPDATE users SET two_factor_confirmed_at=$2,updated_at=$2 WHERE id=$1`, c.User.ID, c.App.timestamp()); err != nil {
		return nil, err
	}
	c.auditLogin("auth.user.two_factor_confirmed", "info", c.User)
	return c.fortified(http.StatusOK, "two-factor-authentication-confirmed"), nil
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
	app := rawEncode(c.App.Name)
	link := "otpauth://totp/" + app + ":" + rawEncode(c.User.Email) + "?secret=" + secret + "&issuer=" + app + "&algorithm=SHA1&digits=6&period=30"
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

func (c *Context) qrCode() (*Response, error) {
	setup, err := c.TwoFactorSetup()
	if err != nil {
		return nil, err
	}
	if setup == nil {
		return c.JSON(http.StatusOK, []string{})
	}
	return c.JSON(http.StatusOK, inertia.P("svg", setup.SVG, "url", setup.URL))
}

func (c *Context) secretKey() (*Response, error) {
	setup, err := c.TwoFactorSetup()
	if err != nil {
		return nil, err
	}
	if setup == nil {
		return nil, &Abort{Status: http.StatusNotFound, Message: "Two factor authentication has not been enabled."}
	}
	return c.JSON(http.StatusOK, inertia.P("secretKey", setup.Secret))
}

// requiredPage is for a member of a team that requires 2FA: set it up, or open a team that does not require it.
func (c *Context) requiredPage() (*Response, error) {
	status := c.Session.String("status")
	if c.User.TwoFactor && status != "two-factor-authentication-confirmed" {
		return c.Redirect(c.Path("dashboard")), nil
	}
	var codes, setup, codeError, team any
	teams := []any{}
	if c.User.TwoFactor {
		list, err := c.RecoveryCodes()
		if err != nil {
			return nil, err
		}
		codes = list
	} else {
		parts, err := c.TwoFactorSetup()
		if err != nil {
			return nil, err
		}
		if parts != nil {
			setup = inertia.P("qrCodeSvg", parts.SVG, "secret", parts.Secret, "url", parts.URL)
		}
		for _, team := range c.User.teams {
			if !team.TwoFactorRequired {
				teams = append(teams, inertia.P("id", team.ID, "name", team.Name))
			}
		}
	}
	for _, e := range c.Session.Messages(twoFactorBag) {
		if e.Field == "code" {
			codeError = e.Message
			break
		}
	}
	if c.Team != nil {
		team = c.Team.Name
	}
	return c.Render("Account/TwoFactorRequired", inertia.P("teamName", team, "recoveryCodes", codes, "setup", setup, "codeError", codeError, "teamsWithoutTwoFactor", teams,
		"urls", inertia.P("dashboard", c.Path("dashboard"), "switchTeam", c.Path("two-factor.required.switch-team"))))
}

func (c *Context) leaveForTeam() (*Response, error) {
	team := c.User.TeamByID(atoi(c.Input.String("team_id")))
	if c.Input.String("team_id") == "" || team == nil || team.TwoFactorRequired {
		return c.Redirect(c.Path("two-factor.required")), nil
	}
	if err := c.openTeam(team); err != nil {
		return nil, err
	}
	return c.Redirect(c.Path("dashboard")), nil
}

// CheckPassword is checkCurrentUserPassword() with the message for a refused password: the seconds to wait after five
// wrong ones, or else wrong.
func (c *Context) CheckPassword(password any, wrong string) (message string, err error) {
	text, _ := password.(string)
	var refused *Invalid
	if err := c.ConfirmPassword(text); !errors.As(err, &refused) {
		return "", err
	}
	if message, err = c.currentPasswordWait(); err == nil && message == "" {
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

// changeTwoFactor is the 2FA part of the profile page. It asks for the password, also when the instance turned off the
// two-step confirmation.
func (c *Context) changeTwoFactor() (*Response, error) {
	change, found := map[string]struct {
		run    func() error
		status string
	}{
		"enable":         {func() error { return c.enableTwoFactor(false) }, "two-factor-authentication-enabled"},
		"disable":        {c.disableTwoFactor, "two-factor-authentication-disabled"},
		"recovery-codes": {c.newRecoveryCodes, "recovery-codes-generated"},
	}[c.Params["change"]]
	if !found {
		return nil, NotFound
	}
	message, checked, err := c.AskPassword(c.Input["password"], false)
	if err != nil {
		return nil, err
	}
	if message != "" {
		return c.WrongPassword(message)
	}
	if checked {
		c.Session.Put("auth.password_confirmed_at", c.App.Now().Unix())
	}
	if err := change.run(); err != nil {
		return nil, err
	}
	c.Session.Flash("status", change.status)
	page := c.Path("profile")
	if sender, err := url.Parse(c.R.Header.Get("Referer")); err == nil && strings.EqualFold(sender.Hostname(), hostname(c.host)) && sender.RawQuery != "" {
		page += "?" + sender.RawQuery
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", page))
}

// ChangeOwnPassword is App\Actions\User\ChangeUserPassword of the profile page. The message is empty when the password
// changed. Every session of the user is over then.
func (c *Context) ChangeOwnPassword(current, password, confirmation any) (message string, err error) {
	invalid := &Invalid{}
	if text, ok := current.(string); current == nil || ok && websession.Trim(text) == "" {
		invalid.Errors = append(invalid.Errors, websession.FieldError{Field: "current_password", Message: "The current password field is required."})
	}
	invalid.Errors = append(invalid.Errors, fieldMessages("new_password", c.NewPassword("new_password", password, confirmation)).Errors...)
	if len(invalid.Errors) > 0 {
		return "", invalid
	}
	if message, err := c.CheckPassword(current, "Current password is incorrect."); err != nil || message != "" {
		return message, err
	}
	return "", c.ChangePassword(password.(string), "")
}
