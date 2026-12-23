// Package apicredentials reads team-owned credential metadata.
package apicredentials

import (
	"database/sql"
	"encoding/json"
	"net/http"

	"app/internal/access"
	"app/internal/cryptreader"
	"go.laravel.com/crypt"
)

type Handler struct {
	DB      *sql.DB
	Effects *access.Effects
	Cloud   bool
}

func respond(w http.ResponseWriter, status int, result any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(result)
}

func failure(w http.ResponseWriter) {
	respond(w, 500, map[string]string{"message": "Server Error"})
}

func missing(w http.ResponseWriter, kind string) {
	respond(w, 404, map[string]string{"message": kind + " not found."})
}

func (h Handler) deny(w http.ResponseWriter, r *http.Request, p access.Principal) {
	h.Effects.AuditPolicyDenied(r, h.DB, h.Cloud, &p)
	respond(w, 403, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"})
}

func result(w http.ResponseWriter, uuid, kind string, items []json.RawMessage) {
	if uuid == "" {
		respond(w, 200, items)
	} else if len(items) == 0 {
		missing(w, kind)
	} else {
		respond(w, 200, items[0])
	}
}

// Neither the integration token nor arbitrary provider metadata may appear in responses.
func (h Handler) Tokens(w http.ResponseWriter, r *http.Request, p access.Principal) {
	uuid := r.PathValue("uuid")
	if !p.Admin {
		if uuid != "" {
			var found bool
			if err := h.DB.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM integration_tokens WHERE team_id=$1 AND uuid=$2)`, p.TeamID, uuid).Scan(&found); err != nil {
				failure(w)
				return
			}
			if !found {
				missing(w, "Integration token")
				return
			}
		}
		h.deny(w, r, p)
		return
	}
	rows, err := h.DB.QueryContext(r.Context(), `
        SELECT jsonb_build_object(
            'uuid', t.uuid, 'name', t.name, 'provider', t.provider, 'capabilities', coalesce(t.capabilities::jsonb,'[]'),
            'created_at', to_char(t.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
            'updated_at', to_char(t.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')
        ) || CASE WHEN t.provider IN ('cloudflare','hetzner','digitalocean') THEN jsonb_build_object(
            'automatic_dns',(t.metadata::jsonb->'automatic_dns') IS DISTINCT FROM 'false'::jsonb,
            'dns_zones_count',(SELECT count(*) FROM dns_provider_zones z WHERE z.integration_token_id=t.id),
            'zones_synced_at', t.metadata->'zones_synced_at'
        ) ELSE '{}'::jsonb END
          || CASE WHEN t.provider='cloudflare' THEN jsonb_build_object(
            'proxied_dns',(t.metadata::jsonb->'proxied_dns') IS NOT DISTINCT FROM 'true'::jsonb
        ) ELSE '{}'::jsonb END
        FROM integration_tokens t WHERE t.team_id=$1 AND ($2='' OR t.uuid=$2)
        ORDER BY t.created_at DESC,t.id`, p.TeamID, uuid)
	if err != nil {
		failure(w)
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var item []byte
		if err := rows.Scan(&item); err != nil {
			failure(w)
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		failure(w)
		return
	}
	result(w, uuid, "Integration token", items)
}

func (h Handler) Storages(w http.ResponseWriter, r *http.Request, p access.Principal) {
	uuid := r.PathValue("uuid")
	// Only the unscoped admin read:sensitive path loads encrypted credentials.
	include := p.ServerSensitive
	rows, err := h.DB.QueryContext(r.Context(), `
        SELECT jsonb_build_object(
            'uuid',s.uuid,'name',s.name,'description',s.description,'region',s.region,
            'bucket',s.bucket,'endpoint',s.endpoint,'team_id',s.team_id,
            'is_usable',s.is_usable,'unusable_email_sent',s.unusable_email_sent,
            'use_path_style_endpoint',s.use_path_style_endpoint,'type',s.type,
            'sftp_host_key',s.sftp_host_key,'skip_tls_verification',s.skip_tls_verification,
            'created_at',to_char(s.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
            'updated_at',to_char(s.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')
        ) || CASE WHEN s.type='sftp' THEN jsonb_build_object('private_key_uuid',k.uuid) ELSE '{}'::jsonb END,
        CASE WHEN $3 THEN s.key END, CASE WHEN $3 THEN s.secret END
        FROM s3_storages s LEFT JOIN private_keys k ON s.private_key_id=k.id AND s.team_id=k.team_id
        WHERE s.team_id=$1 AND ($2='' OR s.uuid=$2) ORDER BY s.name,s.id`, p.TeamID, uuid, include)
	if err != nil {
		failure(w)
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	var reader *crypt.Encrypter
	for rows.Next() {
		var item []byte
		var key, secret *string
		if err := rows.Scan(&item, &key, &secret); err != nil {
			failure(w)
			return
		}
		if include {
			if reader == nil {
				reader, err = cryptreader.New()
				if err != nil {
					failure(w)
					return
				}
			}
			item, err = withStorageCredentials(reader, item, key, secret)
			if err != nil {
				failure(w)
				return
			}
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		failure(w)
		return
	}
	result(w, uuid, "S3 storage", items)
}

func withStorageCredentials(reader *crypt.Encrypter, item []byte, key, secret *string) ([]byte, error) {
	var data map[string]json.RawMessage
	if err := json.Unmarshal(item, &data); err != nil {
		return nil, err
	}
	for name, value := range map[string]*string{"key": key, "secret": secret} {
		if value == nil {
			data[name] = json.RawMessage("null")
			continue
		}
		clear, err := cryptreader.String(reader, *value)
		if err != nil {
			return nil, err
		}
		data[name], err = json.Marshal(clear)
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(data)
}
