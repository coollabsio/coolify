package credentials

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"app/internal/api"
	"app/internal/apipage"
	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/live"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/storageprobe"
	"app/models"
	"go.laravel.com/crypt"
)

const storageTestLimit = 5 * time.Minute

func storageFields(kind string) []string {
	switch kind {
	case "s3":
		return []string{"endpoint", "bucket", "region", "key", "secret", "use_path_style_endpoint", "skip_tls_verification"}
	case "sftp":
		return []string{"endpoint", "key", "secret", "private_key_uuid"}
	}
	return []string{"endpoint", "key", "secret"}
}

func connectionRules(c *apiwrite.Call, storage storageprobe.Storage, partial bool, saved any) []apiwrite.FieldRules {
	f, presence := apiwrite.F, "required"
	if partial {
		presence = "sometimes"
	}
	rules := []apiwrite.FieldRules{storageprobe.EndpointRules(c.Unit, c.AdvancedSettingsURL(), storage, presence, saved)}
	if storage.Type == "s3" {
		bucket := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
			if text, ok := value.(string); ok && outbound.ValidBucketName(text) {
				return nil
			}
			return []string{"The bucket must be a valid S3 bucket name: 3-63 letters, numbers, dots, or hyphens; start and end with a letter or number; no consecutive dots, dot-hyphen pairs, or IP address format."}
		})
		return append(rules, f("bucket", presence, bucket), f("region", presence, "string", "max:255"), f("key", presence, "string", "max:255"), f("secret", presence, "string", "max:255"))
	}
	rules = append(rules, f("key", presence, "string", "max:255", storageprobe.LoginName))
	if storage.Type != "sftp" {
		return append(rules, f("secret", presence, "string", "max:255"))
	}
	secret := "required_without:private_key_uuid"
	if partial {
		secret = "sometimes"
	}
	return append(rules, f("secret", secret, "nullable", "string", "max:255"),
		f("private_key_uuid", "nullable", "string", storageprobe.PrivateKeyRule(c.Unit, "uuid", "private key uuid", c.P.TeamID)))
}

func checkStorage(in apiwrite.Input, allowed []string, rules []apiwrite.FieldRules) error {
	for _, field := range []string{"use_path_style_endpoint", "skip_tls_verification", "is_usable"} {
		rules = append(rules, apiwrite.F(field, "sometimes|boolean"))
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), rules...).Extra(in, allowed...); errs.Any() {
		return apiwrite.Invalid(errs)
	}
	return nil
}

// sftpLogin is sftpLoginAttributes(): an SFTP storage logs in with a private key or with a password. It is empty when
// the request changes neither.
func sftpLogin(c *apiwrite.Call, in apiwrite.Input, current string) (*apiwrite.Map, error) {
	if in.Filled("private_key_uuid") {
		id, err := models.ValueOwned[models.PrivateKey, int64](c.Ctx, c.P.TeamID, "id", "NOT is_git_related AND uuid=$2", in.Text("private_key_uuid"))
		return apiwrite.M("private_key_id", id, "secret", ""), err
	}
	if in.Filled("secret") {
		return apiwrite.M("private_key_id", nil, "secret", in.Get("secret")), nil
	}
	if !in.Has("private_key_uuid") {
		return apiwrite.M(), nil
	}
	if phpvalue.Trim(current) == "" {
		return nil, apiwrite.InvalidField("secret", "Send a password (secret) to log in without a private key.")
	}
	return apiwrite.M("private_key_id", nil), nil
}

func auditStorage(c *apiwrite.Call, event string, storage *models.S3Storage, more ...any) error {
	context := apiwrite.M("team_id", c.P.TeamID, "s3_storage_uuid", storage.UUID, "s3_storage_name", storage.Name)
	for i := 0; i < len(more); i += 2 {
		context.Set(more[i].(string), more[i+1])
	}
	return c.Audit("api.s3_storage."+event, context)
}

// CreateStorage is S3StoragesController::store().
func CreateStorage(c *apiwrite.Call) (*apiwrite.Response, error) {
	if err := c.AuthorizeAdmin(""); err != nil {
		return nil, err
	}
	in, err := c.JSONBody()
	if err != nil {
		return nil, err
	}
	kind := "s3"
	if value := in.Get("type"); value != nil {
		kind, _ = value.(string)
	}
	valid := storageprobe.Label(kind) != ""
	if !valid {
		kind = "s3"
	}
	fields := storageFields(kind)
	rules := append([]apiwrite.FieldRules{
		apiwrite.F("type", "sometimes", "in:s3,sftp,ftps,webdav"),
		apiwrite.F("name", apiwrite.RulesOf("nameRules()")...), apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...),
	}, connectionRules(c, storageprobe.Storage{Type: kind}, false, nil)...)
	if err := checkStorage(in, append([]string{"type", "name", "description", "is_usable"}, fields...), rules); err != nil {
		return nil, err
	}
	attributes := apiwrite.M("team_id", c.P.TeamID, "type", kind, "name", in.Get("name"), "description", in.Get("description"), "endpoint", in.Get("endpoint"),
		"bucket", nil, "region", "us-east-1", "key", in.Get("key"), "secret", apiwrite.String(in.Get("secret")))
	pathStyle, skip := any(true), any(false)
	switch kind {
	case "s3":
		attributes.Set("bucket", in.Get("bucket"))
		attributes.Set("region", in.Get("region"))
		if pathStyle = in.Get("use_path_style_endpoint"); pathStyle == nil {
			pathStyle = acceptsPathStyle(in.Text("endpoint"))
		}
		skip = apiwrite.Bool(in.Get("skip_tls_verification"))
	case "sftp":
		login, err := sftpLogin(c, in, "")
		if err != nil {
			return nil, err
		}
		for _, key := range login.Keys() {
			attributes.Set(key, login.Get(key))
		}
	}
	attributes.Set("use_path_style_endpoint", pathStyle)
	attributes.Set("skip_tls_verification", skip)
	attributes.Set("is_usable", false)
	record := c.New("s3_storage")
	if err := record.Fill(attributes); err != nil {
		return nil, err
	}
	if in.Boolean("is_usable", false) {
		if err := checkConnection(c, record); err != nil {
			return nil, err
		}
	}
	if err := c.Save(record); err != nil {
		return nil, err
	}
	storage, err := models.Of[models.S3Storage](record)
	if err != nil {
		return nil, err
	}
	if err := auditStorage(c, "created", storage); err != nil {
		return nil, err
	}
	return apiwrite.JSON(201, apiwrite.M("uuid", storage.UUID))
}

// connectionColumns decide whether Coolify can use the storage.
var connectionColumns = []string{"endpoint", "bucket", "region", "key", "secret", "private_key_id", "use_path_style_endpoint", "skip_tls_verification"}

// checkConnection tests the unsaved values of a storage. Only a storage that passes is usable, and a failure saves nothing. It
// commits the unit.
func checkConnection(c *apiwrite.Call, storage *apiwrite.Record) error {
	c.SlowReply(storageTestLimit)
	// The refused values are not those of the saved storage, so no email tells the team that it is broken.
	storage.SetRaw("unusable_email_sent", nil)
	failure, err := storageprobe.Check(c.Unit, live.ForCall(c), c.AdvancedSettingsURL(), storage)
	if err == nil && failure != "" {
		err = apiwrite.InvalidField("is_usable", "The connection test failed, so nothing was saved. "+failure)
	}
	return err
}

// acceptsPathStyle is S3Storage::detectPathStyleEndpoint(): these providers need the bucket in the host name.
func acceptsPathStyle(endpoint string) bool {
	parsed, _ := phpvalue.ParseURL(endpoint)
	host := strings.ToLower(parsed.Host)
	return !slices.ContainsFunc([]string{"aliyuncs.com", "myqcloud.com", "volces.com", "bytepluses.com"}, func(suffix string) bool {
		return host == suffix || strings.HasSuffix(host, "."+suffix)
	})
}

func findStorage(c *apiwrite.Call, uuid string) (*models.S3Storage, error) {
	storage, err := models.LoadOwned[models.S3Storage](c.Ctx, c.P.TeamID, "uuid=$2", uuid)
	if err == nil && storage == nil {
		err = apiwrite.NotFound("S3 storage")
	}
	if err == nil {
		// The team of the token is the team of the storage, so its admins are the admins of the storage.
		err = c.AuthorizeAdmin("")
	}
	return storage, err
}

// UpdateStorage is S3StoragesController::update().
func UpdateStorage(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.JSONBody()
	if err != nil {
		return nil, err
	}
	storage, err := findStorage(c, c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	kind, endpoint := storage.Type, ""
	if storage.Endpoint != nil {
		endpoint = *storage.Endpoint
	}
	allowed := append([]string{"name", "description", "is_usable"}, storageFields(kind)...)
	current := storageprobe.Storage{Type: kind, Storage: outbound.Storage{UUID: storage.UUID, Endpoint: endpoint}}
	rules := append([]apiwrite.FieldRules{
		apiwrite.F("name", apiwrite.RulesOf("nameRules(required: false)")...), apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...),
	}, connectionRules(c, current, true, endpoint)...)
	if err := checkStorage(in, allowed, rules); err != nil {
		return nil, err
	}
	login := apiwrite.M()
	if kind == "sftp" {
		if login, err = sftpLogin(c, in, storage.Secret.Text(c.Crypt)); err != nil {
			return nil, err
		}
	}
	attributes := apiwrite.M()
	for _, field := range in.Keys() {
		if field != "private_key_uuid" && !(kind == "sftp" && field == "secret" && !in.Filled("secret")) {
			attributes.Set(field, in.Get(field))
		}
	}
	for _, key := range login.Keys() {
		attributes.Set(key, login.Get(key))
	}
	wasUsable := storage.IsUsable
	record, err := models.Record(c.Ctx, storage)
	if err != nil {
		return nil, err
	}
	if err := record.Fill(attributes); err != nil {
		return nil, err
	}
	connects := slices.ContainsFunc(connectionColumns, func(column string) bool { return record.Original(column) != record.Get(column) })
	// A changed SFTP endpoint clears is_usable during Fill. Use the previous state when the request omits it.
	usable := in.Boolean("is_usable", wasUsable)
	if usable && (connects || !wasUsable) {
		if err := checkConnection(c, record); err != nil {
			return nil, err
		}
	}
	if err := c.Save(record); err != nil {
		return nil, err
	}
	changed := []any{}
	for _, field := range allowed {
		if in.Has(field) {
			changed = append(changed, field)
		}
	}
	if err := auditStorage(c, "updated", storage, "changed_fields", changed); err != nil {
		return nil, err
	}
	return apiwrite.JSON(200, apiwrite.M("uuid", storage.UUID))
}

// DeleteStorage is S3StoragesController::destroy().
func DeleteStorage(c *apiwrite.Call) (*apiwrite.Response, error) {
	storage, err := findStorage(c, c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	if err := models.Delete(c.Ctx, storage); err != nil {
		return nil, err
	}
	if err := auditStorage(c, "deleted", storage); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "S3 storage deleted.")
}

// ValidateStorage is S3StoragesController::validateStorage().
func ValidateStorage(c *apiwrite.Call) (*apiwrite.Response, error) {
	storage, err := findStorage(c, c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	c.SlowReply(storageTestLimit)
	if err := c.Detach(); err != nil {
		return nil, err
	}
	failure, err := storageprobe.Test(c.Unit, live.ForCall(c), c.AdvancedSettingsURL(), storage, true)
	if err != nil {
		return nil, err
	}
	if err := auditStorage(c, "validated", storage, "valid", failure == ""); err != nil {
		return nil, err
	}
	message := failure
	if message == "" {
		message = storageprobe.Label(storage.Type) + " storage connection is valid."
	}
	return apiwrite.JSON(200, apiwrite.M("valid", failure == "", "message", message))
}

func ListStorages(c *api.Context) {
	items, err := storages(c, "")
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	apipage.Write(c.W, 200, items)
}

func ShowStorage(c *api.Context) {
	items, err := storages(c, c.R.PathValue("uuid"))
	if err != nil {
		apipage.Failed(c.W)
		return
	}
	replyFirst(c.W, "S3 storage", items)
}

// storages reads the S3 storages of the team, or the one with the uuid.
func storages(c *api.Context, uuid string) ([]json.RawMessage, error) {
	// Only the unscoped admin read:sensitive path loads encrypted credentials.
	include := c.P.ServerSensitive
	rows, err := c.DB.QueryContext(c.R.Context(), `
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
        WHERE s.team_id=$1 AND ($2='' OR s.uuid=$2) ORDER BY s.name,s.id`, c.P.TeamID, uuid, include)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []json.RawMessage{}
	var reader *crypt.Encrypter
	for rows.Next() {
		var item []byte
		var key, secret *string
		if err := rows.Scan(&item, &key, &secret); err != nil {
			return nil, err
		}
		if include {
			if reader == nil {
				reader, err = cryptreader.New()
				if err != nil {
					return nil, err
				}
			}
			item, err = withStorageCredentials(reader, item, key, secret)
			if err != nil {
				return nil, err
			}
		}
		items = append(items, item)
	}
	return items, rows.Err()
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
