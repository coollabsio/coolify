// Package cloudproviders reads local Git sources and cloud configuration.
package cloudproviders

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"app/internal/access"
	"app/internal/cryptreader"
	"go.laravel.com/crypt"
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
 'access_token',a.access_token,'refresh_token',a.refresh_token) END
 FROM gitlab_apps a CROSS JOIN LATERAL (SELECT ` + gitFields + `,
 a.app_id,a.oauth_id,a.expires_at,a.redirect_uri,a.group_name,a.public_key,a.deploy_key_id) v` + gitFilter

// GiteaApp::isConnected needs the decrypted values even on an ordinary read.
// Keep them separate from the public projection and explicitly gate disclosure.
const gitea = `SELECT row_to_json(v), CASE WHEN $2 AND a.team_id=$1 THEN
 json_build_object('client_secret',a.client_secret,'webhook_secret',a.webhook_secret,
 'access_token',a.access_token,'refresh_token',a.refresh_token)
 ELSE json_build_object('access_token',a.access_token,'refresh_token',a.refresh_token) END,
 ($2 AND a.team_id=$1)
 FROM gitea_apps a CROSS JOIN LATERAL (SELECT ` + gitFields + `,
 a.expires_at,a.redirect_uri) v` + gitFilter

const tokens = `SELECT row_to_json(v), CASE WHEN $2 THEN json_build_object('token',a.token) END
 FROM cloud_provider_tokens a CROSS JOIN LATERAL (SELECT a.uuid,a.name,a.team_id,a.provider,a.description,
 (SELECT count(*) FROM servers s WHERE s.cloud_provider_token_id=a.id AND s.deleted_at IS NULL
 AND s.team_id=a.team_id) AS servers_count,` + timestamps + `) v
 WHERE a.team_id=$1`

const scripts = `SELECT row_to_json(v), CASE WHEN $2 THEN json_build_object('script',a.script) END
 FROM cloud_init_scripts a CROSS JOIN LATERAL (SELECT a.uuid,a.name,` + timestamps + `) v
 WHERE a.team_id=$1`

type record map[string]json.RawMessage

func Serve(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal, effects *access.Effects, cloud bool) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	reply := func(status int, body any) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(body)
	}
	failed := func() { reply(500, map[string]string{"message": "Server Error"}) }
	denied := func() {
		effects.AuditPolicyDenied(r, db, cloud, &p)
		reply(403, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"})
	}
	section, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/v1/"), "/")
	uuid := r.PathValue("uuid")
	var query, missing string
	switch section {
	case "github-apps":
		query = github
	case "gitlab-apps":
		query = gitlab
	case "gitea-apps":
		query = gitea
	case "cloud-tokens":
		query, missing = tokens, "Cloud provider token not found."
		if !p.Admin && uuid == "" {
			reply(403, map[string]string{"message": "This action is unauthorized."})
			return
		}
	case "cloud-init-scripts":
		query, missing = scripts, "Cloud-init script not found."
		if uuid == "" {
			if !p.Admin {
				denied()
				return
			}
			query += " ORDER BY a.created_at DESC"
		}
	default:
		http.NotFound(w, r)
		return
	}

	args := []any{p.TeamID, p.Admin && p.Sensitive}
	if uuid != "" {
		query += " AND a.uuid=$3"
		args = append(args, uuid)
	}
	rows, err := db.QueryContext(r.Context(), query, args...)
	if err != nil {
		failed()
		return
	}
	defer rows.Close()
	items := []record{}
	var reader *crypt.Encrypter
	for rows.Next() {
		// Detail controllers look up the team-owned UUID before policy checks.
		if uuid != "" && !p.Admin {
			rows.Close()
			denied()
			return
		}
		var fields, encrypted []byte
		var item record
		reveal := p.Admin && p.Sensitive
		columns := []any{&fields, &encrypted}
		if section == "gitea-apps" {
			columns = append(columns, &reveal)
		}
		if rows.Scan(columns...) != nil || json.Unmarshal(fields, &item) != nil {
			failed()
			return
		}
		if encrypted != nil {
			if reader == nil {
				reader, err = cryptreader.New()
			}
			if err != nil || addSensitive(reader, item, encrypted, section == "gitea-apps", reveal) != nil {
				failed()
				return
			}
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		failed()
	} else if uuid == "" {
		reply(200, items)
	} else if len(items) == 0 {
		reply(404, map[string]string{"message": missing})
	} else {
		reply(200, items[0])
	}
}

func addSensitive(reader *crypt.Encrypter, item record, encrypted []byte, giteaSource, reveal bool) error {
	var values map[string]*string
	if err := json.Unmarshal(encrypted, &values); err != nil {
		return err
	}
	for key, value := range values {
		if value != nil {
			text, err := reader.DecryptString(*value)
			if err == nil {
				*value = text
			} else if key != "webhook_token" || !errors.Is(err, crypt.ErrInvalidPayload) {
				// Only GitLab webhook tokens support legacy plaintext. A wrong
				// key or failed authentication must never expose ciphertext.
				return err
			}
		}
		if reveal {
			encoded, err := json.Marshal(value)
			if err != nil {
				return err
			}
			item[key] = encoded
		}
	}
	if giteaSource {
		present := func(v *string) bool { return v != nil && *v != "" && *v != "0" }
		connected := present(values["access_token"]) && present(values["refresh_token"])
		item["is_connected"], _ = json.Marshal(connected)
	}
	return nil
}
