package credentials

import (
	"app/internal/api"
	"app/internal/apipage"
	"app/internal/apiview"
	"app/internal/sqltext"
)

// Explicit projections keep new database columns private by default. A system-wide
// source only exposes credentials to its owning team. GitLab's app_secret
// stays hidden even on sensitive reads.
const timestamps = `to_char(a.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS created_at,
 to_char(a.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS updated_at`

const gitFields = `a.id,a.uuid,a.name,a.organization,a.api_url,a.html_url,a.custom_user,a.custom_port,
 a.client_id,a.is_system_wide,a.is_public,a.private_key_id,a.team_id,` + timestamps

const gitFilter = ` WHERE a.team_id=$1 OR a.is_system_wide`

const github = `SELECT row_to_json(v), CASE WHEN $2 AND a.team_id=$1 THEN
 json_build_object('client_secret',a.client_secret,'webhook_secret',a.webhook_secret) END
 FROM github_apps a CROSS JOIN LATERAL (SELECT ` + gitFields + `,
 a.app_id,a.installation_id,a.installation_account,a.contents,a.metadata,a.pull_requests,
 a.deployments,a.administration,a.organization_self_hosted_runners,a.actions,a.webhook_events,
 a.runner_group_id,'github'::text AS type) v` + gitFilter

const gitlab = `SELECT row_to_json(v), CASE WHEN $2 AND a.team_id=$1 THEN
 json_build_object('client_secret',a.client_secret,'webhook_token',a.webhook_token,
 'access_token',a.access_token,'refresh_token',a.refresh_token,'clone_access_token',a.clone_access_token,'clone_refresh_token',a.clone_refresh_token) END
 FROM gitlab_apps a CROSS JOIN LATERAL (SELECT ` + gitFields + `,
 a.app_id,a.oauth_id,a.expires_at,a.clone_expires_at,a.redirect_uri,a.group_name,a.public_key,a.deploy_key_id) v` + gitFilter

// GiteaApp::isConnected needs the decrypted values even on an ordinary read.
// Keep them separate from the public projection and explicitly gate disclosure.
const gitea = `SELECT row_to_json(v), CASE WHEN $2 AND a.team_id=$1 THEN
 json_build_object('client_secret',a.client_secret,'webhook_secret',a.webhook_secret,
 'access_token',a.access_token,'refresh_token',a.refresh_token)
 ELSE json_build_object('access_token',a.access_token,'refresh_token',a.refresh_token) END,
 ($2 AND a.team_id=$1)
 FROM gitea_apps a CROSS JOIN LATERAL (SELECT ` + gitFields + `,
 a.expires_at,a.redirect_uri) v` + gitFilter

func ListGithub(c *api.Context) { listSources(c, github, false) }
func ListGitlab(c *api.Context) { listSources(c, gitlab, false) }
func ListGitea(c *api.Context)  { listSources(c, gitea, true) }

func listSources(c *api.Context, query sqltext.SQL, isGitea bool) {
	reveal := c.P.Admin && c.P.Sensitive
	rows, err := c.DB.QueryContext(c.R.Context(), query, c.P.TeamID, reveal)
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	defer rows.Close()
	read := apiview.EncryptedRecords
	if isGitea {
		read = apiview.GiteaRecords
	}
	items, err := read(rows, reveal)
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	apipage.Write(c.W, 200, items)
}
