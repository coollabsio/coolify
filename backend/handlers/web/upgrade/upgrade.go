// Package upgrade has the status and the start of the upgrade of Coolify in the shell.
package upgrade

import (
	"context"
	"net/http"
	"time"

	"app/internal/apiwrite"
	"app/internal/instanceupdate"
	"app/internal/webauth"
	"app/internal/webshell"
)

func Status(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() || c.Cloud() {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	target, err := webshell.UpgradeTarget(c)
	if err != nil {
		return nil, err
	}
	if c.Team == nil || c.Team.ID != 0 {
		return c.JSON(http.StatusOK, apiwrite.M("status", "none"))
	}
	if target == "" {
		settings, err := c.Settings()
		if err != nil {
			return nil, err
		}
		if target, err = (webshell.Shell{Files: webshell.Directories}).LatestVersion(c, settings); err != nil {
			return nil, err
		}
	}
	return c.JSON(http.StatusOK, instanceupdate.Progress(c, webshell.Jobs(c), target))
}

// upgradeLimit covers the database backup before the update.
const upgradeLimit = 2 * time.Hour

func Start(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() || c.Cloud() {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	target, err := webshell.UpgradeTarget(c)
	if err != nil {
		return nil, err
	}
	c.Audit("ui.instance.upgrade_started", "info", apiwrite.M("team_id", nil, "resource", "instance", "from_version", c.App.Version, "to_version", target))
	background, deps := context.WithoutCancel(c), webshell.Jobs(c)
	instanceupdate.ClearError(c, deps)
	webauth.Background("start the upgrade", func() {
		ctx, cancel := context.WithTimeout(background, upgradeLimit)
		defer cancel()
		instanceupdate.Start(ctx, deps)
	})
	return c.Empty(http.StatusNoContent), nil
}
