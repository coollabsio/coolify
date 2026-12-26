package schema

import (
	"crypto/rand"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/composestore"
	"app/internal/handoff"
	"app/internal/identity"
	"app/internal/phpserialize"
	"app/internal/phpvalue"
	"app/internal/proxy"
)

// functions has the migrations that need more than SQL, by the "-- go" line in their files.
var functions = map[string]func(*run) error{
	"2023_07_27_182013_smtp_discord_schemaless_to_normal": func(r *run) error {
		if err := encryptColumns("teams", "smtp_password")(r); err != nil {
			return err
		}
		return encryptColumns("instance_settings", "smtp_password")(r)
	},
	"2024_09_16_111428_encrypt_existing_private_keys": func(r *run) error {
		return r.change("private_keys", "private_key", "", func(key row) changes {
			return changes{"private_key": r.encrypt(key.text("private_key"))}
		})
	},
	"2024_10_16_120026_move_redis_password_to_envs":                            moveRedisPasswords,
	"2024_10_30_074601_rename_token_permissions":                               renameTokenPermissions,
	"2024_12_05_212546_migrate_email_notification_settings_from_teams_table":   encryptColumns("email_notification_settings", "smtp_from_address", "smtp_from_name", "smtp_recipients", "smtp_host", "smtp_username"),
	"2024_12_05_212631_migrate_discord_notification_settings_from_teams_table": encryptColumns("discord_notification_settings", "discord_webhook_url"),
	"2024_12_05_212705_migrate_telegram_notification_settings_from_teams_table": encryptColumns("telegram_notification_settings", "telegram_token", "telegram_chat_id",
		"telegram_notifications_deployment_success_thread_id", "telegram_notifications_deployment_failure_thread_id",
		"telegram_notifications_backup_success_thread_id", "telegram_notifications_backup_failure_thread_id",
		"telegram_notifications_scheduled_task_success_thread_id", "telegram_notifications_scheduled_task_failure_thread_id",
		"telegram_notifications_status_change_thread_id"),
	"2024_12_10_122142_encrypt_instance_settings_email_columns":     encryptColumns("instance_settings", "smtp_from_address", "smtp_from_name", "smtp_recipients", "smtp_host", "smtp_username"),
	"2024_12_13_103007_encrypt_resend_api_key_in_instance_settings": encryptColumns("instance_settings", "resend_api_key"),
	"2025_01_30_125223_encrypt_local_file_volumes_fields": func(r *run) error {
		return r.encryptPlain("local_file_volumes", "fs_path", "mount_path", "content")
	},
	"2025_03_29_204400_revert_some_local_volume_encryption":                 decryptVolumePaths,
	"2025_12_15_143052_trim_s3_storage_credentials":                         trimS3Credentials,
	"2025_12_24_133707_add_predefined_server_variables_to_existing_servers": addServerVariables,
	"2026_03_29_000000_encrypt_existing_clickhouse_admin_passwords": func(r *run) error {
		return r.encryptPlain("standalone_clickhouses", "clickhouse_admin_password")
	},
	"2026_04_19_000000_backfill_and_encrypt_webhook_secrets":                            fillWebhookSecrets,
	"2026_08_28_000000_add_template_tracking_to_services":                               trackTemplates,
	"2026_09_15_105627_make_restart_limits_opt_in":                                      clearRestartLimits,
	"2026_09_25_210000_remove_legacy_traefik_dashboard_labels":                          removeDashboardLabels,
	"2026_09_30_120000_rekey_oauth_identity_issuers_to_provider_instance":               rekeyIdentities,
	"2026_10_09_092903_normalize_ipv6_server_ips":                                       normalizeIPv6,
	"2026_10_11_075120_add_traefik_certificate_resolver_to_server_settings_table":       findCertificateResolvers,
	"2026_10_19_083521_encrypt_plaintext_secrets":                                       encryptSecrets,
	"2026_10_25_100000_add_access_grants_to_team_members_and_tokens":                    addDeleteAbility,
	"2026_10_26_113753_add_is_production_value_copy_to_environment_variables":           markProductionCopies,
	"2026_10_27_160258_remove_highlight_log_drain_from_server_settings_table":           stopHighlightDrains,
	"2026_11_10_120000_move_log_drain_settings_to_type_and_config":                      moveLogDrains,
	"2026_11_15_140000_remove_duplicate_environment_variables":                          removeDuplicateVariables,
	"2026_11_15_150000_rewrite_websocket_schemes_of_domains":                            rewriteWebsocketDomains,
	"2026_11_26_160000_import_service_endpoint_domains":                                 importEndpoints,
	"2026_12_01_210553_add_unique_team_key_index_to_shared_environment_variables_table": renameDuplicateTeamKeys,
	"2026_12_05_095534_rename_default_personal_team_names":                              renamePersonalTeams,
}

// encryptColumns encrypts all texts of the columns. The values that PHP reads as false become null.
func encryptColumns(table string, columns ...string) func(*run) error {
	return func(r *run) error {
		return r.change(table, strings.Join(columns, " "), "", func(item row) changes {
			c := changes{}
			for _, column := range columns {
				c[column] = nil
				if item.truthy(column) {
					c[column] = r.encrypt(item.text(column))
				}
			}
			return c
		})
	}
}

// encryptPlain encrypts the texts that the key of this installation cannot read.
func (r *run) encryptPlain(table string, columns ...string) error {
	return r.change(table, strings.Join(columns, " "), "", func(item row) changes {
		c := changes{}
		for _, column := range columns {
			if _, encrypted := r.decrypt(item.text(column)); item.truthy(column) && !encrypted {
				c[column] = r.encrypt(item.text(column))
			}
		}
		return c
	})
}

// moveRedisPasswords does what the releases of that time did. The PHP file of today fails here without a message for the
// user, because its model has columns that a later migration adds, and leaves the password in the old column.
func moveRedisPasswords(r *run) error {
	return r.each("standalone_redis", "redis_password", "deleted_at IS NULL", func(list []row) error {
		for _, database := range list {
			for _, variable := range [][2]string{{"REDIS_PASSWORD", database.text("redis_password")}, {"REDIS_USERNAME", "default"}} {
				uuid, err := apiwrite.NewPublicID()
				if err != nil {
					return err
				}
				err = r.exec(`INSERT INTO environment_variables (uuid, standalone_redis_id, key, value, version, created_at, updated_at)
					VALUES ($1, $2::bigint, $3, $4, '4.0.0-beta.361', `+now+`, `+now+`)`,
					uuid, database.text("id"), variable[0], r.encrypt(phpserialize.Text(variable[1]).Encode()))
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func renameTokenPermissions(r *run) error {
	return r.change("personal_access_tokens", "abilities", "", func(token row) changes {
		old, _ := php.DecodeJSON(token.text("abilities")).(*php.Array)
		has := func(name string) bool { return old != nil && slices.Contains(old.Values(), any(name)) }
		abilities := php.NewArray()
		if has("*") {
			abilities.Append("root")
		}
		if has("read-only") || has("view:sensitive") {
			abilities.Append("read")
		}
		if has("view:sensitive") {
			abilities.Append("read:sensitive")
		}
		if text := php.EncodeJSON(abilities); text != token.text("abilities") {
			return changes{"abilities": text, "updated_at": touch}
		}
		return nil
	})
}

// decryptVolumePaths also deletes the volumes that have the resource and the mount path of an older one.
func decryptVolumePaths(r *run) error {
	seen := map[[3]string]bool{}
	var kept []row
	err := r.each("local_file_volumes", "fs_path mount_path resource_id resource_type", "", func(list []row) error {
		for _, volume := range list {
			for _, column := range []string{"fs_path", "mount_path"} {
				if plain, ok := r.decrypt(volume.text(column)); ok && volume.truthy(column) {
					value := volume[column]
					value.String = plain
					volume[column] = value
				}
			}
			key := [3]string{volume.text("mount_path"), volume.text("resource_id"), volume.text("resource_type")}
			if !seen[key] {
				seen[key] = true
				kept = append(kept, volume)
			} else if err := r.exec("DELETE FROM local_file_volumes WHERE id = $1::bigint", volume.text("id")); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, volume := range kept {
		if err := r.save("local_file_volumes", volume.text("id"), changes{"fs_path": volume["fs_path"], "mount_path": volume["mount_path"]}); err != nil {
			return err
		}
	}
	return nil
}

func trimS3Credentials(r *run) error {
	return r.change("s3_storages", "key secret endpoint bucket region", "", func(storage row) changes {
		c := changes{}
		for _, column := range []string{"endpoint", "bucket", "region"} {
			if trimmed := phpvalue.Trim(storage.text(column)); trimmed != storage.text(column) {
				c[column] = trimmed
			}
		}
		for _, column := range []string{"key", "secret"} {
			if !storage[column].Valid {
				continue
			}
			plain, ok := r.decrypt(storage.text(column))
			if !ok {
				r.Log("Could not decrypt the %s of S3 storage %s.", column, storage.text("id"))
			} else if trimmed := phpvalue.Trim(plain); trimmed != plain {
				c[column] = r.encrypt(trimmed)
			}
		}
		return c
	})
}

func addServerVariables(r *run) error {
	return r.each("servers", "uuid name team_id", "deleted_at IS NULL AND team_id IN (SELECT id FROM teams)", func(list []row) error {
		for _, server := range list {
			for _, variable := range [][2]string{{"COOLIFY_SERVER_UUID", server.text("uuid")}, {"COOLIFY_SERVER_NAME", server.text("name")}} {
				err := r.exec(`INSERT INTO shared_environment_variables (key, value, type, server_id, team_id, is_literal, created_at, updated_at)
					SELECT $1::text, $2, 'server', $3::bigint, $4::bigint, true, `+now+`, `+now+`
					WHERE NOT EXISTS (SELECT 1 FROM shared_environment_variables WHERE type = 'server' AND server_id = $3::bigint AND key = $1::text)`,
					variable[0], r.encrypt(variable[1]), server.text("id"), server.text("team_id"))
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func fillWebhookSecrets(r *run) error {
	columns := []string{"manual_webhook_secret_github", "manual_webhook_secret_gitlab", "manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea"}
	return r.change("applications", strings.Join(columns, " "), "", func(application row) changes {
		c := changes{}
		for _, column := range columns {
			if !application.truthy(column) {
				c[column] = r.encrypt(rand.Text() + rand.Text()[:14]) // 40 characters, as before
			} else if _, encrypted := r.decrypt(application.text(column)); !encrypted {
				c[column] = r.encrypt(application.text(column))
			}
		}
		return c
	})
}

// trackTemplates marks the services as up to date, so that only later changes of a template show the update.
func trackTemplates(r *run) error {
	templates, err := composestore.Templates(r.unit())
	if err != nil {
		return err
	}
	types, err := r.rows("SELECT DISTINCT service_type FROM services WHERE service_type IS NOT NULL")
	if err != nil {
		return err
	}
	for _, service := range types {
		template := templates[service.text("service_type")]
		if template == nil || template.Compose == "" {
			continue
		}
		err := r.exec("UPDATE services SET template_reference_hash = $1, updated_at = "+now+" WHERE service_type = $2 AND template_reference_hash IS NULL AND deleted_at IS NULL",
			compose.Fingerprint(template.Compose), service.text("service_type"))
		if err != nil {
			return err
		}
	}
	return nil
}

// clearRestartLimits has no transaction, so that it locks only some rows of a large table at a time.
func clearRestartLimits(r *run) error {
	for _, table := range []string{"applications", "application_previews", "service_applications"} {
		for {
			result, err := r.db.ExecContext(r.ctx, fmt.Sprintf(`UPDATE %[1]s SET max_restart_count = 0, restart_limit_reached = false
				WHERE id IN (SELECT id FROM %[1]s WHERE max_restart_count = 10 ORDER BY id LIMIT 5000)`, table))
			if err != nil {
				return err
			}
			if count, err := result.RowsAffected(); err != nil {
				return err
			} else if count == 0 {
				break
			}
		}
	}
	return nil
}

func removeDashboardLabels(r *run) error {
	return r.change("servers", "proxy", "deleted_at IS NULL", func(server row) changes {
		settings, _ := php.DecodeJSON(server.text("proxy")).(*php.Array)
		configuration, _ := settings.Get("last_saved_proxy_configuration").(string)
		if settings.Get("type") != "TRAEFIK" || php.Blank(configuration) {
			return nil
		}
		fixed := proxy.WithoutDashboardLabels(configuration)
		if fixed == configuration {
			return nil
		}
		if settings.Get("redirect_enabled") == nil {
			settings.Set("redirect_enabled", true) // The model of PHP saves this default.
		}
		// The running proxy still uses the old configuration, so the interface must ask for a restart.
		if php.Blank(settings.Get("last_applied_settings")) {
			settings.Set("last_applied_settings", proxy.Hash(configuration))
		}
		settings.Set("last_saved_proxy_configuration", fixed)
		settings.Set("last_saved_settings", proxy.Hash(fixed))
		return changes{"proxy": php.EncodeJSON(settings), "updated_at": touch}
	})
}

func rekeyIdentities(r *run) error {
	settings, err := r.rows("SELECT DISTINCT ON (provider) provider, base_url, tenant FROM oauth_settings WHERE provider != 'oidc' ORDER BY provider, id")
	if err != nil {
		return err
	}
	for _, setting := range settings {
		provider := setting.text("provider")
		issuer := identity.IdentityIssuer(provider, setting["base_url"], setting["tenant"])
		if issuer == "" || issuer == provider {
			continue
		}
		if err := r.exec("UPDATE oauth_identities SET issuer = $1 WHERE provider = $2 AND issuer = $2", issuer, provider); err != nil {
			return err
		}
	}
	return nil
}

var sentinelURL = regexp.MustCompile(`\A(https?)://([0-9A-Fa-f:.]+):(\d+)(/.*)?\z`)

func normalizeIPv6(r *run) error {
	err := r.each("servers", "ip hetzner_server_id", "ip LIKE '%:%'", func(list []row) error {
		for _, server := range list {
			ip := server.text("ip")
			if !strings.HasPrefix(apiwrite.HostForURL(ip), "[") || strings.Trim(ip, "[] \t\n\r\x00\v") != ip {
				continue // Not an IPv6 address.
			}
			normal := apiwrite.NormalizeIPAddress(ip)
			network, isNetwork := strings.CutSuffix(ip, "::64")
			if isNetwork && server["hetzner_server_id"].Valid {
				// An older version saved the network 2001:db8::/64 without its slash. A server that really has the address is reachable.
				var reachable bool
				if err := r.db.QueryRowContext(r.ctx, "SELECT coalesce((SELECT is_reachable FROM server_settings WHERE server_id = $1::bigint LIMIT 1), false)", server.text("id")).Scan(&reachable); err != nil {
					return err
				}
				if first := apiwrite.NormalizeIPAddress(network + "::1"); !reachable && first != network+"::1" || !reachable && strings.HasPrefix(apiwrite.HostForURL(first), "[") {
					normal = first
				}
			}
			if normal == ip {
				continue
			}
			var taken bool
			if err := r.db.QueryRowContext(r.ctx, "SELECT EXISTS (SELECT 1 FROM servers WHERE deleted_at IS NULL AND id != $1::bigint AND ip = $2)", server.text("id"), normal).Scan(&taken); err != nil {
				return err
			}
			if taken {
				r.Log("Kept the IPv6 address of server %s, because another server has its normal form.", server.text("id"))
			} else if err := r.save("servers", server.text("id"), changes{"ip": normal}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return r.change("server_settings", "sentinel_custom_url", "sentinel_custom_url LIKE '%://%:%:%'", func(setting row) changes {
		parts := sentinelURL.FindStringSubmatch(setting.text("sentinel_custom_url"))
		if parts == nil || !strings.HasPrefix(apiwrite.HostForURL(parts[2]), "[") {
			return nil
		}
		return changes{"sentinel_custom_url": parts[1] + "://" + apiwrite.HostForURL(parts[2]) + ":" + parts[3] + parts[4]}
	})
}

var spaces = regexp.MustCompile(`[\s\v]+`)

// findCertificateResolvers clears the resolver of the servers whose Traefik does not have "letsencrypt".
func findCertificateResolvers(r *run) error {
	return r.each("servers", "proxy", "", func(list []row) error {
		for _, server := range list {
			missing, err := hasNoLetsEncrypt(server.text("proxy"))
			if err != nil {
				r.Log("Could not check the Traefik certificate resolver of server %s.", server.text("id"))
			}
			if !missing {
				continue
			}
			if err := r.exec("UPDATE server_settings SET traefik_certificate_resolver = NULL WHERE server_id = $1::bigint AND traefik_certificate_resolver = 'letsencrypt'", server.text("id")); err != nil {
				return err
			}
		}
		return nil
	})
}

func hasNoLetsEncrypt(settings string) (bool, error) {
	server, _ := php.DecodeJSON(settings).(*php.Array)
	if strings.ToUpper(php.String(server.Get("type"))) != "TRAEFIK" || php.Blank(server.Get("last_saved_proxy_configuration")) {
		return false, nil
	}
	document, err := yaml.ParseWith(php.String(server.Get("last_saved_proxy_configuration")), yaml.ParseOptions{})
	if err != nil {
		return false, err
	}
	root, _ := document.(*php.Array)
	for _, value := range root.Array("services").Values() {
		service, _ := value.(*php.Array)
		if service == nil || !strings.Contains(php.String(service.Get("image")), "traefik") {
			continue
		}
		options := []any{}
		if list, ok := service.Get("command").(*php.Array); ok {
			options = list.Values()
		} else {
			for _, option := range spaces.Split(php.String(service.Get("command")), -1) {
				options = append(options, option)
			}
		}
		return !slices.ContainsFunc(options, func(option any) bool {
			text, _ := option.(string)
			return strings.HasPrefix(php.Lower(strings.Trim(text, " \t'\"")), "--certificatesresolvers.letsencrypt.")
		}), nil
	}
	return false, nil
}

func encryptSecrets(r *run) error {
	for _, table := range [][]string{
		{"github_apps", "client_secret", "webhook_secret"}, {"gitlab_apps", "app_secret"}, {"standalone_mariadbs", "mariadb_root_password"},
		{"standalone_mongodbs", "mongo_initdb_root_password"}, {"server_settings", "logdrain_custom_config"}, {"team_invitations", "link"},
	} {
		err := r.change(table[0], strings.Join(table[1:], " "), "", func(item row) changes {
			c := changes{}
			for _, column := range table[1:] {
				value := item.text(column)
				if !phpvalue.Filled(value) {
					continue
				}
				if _, encrypted := r.decrypt(value); !encrypted {
					c[column] = r.encrypt(value)
				} else if plain, serialized := r.variable(value); serialized && table[0] == "standalone_mongodbs" {
					// The old accessor saved encrypt($value), which serializes the value.
					c[column] = r.encrypt(plain)
				}
			}
			return c
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// addDeleteAbility keeps what a token could do before "delete" became an ability of its own.
func addDeleteAbility(r *run) error {
	return r.change("personal_access_tokens", "abilities", "", func(token row) changes {
		abilities, _ := php.DecodeJSON(token.text("abilities")).(*php.Array)
		if abilities == nil || !slices.Contains(abilities.Values(), any("write")) || slices.Contains(abilities.Values(), any("delete")) {
			return nil
		}
		abilities.Append("delete")
		return changes{"abilities": php.EncodeJSON(abilities)}
	})
}

// markProductionCopies finds the preview variables with the production value, so that they stay copies when it changes.
func markProductionCopies(r *run) error {
	const application = `resourceable_type = 'App\Models\Application'`
	// value is the accessor of EnvironmentVariable, which removes the line breaks around a single line.
	value := func(variable row) (string, bool) {
		plain, ok := r.variable(variable.text("value"))
		if trimmed := strings.Trim(plain, "\r\n"); !strings.Contains(trimmed, "\n") {
			plain = trimmed
		}
		return plain, ok && phpvalue.Filled(plain)
	}
	return r.each("environment_variables", "resourceable_id key value", application+" AND is_preview = true", func(previews []row) error {
		ids, keys := make([]string, len(previews)), make([]string, len(previews))
		for i, preview := range previews {
			ids[i], keys[i] = preview.text("resourceable_id"), preview.text("key")
		}
		list, err := r.rows("SELECT resourceable_id, key, value FROM environment_variables WHERE "+application+" AND is_preview = false AND resourceable_id::text = ANY($1) AND key = ANY($2) ORDER BY id", ids, keys)
		if err != nil {
			return err
		}
		production := map[[2]string]string{}
		for _, variable := range list {
			production[[2]string{variable.text("resourceable_id"), variable.text("key")}], _ = value(variable)
		}
		for _, preview := range previews {
			text, filled := value(preview)
			if filled && production[[2]string{preview.text("resourceable_id"), preview.text("key")}] == text {
				if err := r.save("environment_variables", preview.text("id"), changes{"is_production_value_copy": true}); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func stopHighlightDrains(r *run) error {
	u := r.unit()
	servers, err := u.List("server", "id", "id IN (SELECT server_id FROM server_settings WHERE is_logdrain_highlight_enabled = true)")
	if err != nil {
		return err
	}
	for _, server := range servers {
		if !apiwrite.TransferredAway(server) {
			u.Dispatch(handoff.Job{Class: `App\Actions\Server\StopLogDrain`, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
		}
	}
	return nil
}

func moveLogDrains(r *run) error {
	drains := []struct {
		kind    string
		columns [][2]string
	}{
		{"newrelic", [][2]string{{"license_key", "logdrain_newrelic_license_key"}, {"base_uri", "logdrain_newrelic_base_uri"}}},
		{"axiom", [][2]string{{"api_key", "logdrain_axiom_api_key"}, {"dataset_name", "logdrain_axiom_dataset_name"}, {"domain", "logdrain_axiom_domain"}}},
		{"custom", [][2]string{{"config", "logdrain_custom_config"}, {"parser_config", "logdrain_custom_config_parser"}}},
		{"cloudwatch", [][2]string{{"region", "logdrain_cloudwatch_region"}, {"group", "logdrain_cloudwatch_group"}, {"stream_prefix", "logdrain_cloudwatch_stream_prefix"}}},
	}
	var columns []string
	for _, drain := range drains {
		columns = append(columns, "is_logdrain_"+drain.kind+"_enabled")
		for _, column := range drain.columns {
			columns = append(columns, column[1])
		}
	}
	return r.change("server_settings", strings.Join(columns, " "), "", func(settings row) changes {
		c, config := changes{"logdrain_type": nil, "logdrain_config": nil}, php.NewArray()
		for _, drain := range drains {
			if c["logdrain_type"] == nil && settings.is("is_logdrain_"+drain.kind+"_enabled") {
				c["logdrain_type"] = drain.kind
			}
			options := php.NewArray()
			for _, column := range drain.columns {
				value := settings.text(column[1])
				if plain, encrypted := r.decrypt(value); encrypted && column[1] == "logdrain_custom_config" {
					value = plain
				}
				if phpvalue.Filled(value) {
					options.Set(column[0], value)
				}
			}
			if options.Len() > 0 {
				config.Set(drain.kind, options)
			}
		}
		if config.Len() > 0 {
			c["logdrain_config"] = r.encrypt(php.EncodeJSON(config))
		}
		return c
	})
}

// removeDuplicateVariables keeps the newest variable with a value, or else the newest one.
func removeDuplicateVariables(r *run) error {
	list, err := r.rows(`SELECT id, value, dense_rank() OVER (ORDER BY resourceable_type, resourceable_id, is_preview, key) AS variable FROM (
			SELECT *, count(*) OVER (PARTITION BY resourceable_type, resourceable_id, is_preview, key) AS copies FROM environment_variables
			WHERE resourceable_type IS NOT NULL AND resourceable_id IS NOT NULL
		) AS counted WHERE copies > 1 ORDER BY variable, updated_at DESC, id DESC`)
	if err != nil {
		return err
	}
	for len(list) > 0 {
		end := slices.IndexFunc(list, func(item row) bool { return item.text("variable") != list[0].text("variable") })
		if end < 0 {
			end = len(list)
		}
		copies := list[:end]
		list = list[end:]
		kept := max(0, slices.IndexFunc(copies, func(item row) bool {
			plain, readable := r.variable(item.text("value"))
			// A value that this key cannot read is not known to be empty.
			return item.text("value") != "" && (!readable || phpvalue.Filled(plain))
		}))
		for i, item := range copies {
			if i == kept {
				continue
			}
			if err := r.exec("DELETE FROM environment_variables WHERE id = $1::bigint", item.text("id")); err != nil {
				return err
			}
		}
	}
	return nil
}

var websocketScheme = regexp.MustCompile(`(?i)(^|,)([\s\v]*)ws(s?)://`)

func rewriteWebsocketDomains(r *run) error {
	rewrite := func(domains string) string {
		return websocketScheme.ReplaceAllStringFunc(domains, func(match string) string {
			parts := websocketScheme.FindStringSubmatch(match)
			if parts[3] == "" {
				return parts[1] + parts[2] + "http://"
			}
			return parts[1] + parts[2] + "https://"
		})
	}
	var walk func(list *php.Array) (changed bool)
	walk = func(list *php.Array) (changed bool) {
		for _, key := range slices.Clone(list.Keys()) {
			switch value := list.Get(key).(type) {
			case string:
				if rewritten := rewrite(value); rewritten != value {
					list.Set(key, rewritten)
					changed = true
				}
			case *php.Array:
				changed = walk(value) || changed
			}
		}
		return changed
	}
	for table, columns := range map[string][]string{
		"applications": {"fqdn", "docker_compose_domains"}, "application_previews": {"fqdn", "docker_compose_domains"}, "service_applications": {"fqdn"},
	} {
		var conditions []string
		for _, column := range columns {
			conditions = append(conditions, fmt.Sprintf(`%s ~* 'wss?:'`, column))
		}
		err := r.change(table, strings.Join(columns, " "), strings.Join(conditions, " OR "), func(item row) changes {
			c := changes{}
			if text := rewrite(item.text("fqdn")); text != item.text("fqdn") {
				c["fqdn"] = text
			}
			if domains, ok := php.DecodeJSON(item.text("docker_compose_domains")).(*php.Array); ok && walk(domains) {
				c["docker_compose_domains"] = php.EncodeJSON(domains)
			}
			return c
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// importEndpoints takes over the domains of the services with more than one public port, once.
func importEndpoints(r *run) error {
	// The models of today save this column, which a later migration adds. The PHP file fails here for each service with
	// only a line in the log, so the column is there while this migration runs.
	exists, err := r.has("column", "service_applications.is_domain_removed")
	if err != nil {
		return err
	}
	if !exists {
		if err := r.exec("ALTER TABLE service_applications ADD COLUMN is_domain_removed boolean NOT NULL DEFAULT false"); err != nil {
			return err
		}
	}
	if err := r.importEndpoints(); err != nil || exists {
		return err
	}
	return r.exec("ALTER TABLE service_applications DROP COLUMN is_domain_removed")
}

func (r *run) importEndpoints() error {
	u := r.unit()
	list, err := r.rows(`SELECT a.id, a.service_id FROM service_applications a JOIN services s ON s.id = a.service_id
		WHERE a.domain_endpoints IS NULL AND a.deleted_at IS NULL AND s.deleted_at IS NULL AND substring(s.compose_parsing_version FROM '^[0-9]+')::integer >= 3 AND (
			split_part(a.image, ':', 1) = ANY($1) OR s.docker_compose_raw LIKE '%SERVICE_URL_%' OR s.docker_compose_raw LIKE '%SERVICE_FQDN_%'
		) ORDER BY a.id`, compose.EndpointImages())
	if err != nil {
		return err
	}
	for _, item := range list {
		err := u.Savepoint(func() error {
			service, err := u.Load("service", "id=$1", item.text("service_id"))
			if err != nil || service == nil {
				return err
			}
			application, err := u.Load("service_application", "id=$1", item.text("id"))
			if err != nil || application == nil {
				return err
			}
			return composestore.ImportEndpoints(u, service, application)
		})
		if r.ctx.Err() != nil {
			return r.ctx.Err()
		}
		if err != nil {
			r.Log("Could not import the endpoint domains of service application %s: %v", item.text("id"), err)
		}
	}
	return nil
}

func renameDuplicateTeamKeys(r *run) error {
	list, err := r.rows(`SELECT id, team_id, key FROM (
			SELECT *, row_number() OVER (PARTITION BY team_id, key ORDER BY updated_at IS NULL, updated_at DESC, id DESC) AS position
			FROM shared_environment_variables WHERE type = 'team'
		) AS copies WHERE position > 1 ORDER BY team_id, key, position`)
	if err != nil {
		return err
	}
	for _, item := range list {
		for try := 1; ; try++ {
			suffix := "_DUPLICATE_" + item.text("id")
			if try > 1 {
				suffix += "_" + strconv.Itoa(try)
			}
			key := []rune(item.text("key"))
			free := string(key[:min(len(key), 255-len(suffix))]) + suffix
			var taken bool
			err := r.db.QueryRowContext(r.ctx, "SELECT EXISTS (SELECT 1 FROM shared_environment_variables WHERE type = 'team' AND team_id::text = $1 AND key = $2)", item.text("team_id"), free).Scan(&taken)
			if err != nil {
				return err
			}
			if !taken {
				if err := r.save("shared_environment_variables", item.text("id"), changes{"key": free}); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}

func renamePersonalTeams(r *run) error {
	return r.change("teams", "name", "personal_team = true", func(team row) changes {
		user, old := strings.CutSuffix(team.text("name"), "'s Team")
		if !old {
			return nil
		}
		return changes{"name": identity.PersonalTeamName(user), "updated_at": touch}
	})
}
