package s3storages

import (
	"io"
	"regexp"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/storageprobe"
	"app/internal/webauth"
	"app/models"
)

// messages are the texts of the storage forms. isS3 decides the names of the fields.
func messages(isS3 bool) apiwrite.Messages {
	out := apiwrite.MessagesOf("combinedMessages()")
	add := map[string]string{
		"key.regex": "The Username must not contain line breaks or quotes.", "privateKeyId.required": "Select the private key to log in with.",
		"attributes.key": "Username", "attributes.secret": "Password", "attributes.endpoint": "Server",
	}
	if isS3 {
		add = map[string]string{
			"region.required": "The Region field is required.", "region.max": "The Region may not be greater than 255 characters.",
			"key.required": "The Access Key field is required.", "key.max": "The Access Key may not be greater than 255 characters.",
			"secret.required": "The Secret Key field is required.", "secret.max": "The Secret Key may not be greater than 255 characters.",
			"bucket.required":   "The Bucket field is required.",
			"endpoint.required": "The Endpoint field is required.", "endpoint.max": "The Endpoint may not be greater than 255 characters.",
			"attributes.key": "Key", "attributes.secret": "Secret", "attributes.endpoint": "Endpoint",
		}
	}
	for _, names := range []map[string]string{add, {
		"attributes.isUsable": "Is Usable", "attributes.name": "Name", "attributes.description": "Description", "attributes.region": "Region", "attributes.bucket": "Bucket",
		"attributes.usePathStyleEndpoint": "Use path-style URLs", "attributes.skipTlsVerification": "Skip TLS certificate verification", "attributes.privateKeyId": "Private key",
	}} {
		for key, text := range names {
			out[key] = text
		}
	}
	return out
}

// connection says what connectionRules() depends on.
type connection struct {
	storageprobe.Storage
	saved       any
	team        int64
	usesKey     bool
	savedSecret bool
}

// connectionRules is CreateS3Storage::sftpLoginRules(S3Storage::connectionRules()).
func connectionRules(c *webauth.Context, u *apiwrite.Unit, on connection) []apiwrite.FieldRules {
	f, attribute := apiwrite.F, "Server"
	if on.Type == "s3" {
		attribute = "Endpoint"
	}
	rules := []apiwrite.FieldRules{storageprobe.EndpointRulesAs(u, c.RouteURL("settings.advanced"), on.Storage, "required", on.saved, attribute)}
	secret := "required"
	if on.savedSecret || on.usesKey {
		secret = "nullable"
	}
	if on.Type == "s3" {
		bucket := apiwrite.RuleFunc(func(_ *apiwrite.Validation, _ string, value any) []string {
			if text, ok := value.(string); ok && outbound.ValidBucketName(text) {
				return nil
			}
			return []string{"The Bucket must be a valid S3 bucket name: 3-63 letters, numbers, dots, or hyphens; start and end with a letter or number; no consecutive dots, dot-hyphen pairs, or IP address format."}
		})
		return append(rules, f("bucket", "required", bucket), f("region", "required", "string", "max:255"), f("key", "required", "string", "max:255"), f("secret", secret, "string", "max:255"))
	}
	rules = append(rules, f("key", "required", "string", "max:255", storageprobe.LoginName), f("secret", secret, "string", "max:255"))
	if on.Type != "sftp" {
		return rules
	}
	key := "nullable"
	if on.usesKey {
		key = "required"
	}
	return append(rules, f("sftpAuth", "required", "in:password,key"), f("privateKeyId", key, "integer", storageprobe.PrivateKeyRule(u, "id", "Private key", on.team)))
}

var switches = []apiwrite.FieldRules{apiwrite.F("usePathStyleEndpoint", "boolean"), apiwrite.F("skipTlsVerification", "boolean")}

var spacesBucket = regexp.MustCompile(`^(?:.+)\.([^.]+\.digitaloceanspaces\.com)$`)

// newValues are the fields of the form for a new storage.
func newValues(in apiwrite.Input, kind string) apiwrite.Input {
	values := apiwrite.Input{Map: apiwrite.M()}
	for _, field := range []string{"type", "name", "description", "region", "key", "secret", "bucket", "sftpAuth", "privateKeyId", "usePathStyleEndpoint", "skipTlsVerification"} {
		if in.Has(field) {
			values.Set(field, in.Get(field))
		}
	}
	if isServer(kind) {
		values.Set("endpoint", serverEndpoint(kind, parts(in.Get("serverParts"), "host", "port", "path")))
		return values
	}
	endpoint := composeURL(parts(in.Get("endpointParts"), "scheme", "host", "port", "path"))
	// The address of a DigitalOcean Space can have the bucket in front.
	if strings.Contains(endpoint, "digitaloceanspaces.com") {
		parsed, _ := phpvalue.ParseURL(endpoint)
		if found := spacesBucket.FindStringSubmatch(strings.ToLower(parsed.Host)); found != nil {
			endpoint = "https://" + found[1]
		}
	}
	values.Set("endpoint", endpoint)
	return values
}

func checkNew(c *webauth.Context, u *apiwrite.Unit, kind string, values apiwrite.Input) *apiwrite.Errors {
	on := connection{Storage: storageprobe.Storage{Type: kind}, team: c.Team.ID, usesKey: kind == "sftp" && values.Get("sftpAuth") == "key"}
	rules := []apiwrite.FieldRules{apiwrite.F("type", "required", "in:"+strings.Join(types, ",")),
		apiwrite.F("name", apiwrite.RulesOf("nameRules()")...), apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...)}
	return values.Validate(messages(kind == "s3"), append(append(rules, connectionRules(c, u, on)...), switches...)...)
}

func newStorage(u *apiwrite.Unit, team int64, kind string, values apiwrite.Input) (*apiwrite.Record, error) {
	isS3 := kind == "s3"
	fields := apiwrite.M("type", kind, "name", values.Get("name"), "description", values.Get("description"), "region", "us-east-1", "key", values.Get("key"), "private_key_id", nil,
		"secret", values.Text("secret"), "bucket", nil, "use_path_style_endpoint", values.Boolean("usePathStyleEndpoint", false), "skip_tls_verification", isS3 && values.Boolean("skipTlsVerification", false),
		"endpoint", values.Get("endpoint"), "team_id", team)
	if isS3 {
		fields.Set("region", values.Get("region"))
		fields.Set("bucket", values.Get("bucket"))
	}
	if kind == "sftp" && values.Get("sftpAuth") == "key" {
		fields.Set("private_key_id", apiwrite.Int(values.Get("privateKeyId")))
		fields.Set("secret", "")
	}
	storage := u.New("s3_storage")
	return storage, storage.Fill(fields)
}

// sent is the JSON body as the browser sent it: unlike Form, it keeps spaces around a text and empty texts.
type sent struct{ apiwrite.Input }

func readSent(c *webauth.Context) sent {
	raw, err := io.ReadAll(c.R.Body)
	if err == nil {
		if value, err := apiwrite.Decode(raw); err == nil {
			if fields, ok := value.(*apiwrite.Map); ok {
				return sent{apiwrite.Input{Map: fields}}
			}
		}
	}
	return sent{apiwrite.Input{Map: apiwrite.M()}}
}

func (s sent) text(field string) string { return scalar(s.Get(field)) }

func (s sent) optional(field string) any {
	switch s.Get(field).(type) {
	case nil, []any, *apiwrite.Map:
		return nil
	}
	return s.text(field)
}

// values is submittedValues() for the storage. The endpoint comes from the parts that its type has in the form.
func (s sent) values(storage *models.S3Storage) apiwrite.Input {
	kind := storage.Type
	endpoint := phpvalue.OrEmpty(storage.Endpoint)
	if isServer(kind) {
		endpoint = serverEndpoint(kind, parts(s.Get("serverParts"), "host", "port", "path"))
	} else {
		switch fields := s.Get("endpointParts").(type) {
		case *apiwrite.Map:
			endpoint = composeURL(parts(fields, "scheme", "host", "port", "path"))
		case []any:
			endpoint = composeURL(parts(nil, "scheme", "host", "port", "path"))
		}
	}
	var key any
	if s.text("sftpAuth") == "key" && numeric(s.Get("privateKeyId")) {
		key = apiwrite.Int(s.Get("privateKeyId"))
	}
	return apiwrite.Input{Map: apiwrite.M("name", s.optional("name"), "description", s.optional("description"), "endpoint", endpoint, "bucket", s.optional("bucket"), "region", s.text("region"),
		"usePathStyleEndpoint", s.Boolean("usePathStyleEndpoint", false), "skipTlsVerification", s.Boolean("skipTlsVerification", false),
		"key", s.text("key"), "secret", s.text("secret"), "privateKeyId", key, "isUsable", storage.IsUsable)}
}

func numeric(value any) bool {
	_, whole := value.(int64)
	return whole || php.IsNumeric(value)
}

// check is the validation of UpdateS3Storage.
func (s sent) check(c *webauth.Context, u *apiwrite.Unit, storage *models.S3Storage, values apiwrite.Input) *apiwrite.Errors {
	in := apiwrite.Input{Map: apiwrite.M()}
	for _, field := range values.Keys() {
		in.Set(field, values.Get(field))
	}
	in.Set("sftpAuth", s.text("sftpAuth"))
	in.Set("privateKeyId", s.Get("privateKeyId"))
	kind := storage.Type
	on := connection{Storage: storageprobe.Storage{Type: kind, Storage: outbound.Storage{UUID: storage.UUID, Endpoint: phpvalue.OrEmpty(storage.Endpoint)}},
		saved: phpvalue.Nullable(storage.Endpoint), team: storage.TeamID, usesKey: s.text("sftpAuth") == "key", savedSecret: filled(storage.Secret.Text(u.Crypt))}
	rules := []apiwrite.FieldRules{apiwrite.F("isUsable", "nullable", "boolean"),
		apiwrite.F("name", apiwrite.RulesOf("nameRules(required: false)")...), apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...)}
	return in.Validate(messages(kind == "s3"), append(append(rules, connectionRules(c, u, on)...), switches...)...)
}

func filled(text string) bool { return phpvalue.Trim(text) != "" }

// columns are the submitted values for a storage of the kind. saved is the secret that an empty field keeps.
func columns(kind string, values apiwrite.Input, saved string) *apiwrite.Map {
	secret := values.Text("secret")
	var key any
	if kind == "sftp" {
		key = values.Get("privateKeyId")
	}
	switch {
	case apiwrite.Bool(key):
		secret = ""
	case !filled(secret):
		secret = saved
	}
	return apiwrite.M("name", values.Get("name"), "description", values.Get("description"), "endpoint", values.Get("endpoint"), "bucket", values.Get("bucket"), "region", values.Get("region"),
		"use_path_style_endpoint", values.Get("usePathStyleEndpoint"), "skip_tls_verification", kind == "s3" && apiwrite.Bool(values.Get("skipTlsVerification")), "key", values.Get("key"),
		"private_key_id", key, "secret", secret)
}

// draft is an unsaved copy of the storage with the submitted values, for a connection test. The saved host key applies
// while the host and the port stay the same.
func draft(u *apiwrite.Unit, storage *models.S3Storage, values apiwrite.Input) (*apiwrite.Record, error) {
	copied := u.New("s3_storage")
	copied.SetRaw("type", storage.Type)
	copied.SetRaw("uuid", storage.UUID)
	copied.SetRaw("team_id", storage.TeamID)
	copied.SetRaw("unusable_email_sent", storage.UnusableEmailSent)
	copied.SetRaw("endpoint", phpvalue.Nullable(storage.Endpoint))
	copied.SetRaw("sftp_host_key", phpvalue.Nullable(storage.SftpHostKey))
	return copied, copied.Fill(columns(storage.Type, values, storage.Secret.Text(u.Crypt)))
}
