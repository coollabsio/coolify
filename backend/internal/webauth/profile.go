package webauth

import "app/internal/websession"

// PasskeysAvailable tells whether the instance has passkeys, and whether this address can have them.
func (c *Context) PasskeysAvailable() (enabled, available bool, err error) {
	settings, err := c.Settings()
	if err != nil || !settings.Passkeys {
		return false, false, err
	}
	party, err := c.relyingParty()
	return true, party != nil, err
}

// ClearLimit is RateLimiter::clear().
func (c *Context) ClearLimit(key string) error { return c.App.forget(c, key, key+":timer") }

// SignOut ends the session of an account that is deleted now. The browser gets a new session.
func (c *Context) SignOut() error {
	if err := c.logout(); err != nil {
		return err
	}
	c.Session.Put("_token", websession.Random(40))
	return nil
}

// RefreshUser reads the row of the user again after the action changed it. The memberships stay.
func (c *Context) RefreshUser() error {
	fresh, err := loadUser(c, c.App.DB, "id=$1", c.User.ID)
	if err != nil || fresh == nil {
		return err
	}
	fresh.TeamsTemp = c.User.TeamsTemp
	c.User = fresh
	return nil
}
