package teams

import (
	"strconv"

	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webimagescan"
)

// InstanceImageScanning is the settings page of the scans of the whole instance.
func InstanceImageScanning(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() {
		return c.Redirect(c.Path("dashboard")), nil
	}
	settings, err := webimagescan.Props(c, "instance", nil, false)
	if err != nil {
		return nil, err
	}
	return c.Render("Settings/ImageScanning", inertia.P("title", "Image Scanning | Coolify", "scanSettings", settings))
}

func ImageScanning(c *webauth.Context) (*webauth.Response, error) {
	layout, err := teamLayout(c, c.Team)
	if err != nil {
		return nil, err
	}
	settings, err := webimagescan.Props(c, "team", strconv.FormatInt(c.Team.ID, 10), false)
	if err != nil {
		return nil, err
	}
	return c.Render("Team/ImageScanning", inertia.P("title", "Team Image Scanning | Coolify", "teamLayout", layout, "scanSettings", settings))
}
