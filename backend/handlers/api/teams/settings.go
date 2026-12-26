// Package teams reads notification settings without contacting providers.
package teams

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"app/internal/access"
	"app/internal/cryptreader"
)

// SQL identifiers come only from the fixed lists below. In particular, a
// newly added credential cannot be selected by an ordinary read token.
const (
	mailPublic    = "smtp_enabled smtp_port smtp_encryption smtp_timeout smtp_ehlo_domain resend_enabled"
	mailPrivate   = "smtp_from_address smtp_from_name smtp_host smtp_username smtp_password resend_api_key resend_from_address resend_from_name"
	instanceEmail = "/api/v1/settings/email"
)

var eventColumns = strings.Fields(`
	deployment_success deployment_failure status_change restart_limit_reached
	backup_success backup_failure scheduled_task_success scheduled_task_failure
	docker_cleanup_success docker_cleanup_failure server_disk_usage server_reachable
	server_unreachable server_patch server_auto_update traefik_outdated image_vulnerabilities`)

type settings struct {
	table             string
	public, encrypted []string
}

func channel(name, public, encrypted string) settings {
	s := settings{table: name + "_notification_settings", public: []string{"id", "team_id"}, encrypted: strings.Fields(encrypted)}
	if name != "ntfy" {
		s.public = append(s.public, "failure_count")
	}
	if name != "email" {
		s.public = append(s.public, name+"_enabled")
	}
	s.public = append(s.public, strings.Fields(public)...)
	for _, event := range eventColumns {
		s.public = append(s.public, event+"_"+name+"_notifications")
		if name == "telegram" {
			s.encrypted = append(s.encrypted, "telegram_notifications_"+event+"_thread_id")
		}
	}
	return s
}

var channels = map[string]settings{
	"/api/v1/notifications/email":    channel("email", mailPublic+" smtp_server_name use_instance_email_settings deployment_commit_details_email_notifications", mailPrivate+" smtp_recipients smtp_servers"),
	"/api/v1/notifications/discord":  channel("discord", "discord_ping_enabled discord_ping_text", "discord_webhook_url"),
	"/api/v1/notifications/slack":    channel("slack", "", "slack_webhook_url"),
	"/api/v1/notifications/telegram": channel("telegram", "", "telegram_token telegram_chat_id"),
	"/api/v1/notifications/pushover": channel("pushover", "", "pushover_user_key pushover_api_token"),
	"/api/v1/notifications/ntfy":     channel("ntfy", "ntfy_auth_method ntfy_priority_success_events ntfy_priority_info_events ntfy_priority_warning_events ntfy_priority_error_events", "ntfy_url ntfy_topic ntfy_token ntfy_username ntfy_password"),
	"/api/v1/notifications/gotify":   channel("gotify", "", "gotify_url gotify_token"),
	"/api/v1/notifications/webhook":  channel("webhook", "", "webhook_url webhook_authorization_header"),
	instanceEmail:                    {table: "instance_settings", public: strings.Fields(mailPublic), encrypted: strings.Fields(mailPrivate + " notification_from_address notification_from_name")},
}

func Notifications(w http.ResponseWriter, r *http.Request, db *sql.DB, effects *access.Effects, cloud bool, p access.Principal) {
	s, ok := channels[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	reply := func(code int, data any) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(data)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	if r.URL.Path == instanceEmail {
		if p.TeamID != 0 {
			reply(403, map[string]string{"message": "Instance email settings require a root-team API token."})
			return
		}
		if !p.Admin {
			effects.AuditPolicyDenied(r, db, cloud, &p)
			reply(403, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"})
			return
		}
	}
	data, err := s.read(r.Context(), db, p.TeamID, p.Admin && p.Sensitive)
	if errors.Is(err, sql.ErrNoRows) && r.URL.Path != instanceEmail && effects != nil && effects.Writer != nil {
		data, err = s.create(r.Context(), effects.Writer, p)
	}
	if err != nil {
		reply(503, map[string]string{"message": "Service unavailable."})
		return
	}
	reply(200, data)
}

// create stores the defaults of a team without a settings row. Like PHP, the first response then holds
// only the new row's id and team. A concurrent request can win, and then its row has every field.
func (s settings) create(ctx context.Context, db *sql.DB, p access.Principal) (map[string]json.RawMessage, error) {
	var id int64
	err := db.QueryRowContext(ctx, "INSERT INTO "+s.table+" (team_id) VALUES ($1) ON CONFLICT (team_id) DO NOTHING RETURNING id", p.TeamID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return s.read(ctx, db, p.TeamID, p.Admin && p.Sensitive)
	}
	if err != nil {
		return nil, err
	}
	number := func(n int64) json.RawMessage { return json.RawMessage(strconv.FormatInt(n, 10)) }
	return map[string]json.RawMessage{"id": number(id), "team_id": number(p.TeamID)}, nil
}

// querier is a database or a transaction.
type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// readSettings gives the settings as the GET route of the path does, for example
// "/api/v1/notifications/email". The caller checks the access.
func readSettings(ctx context.Context, db querier, path string, team int64, sensitive bool) (map[string]json.RawMessage, error) {
	s, ok := channels[path]
	if !ok {
		return nil, errors.New("unknown notification settings")
	}
	return s.read(ctx, db, team, sensitive)
}

func (s settings) read(ctx context.Context, db querier, team int64, sensitive bool) (map[string]json.RawMessage, error) {
	fields := strings.Join(s.public, ",")
	if sensitive {
		fields += "," + strings.Join(s.encrypted, ",")
	}
	key := "team_id"
	if s.table == "instance_settings" {
		key = "id"
	}
	var row []byte
	err := db.QueryRowContext(ctx, "SELECT row_to_json(s) FROM (SELECT "+fields+" FROM "+s.table+" WHERE "+key+"=$1) s", team).Scan(&row)
	if err != nil {
		return nil, err
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(row, &data); err != nil {
		return nil, err
	}
	if sensitive {
		if err := s.decrypt(data); err != nil {
			return nil, err
		}
	}
	return data, nil
}

func (s settings) decrypt(data map[string]json.RawMessage) error {
	reader, err := cryptreader.New()
	if err != nil {
		return err
	}
	for _, field := range s.encrypted {
		value := data[field]
		if string(value) == "null" {
			continue
		}
		var payload string
		if err := json.Unmarshal(value, &payload); err != nil {
			return err
		}
		plain, err := cryptreader.String(reader, payload)
		if err != nil {
			return err
		}
		if field == "smtp_servers" {
			// HasSmtpServers stores the list as an encrypted:array cast.
			if !json.Valid([]byte(plain)) {
				return errors.New("invalid saved mail settings")
			}
			data[field] = json.RawMessage(plain)
		} else {
			data[field], err = json.Marshal(plain)
			if err != nil {
				return err
			}
		}
	}
	return nil
}
