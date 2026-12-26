package application

import "app/internal/apiwrite"

func AuthorizeTeamCredentials(c *apiwrite.Call) error {
	return c.AuthorizeTeam("write", "You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages.")
}

// UseTeamCredentials is Gate::authorize('useTeamCredentials').
func UseTeamCredentials(c *apiwrite.Call) error { return AuthorizeTeamCredentials(c) }

// UseDeployKey is PrivateKeyPolicy::useAsDeployKey() for a key of the current team.
func UseDeployKey(c *apiwrite.Call, key int64) error {
	ofCoolify, err := c.Exists("servers WHERE private_key_id=$1 AND deleted_at IS NULL AND (id=0 OR ip='host.docker.internal')", key)
	if err != nil {
		return err
	}
	if ofCoolify || key == 0 {
		return c.AuthorizeAdmin("Only an admin can use the private key of the server that runs Coolify as a deploy key.")
	}
	return nil
}
