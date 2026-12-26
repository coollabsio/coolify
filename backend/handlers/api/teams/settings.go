package teams

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"app/internal/access"
	"app/internal/api"
	"app/internal/cryptreader"
)

// SQL identifiers come only from the fixed lists below. In particular, a
// newly added credential cannot be selected by an ordinary read token.
const (
	mailPublic  = "smtp_enabled smtp_port smtp_encryption smtp_timeout smtp_ehlo_domain resend_enabled"
	mailPrivate = "smtp_from_address smtp_from_name smtp_host smtp_username smtp_password resend_api_key resend_from_address resend_from_name"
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
	"email":    channel("email", mailPublic+" smtp_server_name use_instance_email_settings deployment_commit_details_email_notifications", mailPrivate+" smtp_recipients smtp_servers"),
	"discord":  channel("discord", "discord_ping_enabled discord_ping_text", "discord_webhook_url"),
	"slack":    channel("slack", "", "slack_webhook_url"),
	"telegram": channel("telegram", "", "telegram_token telegram_chat_id"),
	"pushover": channel("pushover", "", "pushover_user_key pushover_api_token"),
	"ntfy":     channel("ntfy", "ntfy_auth_method ntfy_priority_success_events ntfy_priority_info_events ntfy_priority_warning_events ntfy_priority_error_events", "ntfy_url ntfy_topic ntfy_token ntfy_username ntfy_password"),
	"gotify":   channel("gotify", "", "gotify_url gotify_token"),
	"webhook":  channel("webhook", "", "webhook_url webhook_authorization_header"),
}

var instanceEmail = settings{table: "instance_settings", public: strings.Fields(mailPublic), encrypted: strings.Fields(mailPrivate + " notification_from_address notification_from_name")}

// ShowChannel is GET /api/v1/notifications/<channel>.
func ShowChannel(channel string) api.Handler {
	s := channels[channel]
	return func(c *api.Context) {
		data, err := s.read(c.R.Context(), c.DB, c.P.TeamID, c.P.Admin && c.P.Sensitive)
		if errors.Is(err, sql.ErrNoRows) && c.Effects != nil && c.Effects.Writer != nil {
			data, err = s.create(c.R.Context(), c.Effects.Writer, c.P)
		}
		replySettings(c, data, err)
	}
}

// ShowInstanceEmail is GET /api/v1/settings/email.
func ShowInstanceEmail(c *api.Context) {
	if c.P.TeamID != 0 {
		respond(c, 403, map[string]string{"message": "Instance email settings require a root-team API token."})
		return
	}
	if !c.P.Admin {
		c.Effects.AuditPolicyDenied(c.R, c.DB, c.Cloud, &c.P)
		respond(c, 403, map[string]string{"message": "You are not authorized to perform this action.", "error": "Unauthorized"})
		return
	}
	data, err := instanceEmail.read(c.R.Context(), c.DB, c.P.TeamID, c.P.Admin && c.P.Sensitive)
	replySettings(c, data, err)
}

func replySettings(c *api.Context, data map[string]json.RawMessage, err error) {
	if err != nil {
		respond(c, 503, map[string]string{"message": "Service unavailable."})
		return
	}
	respond(c, 200, data)
}

func respond(c *api.Context, code int, data any) {
	c.W.Header().Set("Content-Type", "application/json")
	c.W.Header().Set("Cache-Control", "no-cache, private")
	c.W.WriteHeader(code)
	json.NewEncoder(c.W).Encode(data)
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

// read gives the settings as the GET route does. The caller checks the access.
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
