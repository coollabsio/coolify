package cloudproviders

import (
	"encoding/json"

	"app/internal/api"
	"app/internal/apiview"
)

// Explicit projections keep new database columns private by default.
const timestamps = `to_char(a.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS created_at,
 to_char(a.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS updated_at`

const tokens = `SELECT row_to_json(v), CASE WHEN $2 THEN json_build_object('token',a.token) END
 FROM cloud_provider_tokens a CROSS JOIN LATERAL (SELECT a.uuid,a.name,a.team_id,a.provider,a.description,
 (SELECT count(*) FROM servers s WHERE s.cloud_provider_token_id=a.id AND s.deleted_at IS NULL
 AND s.team_id=a.team_id) AS servers_count,` + timestamps + `) v
 WHERE a.team_id=$1`

const scripts = `SELECT row_to_json(v), CASE WHEN $2 THEN json_build_object('script',a.script) END
 FROM cloud_init_scripts a CROSS JOIN LATERAL (SELECT a.uuid,a.name,` + timestamps + `) v
 WHERE a.team_id=$1`

func ListTokens(c *api.Context) {
	if !c.P.Admin {
		reply(c, 403, map[string]string{"message": "This action is unauthorized."})
		return
	}
	list(c, tokens)
}

func ShowToken(c *api.Context) { show(c, tokens, "Cloud provider token not found.") }

func ListScripts(c *api.Context) {
	if !c.P.Admin {
		denied(c)
		return
	}
	list(c, scripts+" ORDER BY a.created_at DESC")
}

func ShowScript(c *api.Context) { show(c, scripts, "Cloud-init script not found.") }

func reply(c *api.Context, status int, body any) {
	c.W.Header().Set("Content-Type", "application/json")
	c.W.Header().Set("Cache-Control", "no-cache, private")
	c.W.WriteHeader(status)
	json.NewEncoder(c.W).Encode(body)
}

func failed(c *api.Context) { reply(c, 500, map[string]string{"message": "Server Error"}) }

func denied(c *api.Context) {
	c.Effects.AuditPolicyDenied(c.R, c.DB, c.Cloud, &c.P)
	reply(c, 403, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"})
}

func list(c *api.Context, query string) {
	reveal := c.P.Admin && c.P.Sensitive
	rows, err := c.DB.QueryContext(c.R.Context(), query, c.P.TeamID, reveal)
	if err != nil {
		failed(c)
		return
	}
	defer rows.Close()
	items, err := apiview.EncryptedRecords(rows, reveal)
	if err != nil {
		failed(c)
		return
	}
	reply(c, 200, items)
}

func show(c *api.Context, query, missing string) {
	reveal := c.P.Admin && c.P.Sensitive
	rows, err := c.DB.QueryContext(c.R.Context(), query+" AND a.uuid=$3", c.P.TeamID, reveal, c.R.PathValue("uuid"))
	if err != nil {
		failed(c)
		return
	}
	defer rows.Close()
	// Detail controllers look up the team-owned UUID before policy checks.
	if !c.P.Admin && rows.Next() {
		rows.Close()
		denied(c)
		return
	}
	items, err := apiview.EncryptedRecords(rows, reveal)
	if err != nil {
		failed(c)
	} else if len(items) == 0 {
		reply(c, 404, map[string]string{"message": missing})
	} else {
		reply(c, 200, items[0])
	}
}
