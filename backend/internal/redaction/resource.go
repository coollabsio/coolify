// Package redaction finds the secrets of a resource, so that logs and generated files can leave the API without them.
package redaction

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/cryptreader"
	"app/internal/envvars"
	"app/internal/remote"
	"app/internal/secretmanager"

	"go.laravel.com/crypt"
)

// ErrRemoteSecrets means that the values come from a secret manager and the caller gave no way to read
// them, so a log that can contain them must stay hidden.
var ErrRemoteSecrets = errors.New("the resource uses a secret manager")

type Queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

var tables = map[string]string{
	"Application":          "applications",
	"Service":              "services",
	"StandalonePostgresql": "standalone_postgresqls",
	"StandaloneRedis":      "standalone_redis",
	"StandaloneMongodb":    "standalone_mongodbs",
	"StandaloneMysql":      "standalone_mysqls",
	"StandaloneMariadb":    "standalone_mariadbs",
	"StandaloneKeydb":      "standalone_keydbs",
	"StandaloneDragonfly":  "standalone_dragonflies",
	"StandaloneClickhouse": "standalone_clickhouses",
	"StandaloneInfluxdb":   "standalone_influxdbs",
	"StandaloneSqlite":     "standalone_sqlites",
}

// The groups are the type and the key of a shared variable, as in SHARED_VARIABLE_REFERENCE_PATTERN.
var (
	sharedReference = regexp.MustCompile(`\{\{[\s\v]*(\w+)\.([^{}\s\v]+)[\s\v]*\}\}`)
	remoteReference = regexp.MustCompile(`\{\{[\s\v]*vault\.(?:[a-z0-9][a-z0-9_-]{0,62}\.)?[A-Za-z0-9_]+[\s\v]*\}\}`)
	sharedTypes     = map[string]bool{"team": true, "project": true, "environment": true, "server": true}
)

type variable struct {
	key, value                          string
	preview, locked, literal, multiline bool
}

type shared struct {
	kind, key, encrypted string
	scope                int64
	locked               bool
}

// Resource holds the environment variables of an application, a service or a standalone database.
type Resource struct {
	Model string
	ID    int64

	team, project, environment int64
	projectUUID, envUUID       string
	// The server that resolves references, and the server of the destination.
	server, destinationServer sql.NullInt64
	attributes                map[string]any
	variables                 []variable
	shared                    []shared
	remoteLinks               bool
	crypt                     *crypt.Encrypter
}

// Load reads a resource that the caller already authorized. The model is the morph class. The database of the instance has
// no environment, so it has no team with shared variables.
func Load(ctx context.Context, db Queryer, model string, id int64) (*Resource, error) {
	name := strings.TrimPrefix(model, `App\Models\`)
	table, ok := tables[name]
	if !ok {
		return nil, fmt.Errorf("no redaction for %s", name)
	}
	r := &Resource{Model: name, ID: id}
	var err error
	if r.crypt, err = cryptreader.New(); err != nil {
		return nil, err
	}
	server := "NULL::bigint"
	if name == "Service" {
		server = "r.server_id"
	}
	var attributes []byte
	err = db.QueryRowContext(ctx, `
 SELECT COALESCE(p.team_id,-1),COALESCE(p.id,-1),COALESCE(p.uuid,''),COALESCE(e.id,-1),COALESCE(e.uuid,''),COALESCE(`+server+`,d.server_id,w.server_id),COALESCE(d.server_id,w.server_id),to_jsonb(r),
 EXISTS(SELECT 1 FROM secret_manager_links l WHERE l.resourceable_type=$2 AND l.resourceable_id=r.id)
 FROM `+table+` r LEFT JOIN environments e ON e.id=r.environment_id LEFT JOIN projects p ON p.id=e.project_id
 LEFT JOIN standalone_dockers d ON d.id=r.destination_id AND r.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=r.destination_id AND r.destination_type='App\Models\SwarmDocker'
 WHERE r.id=$1`, id, `App\Models\`+name).Scan(&r.team, &r.project, &r.projectUUID, &r.environment, &r.envUUID, &r.server, &r.destinationServer, &attributes, &r.remoteLinks)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(attributes, &r.attributes); err != nil {
		return nil, err
	}
	if name == "Application" {
		var redactAll sql.NullBool
		if err := db.QueryRowContext(ctx, "SELECT (SELECT redact_all_env_values_in_logs FROM application_settings WHERE application_id=$1 ORDER BY id LIMIT 1)", id).Scan(&redactAll); err != nil {
			return nil, err
		}
		r.attributes["redact_all_env_values_in_logs"] = !redactAll.Valid || redactAll.Bool
	}
	if err := r.loadVariables(ctx, db); err != nil {
		return nil, err
	}
	return r, r.loadShared(ctx, db)
}

func (r *Resource) loadVariables(ctx context.Context, db Queryer) error {
	rows, err := db.QueryContext(ctx, `SELECT key,COALESCE(value,''),is_preview,is_shown_once,is_literal,is_multiline
 FROM environment_variables WHERE resourceable_type=$1 AND resourceable_id=$2 ORDER BY is_preview,id`, `App\Models\`+r.Model, r.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var v variable
		if err := rows.Scan(&v.key, &v.value, &v.preview, &v.locked, &v.literal, &v.multiline); err != nil {
			return err
		}
		if v.value != "" {
			if v.value, err = cryptreader.SerializedString(r.crypt, v.value); err != nil {
				return err
			}
			v.value = WithoutEdgeLineBreaks(v.value)
		}
		r.variables = append(r.variables, v)
	}
	return rows.Err()
}

func (r *Resource) loadShared(ctx context.Context, db Queryer) error {
	rows, err := db.QueryContext(ctx, `SELECT type,key,value,is_shown_once,
 COALESCE(CASE type WHEN 'team' THEN team_id WHEN 'project' THEN project_id WHEN 'environment' THEN environment_id WHEN 'server' THEN server_id END,-1)
 FROM shared_environment_variables WHERE team_id=$1 ORDER BY id`, r.team)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var s shared
		if err := rows.Scan(&s.kind, &s.key, &s.encrypted, &s.locked, &s.scope); err != nil {
			return err
		}
		r.shared = append(r.shared, s)
	}
	return rows.Err()
}

// WithoutEdgeLineBreaks is the get accessor of a variable. Only a value with several lines keeps its outer line breaks.
func WithoutEdgeLineBreaks(value string) string {
	trimmed := strings.Trim(value, "\r\n")
	if strings.Contains(trimmed, "\n") {
		return value
	}
	return trimmed
}

func (r *Resource) scope(kind string, server sql.NullInt64) (int64, bool) {
	switch kind {
	case "team":
		return r.team, true
	case "project":
		return r.project, true
	case "environment":
		return r.environment, true
	case "server":
		return server.Int64, server.Valid
	}
	return 0, false
}

func (r *Resource) canReveal(p access.Principal, kind string) bool {
	switch kind {
	case "project":
		return p.Allows("read:sensitive", r.projectUUID, "", "")
	case "environment":
		return p.Allows("read:sensitive", r.projectUUID, r.envUUID, "")
	}
	return p.Admin && p.Allows("read:sensitive", "", "", "")
}

// resolve replaces the references of a value. With a reader it keeps the references to the shared
// variables that are locked or that the reader cannot read.
func (r *Resource) resolve(value string, reader *access.Principal) (string, error) {
	for _, match := range sharedReference.FindAllStringSubmatch(value, -1) {
		scope, ok := r.scope(match[1], r.server)
		if !ok {
			continue
		}
		for _, s := range r.shared {
			if s.kind != match[1] || s.key != match[2] || s.scope != scope {
				continue
			}
			if reader != nil && (s.locked || !r.canReveal(*reader, s.kind)) {
				break
			}
			secret, err := cryptreader.String(r.crypt, s.encrypted)
			if err != nil {
				return "", err
			}
			value = strings.ReplaceAll(value, match[0], secret)
			break
		}
	}
	return value, nil
}

func (r *Resource) lockedInLogs(v variable) bool {
	if v.locked {
		return true
	}
	for _, match := range sharedReference.FindAllStringSubmatch(v.value, -1) {
		for _, s := range r.shared {
			if s.locked && s.kind == match[1] && s.key == match[2] {
				return true
			}
		}
	}
	return false
}

// Secrets are the values that remote.Redact removes from a text.
type Secrets struct{ Known, Locked []string }

func (s Secrets) Redact(text string) string { return remote.Redact(text, s.Known, s.Locked) }

// LogSecrets is EnvironmentVariable::logRedactionSecretsFor(). It reads the secret managers of the resource, outside
// of a transaction.
func LogSecrets(ctx context.Context, s *apiwrite.Service, model string, id int64, o LogOptions) (secrets Secrets, err error) {
	err = s.InTx(ctx, func(u *apiwrite.Unit) error {
		r, err := Load(ctx, u.Tx, model, id)
		if err != nil {
			return err
		}
		if o.Remote, err = r.Resolver(u); err != nil {
			return err
		}
		secrets, err = r.LogSecretsWith(o)
		return err
	})
	return secrets, err
}

// Resolver reads the secret manager of the resource. It is nil when no variable needs it. Its messages go nowhere, so
// they need no link to the settings.
func (r *Resource) Resolver(u *apiwrite.Unit) (*secretmanager.Resolver, error) {
	if !r.remoteLinks {
		return nil, nil
	}
	for _, kind := range append([]string{"application", "service"}, apiwrite.Databases...) {
		if apiwrite.ModelOf(kind).Class != `App\Models\`+r.Model {
			continue
		}
		records, err := u.List(kind, "id", "id=$1", r.ID)
		if err != nil || len(records) == 0 {
			return nil, err
		}
		owner, err := envvars.OwnerOf(u, records[0])
		return secretmanager.For(u, owner, ""), err
	}
	return nil, nil
}

// LogOptions are the arguments of logRedactionSecretsFor().
type LogOptions struct {
	Preview bool // includePreview, for an application.
	// SkipRemote is resolveRemoteSecrets: false. The caller redacts the values of the secret manager itself.
	SkipRemote bool
	// Remote reads the secret manager. LogSecrets sets it.
	Remote *secretmanager.Resolver
}

func (r *Resource) LogSecretsWith(o LogOptions) (Secrets, error) {
	secrets := Secrets{}
	locked, err := r.credentials()
	if err != nil {
		return secrets, err
	}
	secrets.Locked = locked
	redactAll := r.attributes["redact_all_env_values_in_logs"] != false
	var unresolved []string
	for _, v := range r.variables {
		if v.preview && r.Model == "Application" && !o.Preview {
			continue
		}
		values, err := r.logValues(v)
		if err != nil {
			return secrets, err
		}
		if !o.SkipRemote && slices.ContainsFunc(values, remoteReference.MatchString) && (!v.literal || r.remoteLinks) {
			fetched, failed, err := r.fetched(v, o.Remote, unresolved != nil)
			if err != nil {
				return secrets, err
			}
			secrets.Locked = append(secrets.Locked, fetched...)
			if failed {
				unresolved = append(unresolved, v.key)
				secrets.Locked = append(secrets.Locked, values...)
			}
		}
		if r.lockedInLogs(v) {
			secrets.Locked = append(secrets.Locked, values...)
			continue
		}
		if redactAll {
			for _, value := range values {
				if !plainLogValue(v.key, value) {
					secrets.Known = append(secrets.Known, value)
				}
			}
		}
	}
	if unresolved != nil {
		log.Printf("cannot read the remote secrets of %s %d (%s), so the log does not hide their values", r.Model, r.ID, strings.Join(unresolved, ", "))
	}
	return secrets, nil
}

// fetched gives the log forms of a variable that reads a secret manager. When a reference has no value, the result has
// the secrets that did come, and failed is true. After a failure without any secret it asks no source again.
func (r *Resource) fetched(v variable, remote *secretmanager.Resolver, earlier bool) (forms []string, failed bool, err error) {
	if !r.remoteLinks {
		return nil, true, nil
	}
	if remote == nil {
		return nil, false, ErrRemoteSecrets
	}
	value, err := r.resolve(v.value, nil)
	if err != nil {
		return nil, false, err
	}
	if !earlier || remote.Fetched() {
		secret, _, err := remote.ResolveText(v.key, v.literal, value)
		var missing *secretmanager.Error
		if !errors.As(err, &missing) {
			return secretmanager.LogValues(secret), false, err
		}
	}
	return remote.LogValues(value), true, nil
}

// credentials are the passwords and tokens in the columns of the resource.
func (r *Resource) credentials() ([]string, error) {
	var values []string
	text := func(column string) string { value, _ := r.attributes[column].(string); return value }
	switch r.Model {
	case "Service":
		return nil, nil
	case "Application":
		if text("git_https_password") == "" {
			return nil, nil
		}
		password, err := cryptreader.String(r.crypt, text("git_https_password"))
		if err != nil || strings.TrimSpace(password) == "" {
			return nil, err
		}
		return []string{password, base64.StdEncoding.EncodeToString([]byte(text("git_https_username") + ":" + password))}, nil
	}
	for column := range r.attributes {
		if (strings.Contains(column, "password") || strings.HasSuffix(column, "_token")) && text(column) != "" {
			value, err := cryptreader.String(r.crypt, text(column))
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		}
	}
	return values, nil
}

func shellEscaped(value string) string { return strings.ReplaceAll(value, "'", `'\''`) }

// logValues are the forms in which a value can appear in a log.
func (r *Resource) logValues(v variable) ([]string, error) {
	resolved, err := r.resolve(v.value, nil)
	if err != nil || resolved == "" {
		return nil, err
	}
	escaped := legacyEscaped(resolved, v.literal || v.multiline)
	values := []string{escaped, resolved}
	if v.multiline || v.literal {
		value := escaped
		if strings.HasPrefix(value, "'") && strings.HasSuffix(value, "'") {
			value = strings.TrimSuffix(value[1:], "'")
		}
		quoted := strings.ReplaceAll(value, "'", `'\''`)
		values = append(values, value, "'"+quoted+"'", quoted, strings.NewReplacer("\r\n", `\n`, "\r", `\n`, "\n", `\n`).Replace(value))
		if v.multiline {
			values = append(values, strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(value), "\n")...)
		}
	}
	// A command has the value in quotes, and the command in the helper container has these quotes in quotes.
	for _, value := range []string{resolved, escaped} {
		if once := shellEscaped(value); once != value {
			values = append(values, once, shellEscaped(once))
		}
	}
	unique := values[:0]
	seen := map[string]bool{"": true}
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			unique = append(unique, value)
		}
	}
	return unique, nil
}

var legacyEscapes = strings.NewReplacer(`\`, `\\`, "\r", `\r`, "\t", `\t`, "\x00", `\0`, `"`, `\"`, "'", `\'`)

func legacyEscaped(value string, quoted bool) string {
	if (strings.HasPrefix(value, "{") || strings.HasPrefix(value, "[")) && json.Valid([]byte(value)) {
		return value
	}
	if quoted {
		return "'" + value + "'"
	}
	return legacyEscapes.Replace(value)
}

var (
	secretKey   = regexp.MustCompile(`(?i)PASS|SECRET|TOKEN|KEY|AUTH|CRED|PRIVATE|SALT|SIGN|CERT|DSN|PIN|OTP|SESSION|COOKIE`)
	plainNumber = regexp.MustCompile(`^[0-9][0-9.:]*\n?$`)
)

func plainLogValue(key, value string) bool {
	if secretKey.MatchString(key) {
		return false
	}
	if strings.HasPrefix(key, "SERVICE_URL_") || strings.HasPrefix(key, "SERVICE_FQDN_") || plainNumber.MatchString(value) {
		return true
	}
	switch strings.ToLower(value) {
	case "production", "development", "localhost":
		return true
	}
	return false
}

func (r *Resource) variable(key string) *variable {
	for i, v := range r.variables {
		if v.key == key {
			return &r.variables[i]
		}
	}
	return nil
}

// Locked is isLockedForLogs() of the first variable with the key: it is locked or reads a locked shared variable.
func (r *Resource) Locked(key string) bool {
	v := r.variable(key)
	return v != nil && r.lockedInLogs(*v)
}

// setsPassword tells whether REDIS_PASSWORD, and not the column of the database, is the password of the server.
func (r *Resource) setsPassword(stored *variable) (bool, error) {
	if stored == nil {
		return false, nil
	}
	resolved, err := r.resolve(stored.value, nil)
	usesManager := remoteReference.MatchString(resolved) && (!stored.literal || r.remoteLinks)
	return r.attributes["legacy_password_quoting"] != true || usesManager, err
}

// CredentialLocked is isCredentialLocked() of a Redis, KeyDB or Dragonfly database.
func (r *Resource) CredentialLocked() (bool, error) {
	if r.Model == "StandaloneRedis" {
		return r.Locked("REDIS_PASSWORD") || r.Locked("REDIS_USERNAME"), nil
	}
	sets, err := r.setsPassword(r.variable("REDIS_PASSWORD"))
	return sets && r.Locked("REDIS_PASSWORD"), err
}

// Connection gives the credentials in the connection URLs of a Redis, KeyDB or Dragonfly database.
// Hidden means that they are locked, or that the reader cannot read a shared variable in them.
func (r *Resource) Connection(p access.Principal) (user, password string, hidden bool, err error) {
	user = "default"
	stored := r.variable("REDIS_PASSWORD")
	if name := r.variable("REDIS_USERNAME"); name != nil && r.Model == "StandaloneRedis" {
		if r.lockedInLogs(*name) {
			return "", "", true, nil
		}
		if strings.TrimSpace(name.value) != "" {
			user = name.value
		}
	}
	if stored != nil {
		if r.Model == "StandaloneRedis" && r.lockedInLogs(*stored) {
			return "", "", true, nil
		}
		resolved, err := r.resolve(stored.value, nil)
		if err != nil {
			return "", "", false, err
		}
		sets, err := r.setsPassword(stored)
		if err != nil {
			return "", "", false, err
		}
		if sets {
			visible, err := r.resolve(stored.value, &p)
			if err != nil {
				return "", "", false, err
			}
			if r.lockedInLogs(*stored) || strings.Contains(stored.value, "{{") && sharedReference.MatchString(visible) {
				return "", "", true, nil
			}
			if resolved != "" {
				return user, resolved, false, nil
			}
		}
	}
	if r.Model == "StandaloneRedis" {
		if stored != nil {
			password = stored.value
		}
		return user, password, false, nil
	}
	values, err := r.credentials()
	if len(values) > 0 {
		password = values[0]
	}
	return user, password, false, err
}

// PasswordIsShared tells whether the password of a Redis, KeyDB or Dragonfly database contains the
// reference of a shared variable.
func (r *Resource) PasswordIsShared() bool {
	stored := r.variable("REDIS_PASSWORD")
	return stored != nil && slices.ContainsFunc(sharedReference.FindAllStringSubmatch(stored.value, -1), func(match []string) bool {
		_, ok := r.scope(match[1], r.server)
		return ok
	})
}

// ActivityOutput is RunRemoteProcess::decodeOutput() with redaction. The log is a JSON list of chunks.
func ActivityOutput(log string) (string, error) {
	type chunk struct {
		Order  json.Number `json:"order"`
		Output string      `json:"output"`
	}
	var chunks []chunk
	if !json.Valid([]byte(log)) {
		return "", nil
	}
	if err := json.Unmarshal([]byte(log), &chunks); err != nil {
		return "", err
	}
	slices.SortStableFunc(chunks, func(a, b chunk) int {
		left, _ := a.Order.Float64()
		right, _ := b.Order.Float64()
		return cmp.Compare(left, right)
	})
	var out strings.Builder
	for _, c := range chunks {
		out.WriteString(c.Output)
	}
	return remote.Redact(out.String(), nil, nil), nil
}
