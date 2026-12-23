package webauth

import "database/sql"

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
 COALESCE(previous_update_channel,''),COALESCE(update_custom_tag,''),new_version_available FROM instance_settings WHERE id=0`).
		Scan(&s.TrustedProxies, &s.InstanceName, &s.CustomTheme, &twoStep, &sponsorship, &s.ImageCDN, &s.UpdateChannel,
			&s.PreviousChannel, &s.UpdateCustomTag, &newer)
	if err != nil {
		return nil, err
	}
	s.DisableTwoStepConfirmation, s.SponsorshipPopup, s.NewVersionAvailable = twoStep.Bool, sponsorship.Bool, newer.Bool
	c.settings = s
	return s, nil
}

// TitlePrefix is getTitleDisplayName().
func (s *Settings) TitlePrefix() string {
	if s.InstanceName == "" || s.InstanceName == "0" {
		return ""
	}
	return "[" + s.InstanceName + "]"
}
