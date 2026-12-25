package main

import (
	"context"
	"net/http"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/instanceupdate"
	"app/internal/live"
	"app/internal/webauth"
)

// jobs are the parts that shared code for background work needs.
func jobs(c *webauth.Context) *live.Deps {
	service := c.Acting()
	queue, _ := service.Queue.(*handoff.Queue)
	return &live.Deps{DB: c.App.DB, Redis: c.App.Redis, CachePrefix: c.App.CachePrefix, Queue: queue, Remote: service.Remote, HTTP: service.HTTP,
		Write: service, Key: c.App.Crypt, Now: c.App.Now, Instance: live.Instance{Version: c.App.Version, Cloud: service.Cloud, Root: directories.root}}
}

// upgradeTarget is CheckCoolifyUpgrade::handle()['latestVersion']. It takes back the flag of a version that is not newer.
func upgradeTarget(c *webauth.Context) (string, error) {
	settings, err := c.Settings()
	if err != nil {
		return "", err
	}
	latest, err := (shell{directories}).latestVersion(c, settings)
	switch {
	case err != nil || c.App.Env == "local":
		return latest, err
	case settings.UpdateChannel == "custom":
		return settings.UpdateCustomTag, nil
	case !settings.NewVersionAvailable || compareVersions(latest, c.App.Version) > 0:
		return latest, nil
	}
	return latest, c.Write(func(u *apiwrite.Unit) error {
		row, err := u.Load("instance_settings", "id=0")
		if err != nil || row == nil {
			return err
		}
		if err := row.Set("new_version_available", false); err != nil {
			return err
		}
		return u.Save(row)
	})
}

func upgradeStatus(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() || c.Cloud() {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	target, err := upgradeTarget(c)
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
		if target, err = (shell{directories}).latestVersion(c, settings); err != nil {
			return nil, err
		}
	}
	return c.JSON(http.StatusOK, instanceupdate.Progress(c, jobs(c), target))
}

// upgradeLimit covers the database backup before the update.
const upgradeLimit = 2 * time.Hour

func startUpgrade(c *webauth.Context) (*webauth.Response, error) {
	if !c.User.InstanceAdmin() || c.Cloud() {
		return nil, &webauth.Abort{Status: http.StatusForbidden}
	}
	target, err := upgradeTarget(c)
	if err != nil {
		return nil, err
	}
	c.Audit("ui.instance.upgrade_started", "info", apiwrite.M("team_id", nil, "resource", "instance", "from_version", c.App.Version, "to_version", target))
	background, deps := context.WithoutCancel(c), jobs(c)
	webauth.Background("start the upgrade", func() {
		ctx, cancel := context.WithTimeout(background, upgradeLimit)
		defer cancel()
		instanceupdate.Start(ctx, deps)
	})
	return c.Empty(http.StatusNoContent), nil
}
