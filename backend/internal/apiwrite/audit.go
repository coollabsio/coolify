package apiwrite

import (
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/access"
)

// Fields that status checks change as a side effect (Auditable::AUDIT_IGNORED_FIELDS).
var auditIgnored = strings.Fields(`updated_at order status last_online_at restart_count last_restart_at last_restart_type
restart_limit_reached container_present started_at config_hash custom_healthcheck_found domain_dns_statuses
sentinel_updated_at sentinel_waiting_since unreachable_count high_disk_usage_notification_sent
log_drain_notification_sent validation_logs is_validating detected_traefik_version traefik_outdated_info
hetzner_server_status vultr_instance_status digitalocean_droplet_status`)

// AuditEvent::SENSITIVE_VALUE_FIELDS.
var auditSensitive = strings.Fields(`git_full_url install_command build_command start_command health_check_command
health_check_response_text custom_docker_run_options pre_deployment_command post_deployment_command
docker_compose_custom_start_command docker_compose_custom_build_command custom_nginx_configuration
postgres_conf mysql_conf mariadb_conf mongo_conf redis_conf keydb_conf internal_db_url external_db_url init_scripts
dockerfile docker_compose docker_compose_raw custom_labels last_saved_proxy_configuration environment_variables
environment_variables_preview validation_logs server_metadata logs configuration_snapshot configuration_diff content
file_storage_content`)

var (
	sensitiveName  = regexp.MustCompile(`(?i)password|secret|token|private_key|signature|credential|invitation_email|api_key|access_key|authorization|cookie|license_key`)
	identifierName = regexp.MustCompile(`(?i)_(id|uuid|name)\n?$`)
	urlCredentials = regexp.MustCompile(`\b([a-zA-Z][a-zA-Z0-9+.-]*://)[^/?#\s\v]+@`)
)

func sensitiveField(name string) bool {
	return slices.Contains(auditSensitive, name) || sensitiveName.MatchString(name)
}

// StripURLCredentials removes the user info of each URL in the text.
func StripURLCredentials(text string) string { return urlCredentials.ReplaceAllString(text, "$1") }

// Redact is AuditEvent::redact().
func Redact(value any) any {
	switch v := value.(type) {
	case string:
		return StripURLCredentials(v)
	case *string: // A nullable field of a model.
		if v == nil {
			return nil
		}
		return StripURLCredentials(*v)
	case []string:
		out := make([]any, len(v))
		for i := range v {
			out[i] = Redact(v[i])
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = Redact(v[i])
		}
		return out
	case *Map:
		out := M()
		for _, key := range v.Keys() {
			if slices.Contains(auditSensitive, key) || sensitiveName.MatchString(key) && !identifierName.MatchString(key) {
				out.Set(key, "[REDACTED]")
			} else {
				out.Set(key, Redact(v.Get(key)))
			}
		}
		return out
	}
	return value
}

func (m *Model) auditExcluded(field string) bool {
	return slices.Contains([]string{"id", "uuid", "created_at", "updated_at", "deleted_at", "order", "status"}, field) ||
		slices.Contains(m.Hidden, field) || slices.Contains(m.AuditExclude, field) ||
		strings.HasSuffix(field, "_id") || strings.HasSuffix(field, "_at") || sensitiveField(field) || isEncrypted(m.Casts[field])
}

// auditModel is Auditable::recordAuditMutation(). It writes nothing without a
// request user or a team.
func (u *Unit) auditModel(rec *Record, action string, changed []string) error {
	if !rec.Model.Audited || u.actor == nil {
		return nil
	}
	fields := []string{}
	for _, field := range changed {
		if !slices.Contains(auditIgnored, field) && !slices.Contains(rec.Model.AuditExclude, field) {
			fields = append(fields, field)
		}
	}
	if action == "updated" && len(fields) == 0 {
		return nil
	}
	team, found, err := u.team(rec)
	if err != nil || !found {
		return err
	}
	changes := M()
	if action != "created" || !rec.Model.SkipCreatedChanges {
		listed := fields
		if action != "updated" {
			listed = rec.raw.Keys()
		}
		// getOriginal() runs the accessors with the values before the change.
		stored := *rec
		stored.raw = rec.original
		for _, field := range listed {
			if rec.Model.auditExcluded(field) {
				continue
			}
			before, err := u.auditValue(&stored, field, rec.original.Get(field))
			if err != nil {
				return err
			}
			after, err := u.auditValue(rec, field, rec.raw.Get(field))
			if err != nil {
				return err
			}
			if list, ok := rec.lists[field]; ok {
				after = Redact(list)
			}
			if action == "created" {
				before = nil
			}
			if action == "deleted" {
				after = nil
			}
			changes.Set(field, M("old", before, "new", after))
		}
	}
	kind := strings.TrimSuffix(rec.Model.Type, " without events")
	name := rec.Raw("name")
	if name == nil {
		name = rec.Raw("key")
	}
	source := u.actor.P.ModelSource()
	if u.actor.session {
		source = "ui"
	}
	return u.recordAudit(source+"."+kind+"."+action, M("team_id", team, kind+"_uuid", rec.Raw("uuid"), kind+"_name", name, "changed_fields", fields), changes, "info")
}

// AuditUpdated writes the audit event of a change that another transaction saved.
func (u *Unit) AuditUpdated(before, after *Record) error {
	for _, field := range after.raw.Keys() {
		before.SetRaw(field, after.raw.Get(field))
	}
	return u.auditModel(before, "updated", before.Dirty())
}

func (u *Unit) auditValue(rec *Record, field string, raw any) (any, error) {
	key := rec.Model.Type + "." + field
	if fn := accessors[key]; fn != nil {
		value, err := fn(u, rec, raw)
		return Redact(value), err
	}
	if slices.Contains(rec.Model.Accessors, field) {
		return nil, &unported{"accessor " + key + " is not ported: use RegisterAccessor"}
	}
	value, err := rec.Model.read(u.Crypt, field, raw)
	return Redact(value), err
}

type unported struct{ text string }

func (e *unported) Error() string { return e.text }

// Audit is auditLog($event, $context): M("team_id", team, "tag_uuid", uuid, ...).
// It writes the database event. Like the other Go routes it does not write the
// optional storage/logs/audit.log file.
func (u *Unit) Audit(event string, context *Map, level ...string) error {
	return u.recordAudit(access.AuditEvent(u.Ctx, event), context, nil, append(level, "info")[0])
}

func (u *Unit) recordAudit(event string, context, changes *Map, level string) error {
	parts := strings.Split(event, ".")
	source, action := parts[0], parts[len(parts)-1]
	resource := ""
	if len(parts) > 1 {
		resource = parts[1]
	}
	if value := context.Get("resource"); value != nil {
		resource = String(value)
	}
	if value := context.Get("action"); value != nil {
		action = String(value)
	}
	if text, ok := context.Get("team_id").(string); ok && text != "" && strings.Trim(text, "0123456789") == "" {
		context.Set("team_id", Int(text))
	}
	name := Redact(contextValue(context, resource+"_name", "_name"))
	description, _ := Redact(context.Get("audit_description")).(string)
	if description == "" {
		title, named := name.(string)
		if !named {
			title = Headline(resource)
		}
		description = strings.TrimSpace(title + " " + Headline(action))
	}
	metadata := M()
	for _, key := range context.Keys() {
		if !slices.Contains([]string{"audit_changes", "actor_email", "actor_ip", "actor_user_agent"}, key) {
			metadata.Set(key, context.Get(key))
		}
	}
	meta, err := Encode(Redact(metadata))
	if err != nil {
		return err
	}
	var encrypted any
	if changes.Len() > 0 {
		raw, err := Encode(changes)
		if err != nil {
			return err
		}
		encrypted = u.Crypt.EncryptString(string(raw))
	}
	actorType := "system"
	if slices.Contains([]string{"mcp", "webhook", "system", "scheduler"}, source) {
		actorType = source
	} else if u.actor != nil && u.actor.session {
		actorType = "user"
	} else if u.actor != nil {
		actorType = "api_token"
	}
	team := context.Get("team_id")
	var user, token any
	tokenName := ""
	// A queue worker has the request that Laravel makes for the console.
	var ip, agent any = "127.0.0.1", "Symfony"
	if u.actor != nil && u.actor.session {
		user = u.actor.P.UserID
		if !context.Has("team_id") {
			if team, err = u.contextTeam(context); err == nil && team == nil {
				team = u.actor.team
			}
			if err != nil {
				return err
			}
		}
	} else if u.actor != nil {
		team, user, token, tokenName = u.actor.P.TeamID, u.actor.P.UserID, u.actor.P.TokenID, u.actor.P.TokenName
	} else if !context.Has("team_id") {
		if team, err = u.contextTeam(context); err != nil {
			return err
		}
	}
	if client := u.client(); client != nil {
		if agent = strings.ToValidUTF8(client.R.UserAgent(), "\ufffd"); agent == "" {
			agent = nil
		}
		if ip, err = u.clientIP(); err != nil {
			return err
		}
	}
	// Another program can send the request for the browser of the user.
	if value := context.Get("actor_ip"); value != nil {
		ip = value
	}
	if value := context.Get("actor_user_agent"); value != nil {
		agent = value
	}
	uuid := contextValue(context, resource+"_uuid", "_uuid")
	created := u.Now().Format(timeFormat)
	return u.auditWrite(func() error {
		_, err := u.Tx.ExecContext(u.Ctx, `INSERT INTO audit_events(team_id,event,source,action,level,actor_type,actor_id,actor_name,actor_email,
 actor_token_id,actor_token_name,resource_type,resource_uuid,resource_name,description,metadata,changes,ip_address,user_agent,created_at)
 SELECT $1::bigint,$2,$3,$4,$5,$6,COALESCE($18::bigint,u.id),COALESCE($19,u.name),COALESCE($20,u.email),t.id,COALESCE(NULLIF($21,''),t.name),$7,$8,$9,$10,$11::json,$12,$13,left($14,200),$15::timestamp
 FROM (SELECT 1) one LEFT JOIN users u ON u.id=$16::bigint LEFT JOIN personal_access_tokens t ON t.id=$17::bigint`,
			team, event, source, action, level, actorType, resource, bind(uuid), bind(name), description, string(meta), encrypted, ip, agent,
			created, user, token, context.Get("actor_id"), context.Get("actor_name"), context.Get("actor_email"), tokenName)
		return err
	})
}

func contextValue(context *Map, preferred, suffix string) any {
	if value := context.Get(preferred); !Blank(value) {
		return value
	}
	for _, key := range context.Keys() {
		if strings.HasSuffix(key, suffix) {
			return context.Get(key)
		}
	}
	return nil
}

func (u *Unit) clientIP() (any, error) {
	client := u.client()
	if client.ip == nil {
		var trusted string
		if err := u.Tx.QueryRowContext(u.Ctx, "SELECT COALESCE(trusted_proxies,'') FROM instance_settings WHERE id=0").Scan(&trusted); err != nil {
			return nil, err
		}
		address := ""
		if addr := access.ClientIP(client.R, trusted, u.Cloud); addr.IsValid() {
			address = addr.String()
		}
		client.ip = &address
	}
	if *client.ip == "" {
		return nil, nil
	}
	return *client.ip, nil
}

// actor is the user and token of the request.
type actor struct {
	R       *http.Request
	P       access.Principal
	ip      *string
	session bool  // A browser session has no token.
	team    int64 // The session team, for an audit event whose context has no team. P can be for another team.
}

func (u *Unit) clearSearchCache(rec *Record) error {
	team, found, err := u.team(rec)
	if err == nil && found {
		u.ClearSearchCache(team)
	}
	return err
}

// ClearSearchCache evicts the search index of the team after the commit.
func (u *Unit) ClearSearchCache(team int64) {
	u.cache["global_search_items_"+strconv.FormatInt(team, 10)] = true
}

// ForgetCache is Cache::forget($key) after the commit.
func (u *Unit) ForgetCache(key string) { u.cache[key] = true }
