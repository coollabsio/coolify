package webshell

import (
	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/models"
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
	case !settings.NewVersionAvailable || phpvalue.CompareVersions(latest, c.App.Version) > 0:
		return latest, nil
	}
	return latest, c.Write(func(u *apiwrite.Unit) error {
		row, err := models.Load[models.InstanceSettings](u.Ctx, "id=0")
		if err != nil || row == nil {
			return err
		}
		return models.Update(u.Ctx, row, apiwrite.M("new_version_available", false))
	})
}
