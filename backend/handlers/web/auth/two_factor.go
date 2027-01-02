package auth

import (
	"net/http"
	"net/url"
	"strings"

	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

const twoFactorBag = "confirmTwoFactorAuthentication"

func EnableTwoFactor(c *webauth.Context) (*webauth.Response, error) {
	if err := c.EnableTwoFactor(c.Input.Bool("force")); err != nil {
		return nil, err
	}
	if !c.User.TwoFactor {
		c.Session.Forget("two_factor_confirming_at")
	}
	return fortified(c, http.StatusOK, "two-factor-authentication-enabled"), nil
}

func DisableTwoFactor(c *webauth.Context) (*webauth.Response, error) {
	if err := c.DisableTwoFactor(); err != nil {
		return nil, err
	}
	return fortified(c, http.StatusOK, "two-factor-authentication-disabled"), nil
}

func StoreRecoveryCodes(c *webauth.Context) (*webauth.Response, error) {
	if err := c.NewRecoveryCodes(); err != nil {
		return nil, err
	}
	return fortified(c, http.StatusOK, "recovery-codes-generated"), nil
}

func RecoveryCodes(c *webauth.Context) (*webauth.Response, error) {
	codes, err := c.RecoveryCodes()
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, codes)
}

func ConfirmTwoFactor(c *webauth.Context) (*webauth.Response, error) {
	code, valid := c.Input.String("code"), false
	if c.User.HasSecret() && code != "" {
		var err error
		if valid, err = c.UseCode(c.User, code); err != nil {
			return nil, err
		}
	}
	if !valid {
		c.Input["_error_bag"] = twoFactorBag
		return nil, webauth.Fail("code", codeRefused)
	}
	if _, err := c.App.DB.ExecContext(c, `UPDATE users SET two_factor_confirmed_at=$2,updated_at=$2 WHERE id=$1`, c.User.ID, c.App.Timestamp()); err != nil {
		return nil, err
	}
	c.AuditLogin("auth.user.two_factor_confirmed", "info", c.User)
	return fortified(c, http.StatusOK, "two-factor-authentication-confirmed"), nil
}

func QRCode(c *webauth.Context) (*webauth.Response, error) {
	setup, err := c.TwoFactorSetup()
	if err != nil {
		return nil, err
	}
	if setup == nil {
		return c.JSON(http.StatusOK, []string{})
	}
	return c.JSON(http.StatusOK, inertia.P("svg", setup.SVG, "url", setup.URL))
}

func SecretKey(c *webauth.Context) (*webauth.Response, error) {
	setup, err := c.TwoFactorSetup()
	if err != nil {
		return nil, err
	}
	if setup == nil {
		return nil, &webauth.Abort{Status: http.StatusNotFound, Message: "Two factor authentication has not been enabled."}
	}
	return c.JSON(http.StatusOK, inertia.P("secretKey", setup.Secret))
}

// RequiredTwoFactor is for a member of a team that requires 2FA: set it up, or open a team that does not require it.
func RequiredTwoFactor(c *webauth.Context) (*webauth.Response, error) {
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
		for _, team := range c.User.Teams() {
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

func LeaveForTeam(c *webauth.Context) (*webauth.Response, error) {
	team := c.User.TeamByID(phpvalue.ScanInt(c.Input.String("team_id")))
	if c.Input.String("team_id") == "" || team == nil || team.TwoFactorRequired {
		return c.Redirect(c.Path("two-factor.required")), nil
	}
	if err := c.OpenTeam(team); err != nil {
		return nil, err
	}
	return c.Redirect(c.Path("dashboard")), nil
}

// ChangeTwoFactor is the 2FA part of the profile page. It asks for the password, also when the instance turned off the
// two-step confirmation.
func ChangeTwoFactor(c *webauth.Context) (*webauth.Response, error) {
	change, found := map[string]struct {
		run    func() error
		status string
	}{
		"enable":         {func() error { return c.EnableTwoFactor(false) }, "two-factor-authentication-enabled"},
		"disable":        {c.DisableTwoFactor, "two-factor-authentication-disabled"},
		"recovery-codes": {c.NewRecoveryCodes, "recovery-codes-generated"},
	}[c.Params["change"]]
	if !found {
		return nil, webauth.NotFound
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
	if sender, err := url.Parse(c.R.Header.Get("Referer")); err == nil && strings.EqualFold(sender.Hostname(), webauth.Hostname(c.Host())) && sender.RawQuery != "" {
		page += "?" + sender.RawQuery
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", page))
}
