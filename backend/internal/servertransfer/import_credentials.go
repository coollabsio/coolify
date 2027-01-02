package servertransfer

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/internal/sshkeys"
	"app/models"
)

// get is data_get() with a default, which only counts for a missing key.
func get(m *apiwrite.Map, key string, fallback any) any {
	if !m.Has(key) {
		return fallback
	}
	return m.Get(key)
}

// or is the ?: operator of PHP.
func or(value, fallback any) any {
	if apiwrite.Bool(value) {
		return value
	}
	return fallback
}

func flag(m *apiwrite.Map, key string, fallback bool) bool {
	return apiwrite.Bool(get(m, key, fallback))
}

// remember stores an imported record under a uuid of the bundle, so later parts of the bundle find it.
func (i *importer) remember(group, uuid string, record *apiwrite.Record) {
	if i.made[group] == nil {
		i.made[group] = map[string]*apiwrite.Record{}
	}
	i.made[group][uuid] = record
}

func (i *importer) find(kind string, where sqltext.SQL, args ...any) *apiwrite.Record {
	return first(must(i.List(kind, "id", where, args...)))
}

// freeUUID gives the uuid back when no row of the table has it, and else a new one. Soft-deleted rows count for all.
func (i *importer) freeUUID(kind, uuid string, except int64) string {
	if uuid == "" || must(i.Exists(sqltext.Name(apiwrite.ModelOf(kind).Table)+" WHERE uuid=$1 AND id<>$2", uuid, except)) {
		return must(apiwrite.NewPublicID())
	}
	return uuid
}

// wanted is the uuid of the bundle when the import preserves uuids, or a new one.
func (i *importer) wanted(payload *apiwrite.Map) string {
	if i.Preserve && apiwrite.Filled(payload.Get("uuid")) {
		return apiwrite.String(payload.Get("uuid"))
	}
	return must(apiwrite.NewPublicID())
}

// create is forceFill() and save().
func (i *importer) create(kind, uuid string, fields *apiwrite.Map) *apiwrite.Record {
	record := i.New(kind)
	check1(record.Fill(fields))
	check1(record.Set("uuid", uuid))
	check1(i.Save(record))
	return record
}

// onlyFillable is the filter of fill() and new Model().
func onlyFillable(kind string, values *apiwrite.Map) *apiwrite.Map {
	fillable, out := decisionOf(kind).Fillable, apiwrite.M()
	for _, field := range values.Keys() {
		if slices.Contains(fillable, field) {
			out.Set(field, values.Get(field))
		}
	}
	return out
}

// fields copies fields of the payload. A missing one is null.
func fields(payload *apiwrite.Map, names ...string) *apiwrite.Map {
	out := apiwrite.M()
	for _, name := range names {
		out.Set(name, payload.Get(name))
	}
	return out
}

// credentials imports the keys, Git sources, storages and tokens, and returns the SSH key of the server.
func (i *importer) credentials(bundle *apiwrite.Map) *apiwrite.Record {
	keys, serverKey := items(bundle.Get("private_keys")), asMap(bundle.Get("private_key"))
	if len(keys) == 0 && serverKey.Len() > 0 {
		keys = []item{{Map: serverKey}}
	}
	for _, payload := range keys {
		key := i.privateKey(payload.Map)
		i.remember("private_key", apiwrite.String(get(payload.Map, "uuid", key.UUID())), key)
		i.remember("private_key", key.UUID(), key)
		i.count("private_keys", 1)
	}
	for _, list := range []struct {
		name string
		make func(*apiwrite.Map) *apiwrite.Record
	}{{"github_apps", i.githubApp}, {"gitlab_apps", i.gitlabApp}, {"gitea_apps", i.giteaApp}, {"s3_storages", i.storage},
		{"cloud_provider_tokens", i.cloudToken}, {"integration_tokens", i.integrationToken}} {
		for _, payload := range items(bundle.Get(list.name)) {
			// A system-wide Git source belongs to the instance, so a bundle can never add one.
			if slices.Contains([]string{"github_apps", "gitlab_apps", "gitea_apps"}, list.name) && flag(payload.Map, "is_system_wide", false) {
				continue
			}
			record := list.make(payload.Map)
			i.remember(record.Model.Type, apiwrite.String(get(payload.Map, "uuid", record.UUID())), record)
			i.remember(record.Model.Type, record.UUID(), record)
			i.count(list.name, 1)
		}
	}
	if key := i.made["private_key"][apiwrite.String(serverKey.Get("uuid"))]; key != nil {
		return key
	}
	return i.privateKey(serverKey)
}

func (i *importer) privateKey(payload *apiwrite.Map) *apiwrite.Record {
	material := apiwrite.String(payload.Get("private_key"))
	if material == "" {
		panic(stop{Problem("Private key material is required.")})
	}
	fingerprint := sshkeys.Fingerprint(material)
	if fingerprint == "" {
		fingerprint = apiwrite.String(payload.Get("fingerprint"))
	}
	// Keys are unique per team, so only a key of the target team can be reused.
	if apiwrite.Bool(fingerprint) {
		if existing := first(must(models.ListOwnedRecords[models.PrivateKey](i.Unit, i.Team, "id", "fingerprint=$2", fingerprint))); existing != nil {
			return existing
		}
	}
	key := i.New("private_key")
	key.Extra = map[string]any{apiwrite.AllowLegacyKey: true}
	check1(key.Fill(apiwrite.M("name", or(payload.Get("name"), "Imported transfer key"), "description", payload.Get("description"), "private_key", material,
		"team_id", i.Team, "is_git_related", flag(payload, "is_git_related", false), "uuid", i.freeUUID("private_key", i.wanted(payload), 0))))
	check1(i.Save(key))
	return key
}

// credential reuses a record of the team with the same uuid. A uuid of another team gives a new one.
func (i *importer) credential(kind string, payload *apiwrite.Map, values func() *apiwrite.Map) *apiwrite.Record {
	uuid := i.wanted(payload)
	if existing := i.find(kind, "uuid=$1 AND team_id=$2", uuid, i.Team); existing != nil {
		return existing
	}
	record := i.New(kind)
	check1(record.Set("team_id", i.Team))
	check1(record.Fill(values()))
	check1(record.Set("uuid", i.freeUUID(kind, uuid, 0)))
	check1(i.Save(record))
	return record
}

// keyID is the ID of an imported private key, or nil.
func (i *importer) keyID(payload *apiwrite.Map) any {
	if key := i.made["private_key"][apiwrite.String(payload.Get("private_key_uuid"))]; key != nil {
		return key.ID()
	}
	return nil
}

func (i *importer) githubApp(payload *apiwrite.Map) *apiwrite.Record {
	return i.credential("github_app", payload, func() *apiwrite.Map {
		values := fields(payload, "organization", "custom_user", "custom_port", "app_id", "installation_id", "installation_account", "client_id", "client_secret",
			"webhook_secret", "contents", "metadata", "pull_requests", "deployments", "administration", "organization_self_hosted_runners", "actions",
			"webhook_events", "runner_group_id")
		values.Set("private_key_id", i.keyID(payload))
		values.Set("name", or(payload.Get("name"), "Imported GitHub App"))
		values.Set("api_url", or(payload.Get("api_url"), "https://api.github.com"))
		values.Set("html_url", or(payload.Get("html_url"), "https://github.com"))
		values.Set("is_system_wide", false)
		values.Set("is_public", flag(payload, "is_public", false))
		return values
	})
}

func (i *importer) gitlabApp(payload *apiwrite.Map) *apiwrite.Record {
	return i.credential("gitlab_app", payload, func() *apiwrite.Map {
		values := fields(payload, "organization", "api_url", "html_url", "custom_port", "custom_user", "app_id", "app_secret", "oauth_id", "client_id",
			"client_secret", "access_token", "refresh_token", "expires_at", "clone_access_token", "clone_refresh_token", "clone_expires_at",
			"redirect_uri", "group_name", "public_key", "webhook_token", "deploy_key_id")
		values.Set("private_key_id", i.keyID(payload))
		values.Set("name", or(payload.Get("name"), "Imported GitLab App"))
		values.Set("is_system_wide", false)
		values.Set("is_public", flag(payload, "is_public", false))
		return values
	})
}

func (i *importer) giteaApp(payload *apiwrite.Map) *apiwrite.Record {
	return i.credential("gitea_app", payload, func() *apiwrite.Map {
		values := fields(payload, "organization", "api_url", "html_url", "custom_port", "custom_user", "client_id", "client_secret", "access_token",
			"refresh_token", "expires_at", "redirect_uri", "webhook_secret")
		if values.Get("custom_port") == nil {
			values.Set("custom_port", int64(22))
		}
		if values.Get("custom_user") == nil {
			values.Set("custom_user", "git")
		}
		values.Set("private_key_id", i.keyID(payload))
		values.Set("name", or(payload.Get("name"), "Imported Gitea App"))
		values.Set("is_system_wide", false)
		values.Set("is_public", flag(payload, "is_public", false))
		return values
	})
}

func (i *importer) storage(payload *apiwrite.Map) *apiwrite.Record {
	if apiwrite.String(payload.Get("private_key_uuid")) != "" && i.keyID(payload) == nil {
		panic(stop{Problem("Backup storage private key is missing.")})
	}
	// Bundles of older instances have no type: they only had S3 storages.
	kind := storageType(payload.Get("type"))
	// An S3 storage of the team with the same bucket and access key is the same storage. The key column is encrypted.
	if kind == "s3" && !must(models.ExistsOwned[models.S3Storage](i.Ctx, i.Team, "uuid=$2 AND $3", apiwrite.String(payload.Get("uuid")), i.Preserve)) {
		same := must(models.ListOwnedRecords[models.S3Storage](i.Unit, i.Team, "id", "type='s3' AND endpoint IS NOT DISTINCT FROM $2::text AND bucket IS NOT DISTINCT FROM $3::text",
			payload.Get("endpoint"), payload.Get("bucket")))
		for _, storage := range same {
			if storage.Get("key") == payload.Get("key") {
				return storage
			}
		}
	}
	return i.credential("s3_storage", payload, func() *apiwrite.Map {
		values := apiwrite.M("type", kind, "name", or(payload.Get("name"), "Imported S3"))
		// A new endpoint removes the host key, so the endpoint goes first.
		for _, field := range []string{"description", "region", "key", "secret", "bucket", "endpoint", "sftp_host_key"} {
			values.Set(field, payload.Get(field))
		}
		values.Set("use_path_style_endpoint", flag(payload, "use_path_style_endpoint", true))
		values.Set("private_key_id", i.keyID(payload))
		values.Set("skip_tls_verification", flag(payload, "skip_tls_verification", false))
		// The connection test of the transfer checklist makes the storage usable.
		values.Set("is_usable", false)
		return values
	})
}

func (i *importer) cloudToken(payload *apiwrite.Map) *apiwrite.Record {
	return i.credential("cloud_provider_token", payload, func() *apiwrite.Map {
		return apiwrite.M("provider", payload.Get("provider"), "token", payload.Get("token"), "name", or(payload.Get("name"), "Imported cloud token"),
			"description", payload.Get("description"))
	})
}

func (i *importer) integrationToken(payload *apiwrite.Map) *apiwrite.Record {
	created := false
	token := i.credential("integration_token", payload, func() *apiwrite.Map {
		created = true
		capabilities := payload.Get("capabilities")
		if !phpvalue.IsArray(capabilities) {
			capabilities = append([]any{}, phpvalue.ArrayItems(capabilities)...)
		}
		return apiwrite.M("provider", apiwrite.String(payload.Get("provider")), "name", or(payload.Get("name"), "Imported integration token"), "token", apiwrite.String(payload.Get("token")),
			"restrict_to_environments", flag(payload, "restrict_to_environments", false),
			"capabilities", capabilities, "metadata", payload.Get("metadata"))
	})
	if apiwrite.Bool(token.Raw("restrict_to_environments")) {
		if i.grants == nil {
			i.grants = map[string][]tokenGrant{}
		}
		for _, value := range phpvalue.ArrayItems(payload.Get("environment_uuids")) {
			if uuid, ok := value.(string); ok && uuid != "" {
				i.grants[uuid] = append(i.grants[uuid], tokenGrant{token.ID(), created})
			}
		}
	}
	return token
}

// tokenID is the ID of an imported integration token. It warns when the bundle names a token that it does not contain.
func (i *importer) tokenID(uuid any, missing string) any {
	name, _ := uuid.(string)
	if name == "" {
		return nil
	}
	if token := i.made["integration_token"][name]; token != nil {
		return token.ID()
	}
	i.warn("%s", missing)
	return nil
}
