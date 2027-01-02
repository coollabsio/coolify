package account

import (
	"app/internal/handoff"
	"app/internal/webauth"
	"app/internal/webshell"
)

// TestRealtime sends an event to the open tabs of the root team.
func TestRealtime(c *webauth.Context) (*webauth.Response, error) {
	if c.Team.ID != 0 {
		return c.Redirect("/"), nil
	}
	if err := webshell.Jobs(c).Queue.Push(c, handoff.Job{Class: `App\Events\TestEvent`, Args: handoff.Args{"teamId": c.Team.ID}}); err != nil {
		return nil, err
	}
	return c.Text("Look at your other tab."), nil
}

// UnknownPath answers a path without a page.
func UnknownPath(c *webauth.Context) (*webauth.Response, error) {
	if c.User == nil {
		return c.Redirect(c.Path("login")), nil
	}
	return c.Redirect("/"), nil
}
