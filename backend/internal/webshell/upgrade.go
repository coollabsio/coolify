package webshell

import (
	"app/internal/apiwrite"
	"app/internal/webauth"
)

// UpgradeTarget is CheckCoolifyUpgrade::handle()['latestVersion']. It takes back the flag of a version that is not newer.
func UpgradeTarget(c *webauth.Context) (string, error) {
	settings, err := c.Settings()
	if err != nil {
		return "", err
	}
	latest, err := (Shell{Directories}).LatestVersion(c, settings)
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
