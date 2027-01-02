package webauth

import (
	"database/sql"

	"app/internal/config"
)

// Settings are the columns of instance_settings that every page needs.
type Settings struct {
	TrustedProxies             string
	InstanceName               string
	CustomTheme                string
	DisableTwoStepConfirmation bool
	SponsorshipPopup           bool
	ImageCDN                   string
	UpdateChannel              string
	PreviousChannel            string
	UpdateCustomTag            string
	NewVersionAvailable        bool
	FQDN                       string
	publicIPv4, publicIPv6     string
	Passkeys                   bool
	Registration               bool
	// PasswordRegistration is isPasswordRegistrationAllowed().
	PasswordRegistration bool
	// Mail tells that Coolify can send an email to a user.
	Mail bool
}

// Settings reads the instance settings once for each request.
func (c *Context) Settings() (*Settings, error) {
	if c.settings != nil {
		return c.settings, nil
	}
	s := &Settings{}
	var twoStep, sponsorship, newer sql.NullBool
	err := c.App.DB.QueryRowContext(c, `SELECT COALESCE(trusted_proxies,''),COALESCE(instance_name,''),COALESCE(custom_theme,''),
 disable_two_step_confirmation,is_sponsorship_popup_enabled,COALESCE(image_cdn_url,''),COALESCE(update_channel,'stable'),
 COALESCE(previous_update_channel,''),COALESCE(update_custom_tag,''),new_version_available,COALESCE(fqdn,''),COALESCE(is_passkey_enabled,false),
 COALESCE(is_registration_enabled,false),COALESCE(is_registration_enabled,false) AND NOT (COALESCE(disable_registration_when_oauth_enabled,false) AND
 EXISTS(SELECT 1 FROM oauth_settings WHERE enabled)),COALESCE(resend_enabled,false) OR COALESCE(smtp_enabled,false),
 COALESCE(public_ipv4,''),COALESCE(public_ipv6,'') FROM instance_settings WHERE id=0`).
		Scan(&s.TrustedProxies, &s.InstanceName, &s.CustomTheme, &twoStep, &sponsorship, &s.ImageCDN, &s.UpdateChannel,
			&s.PreviousChannel, &s.UpdateCustomTag, &newer, &s.FQDN, &s.Passkeys, &s.Registration, &s.PasswordRegistration, &s.Mail, &s.publicIPv4, &s.publicIPv6)
	if err != nil {
		return nil, err
	}
	s.DisableTwoStepConfirmation, s.SponsorshipPopup, s.NewVersionAvailable = twoStep.Bool, sponsorship.Bool, newer.Bool
	c.settings = s
	return s, nil
}

// ForgetSettings makes the next Settings read the row again. Call it after a change of the instance settings.
func (c *Context) ForgetSettings() { c.settings = nil }

// TitlePrefix is getTitleDisplayName().
func (s *Settings) TitlePrefix() string {
	if s.InstanceName == "" || s.InstanceName == "0" {
		return ""
	}
	return "[" + s.InstanceName + "]"
}

// BaseURL is base_url(): the domain of the instance, or its public address. notify.BaseURL is the same for a record.
func (s *Settings) BaseURL() string {
	port := ":" + config.Get().Port
	switch {
	case s.FQDN != "" && s.FQDN != "0":
		return s.FQDN
	case s.publicIPv4 != "":
		return "http://" + s.publicIPv4 + port
	case s.publicIPv6 != "":
		return "http://[" + s.publicIPv6 + "]" + port
	}
	return config.Get().App.URL
}
