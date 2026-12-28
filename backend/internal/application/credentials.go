package application

import (
	"app/internal/apiwrite"
	"app/models"
)

// UseTeamCredentials is Gate::authorize('useTeamCredentials').
func UseTeamCredentials(c *apiwrite.Call) error {
	return c.AuthorizeTeam("write", "You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages.")
}

// UseDeployKey is PrivateKeyPolicy::useAsDeployKey() for a key of the current team.
func UseDeployKey(c *apiwrite.Call, key int64) error {
	ofCoolify, err := models.Exists[models.Server](c.Ctx, "private_key_id=$1 AND (id=0 OR ip='host.docker.internal')", key)
	if err != nil {
		return err
	}
	if ofCoolify || key == 0 {
		return c.AuthorizeAdmin("Only an admin can use the private key of the server that runs Coolify as a deploy key.")
	}
	return nil
}
