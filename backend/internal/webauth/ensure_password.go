package webauth

import (
	"fmt"
	"strconv"
)

// EnsurePassword is ensurePasswordConfirmation(): the password of a dangerous action. It accepts every password when the
// instance or the account needs no confirmation.
func (c *Context) EnsurePassword(password string) error {
	settings, err := c.Settings()
	if err != nil || settings.DisableTwoStepConfirmation {
		return err
	}
	return c.EnsurePasswordAlways(password)
}

// EnsurePasswordAlways is ensurePasswordConfirmation(honorTwoStepSetting: false).
func (c *Context) EnsurePasswordAlways(password string) error {
	required, err := c.RequiresPassword()
	if err != nil || !required || c.RecentlyConfirmed() {
		return err
	}
	key := "current-password:" + strconv.FormatInt(c.User.ID, 10)
	allowed, left, wait, err := c.attempt(key, 5)
	switch {
	case err != nil:
		return err
	case allowed && c.User.check(password):
		return c.App.forget(c, key, key+":timer")
	case left == 0:
		return Fail("password", fmt.Sprintf("Too many attempts. Try again in %d seconds.", wait))
	}
	return Fail("password", "The provided password is incorrect.")
}
