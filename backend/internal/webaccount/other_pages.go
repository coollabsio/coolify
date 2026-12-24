package webaccount

import (
	"strconv"

	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webimagescan"
)

// registerOther adds the pages for image scanning, and the subscription pages of a self-hosted instance, which has none.
func registerOther(app *webauth.App) {
	app.Handle("settings.image-scanning", func(c *webauth.Context) (*webauth.Response, error) {
		if !c.User.InstanceAdmin() {
			return c.Redirect(c.Path("dashboard")), nil
		}
		settings, err := webimagescan.Props(c, "instance", nil, false)
		if err != nil {
			return nil, err
		}
		return c.Render("Settings/ImageScanning", inertia.P("title", "Image Scanning | Coolify", "scanSettings", settings))
	})
	app.Handle("team.image-scanning", func(c *webauth.Context) (*webauth.Response, error) {
		layout, err := teamLayout(c, c.Team)
		if err != nil {
			return nil, err
		}
		settings, err := webimagescan.Props(c, "team", strconv.FormatInt(c.Team.ID, 10), false)
		if err != nil {
			return nil, err
		}
		return c.Render("Team/ImageScanning", inertia.P("title", "Team Image Scanning | Coolify", "teamLayout", layout, "scanSettings", settings))
	})
	for _, page := range []string{"subscription.show", "subscription.index"} {
		app.Handle(page, func(c *webauth.Context) (*webauth.Response, error) { return c.Redirect(c.Path("dashboard")), nil })
	}
}
