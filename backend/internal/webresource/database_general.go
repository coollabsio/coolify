package webresource

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apidatabases"
	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/envvars"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/redaction"
	"app/internal/webauth"
)

func init() {
	AddSection(Section{Routes: []string{"project.database.configuration"}, Component: "DatabaseGeneral", Props: databaseGeneralProps})
}

// formField is one field of the form and its column. Its rule and its names in messages are for database_form.go.
type formField struct {
	name, column string
	rule         fieldRule
	// title is the name in the messages of the rule, and attribute the name of the field in other messages.
	title, attribute string
}

type fieldRule int

const (
	anything   fieldRule = iota // nullable
	plainText                   // nullable|string
	identifier                  // ValidationPatterns::databaseIdentifierRules()
	password                    // ValidationPatterns::databasePasswordRules()
	fileNames                   // StandaloneSqlite::DATABASES_PATTERN
)

// databaseForm is a database type of App\Support\DatabaseGeneralSettings.
type databaseForm struct {
	label  string
	fields []formField
	ssl    bool
	modes  [][2]string
	helper any
	// late types show their credentials read-only after the first start and have no names for the fields in messages.
	late bool
	// complete types have no common fields: their own fields are the whole form.
	complete bool
	// options is the name of customDockerRunOptions in messages.
	options string
}

var secureModes = [][2]string{{"allow", "allow (insecure)"}, {"prefer", "prefer (secure)"}, {"require", "require (secure)"}, {"verify-ca", "verify-ca (secure)"}, {"verify-full", "verify-full (secure)"}}

const runOptions, dockerOptions = "Custom Docker Run Options", "Custom Docker Options"

// The fields have the order of the rules, which decides the first message.
var databaseForms = map[string]databaseForm{
	"postgresql": {label: "Postgres", ssl: true, options: runOptions, modes: secureModes, helper: "Choose the SSL verification mode for PostgreSQL connections", fields: []formField{
		{"postgresUser", "postgres_user", identifier, "Postgres User", "Postgres User"},
		{"postgresPassword", "postgres_password", password, "Postgres Password", "Postgres Password"},
		{"postgresDb", "postgres_db", identifier, "Postgres Database", "Postgres DB"},
		{"postgresInitdbArgs", "postgres_initdb_args", anything, "", "Postgres Initdb Args"},
		{"postgresHostAuthMethod", "postgres_host_auth_method", anything, "", "Postgres Host Auth Method"},
		{"postgresConf", "postgres_conf", anything, "", "Postgres Configuration"}}},
	"mysql": {label: "MySQL", ssl: true, options: runOptions, helper: "Choose the SSL verification mode for MySQL connections",
		modes: [][2]string{{"PREFERRED", "Prefer (secure)"}, {"REQUIRED", "Require (secure)"}, {"VERIFY_CA", "Verify CA (secure)"}, {"VERIFY_IDENTITY", "Verify Full (secure)"}},
		fields: []formField{
			{"mysqlRootPassword", "mysql_root_password", password, "Root Password", "Root Password"},
			{"mysqlUser", "mysql_user", identifier, "MySQL User", "User"},
			{"mysqlPassword", "mysql_password", password, "MySQL Password", "Password"},
			{"mysqlDatabase", "mysql_database", identifier, "MySQL Database", "Database"},
			{"mysqlConf", "mysql_conf", anything, "", "MySQL Configuration"}}},
	"mariadb": {label: "MariaDB", ssl: true, options: dockerOptions, fields: []formField{
		{"mariadbRootPassword", "mariadb_root_password", password, "Root Password", "Root Password"},
		{"mariadbUser", "mariadb_user", identifier, "MariaDB User", "User"},
		{"mariadbPassword", "mariadb_password", password, "MariaDB Password", "Password"},
		{"mariadbDatabase", "mariadb_database", identifier, "MariaDB Database", "Database"},
		{"mariadbConf", "mariadb_conf", anything, "", "MariaDB Configuration"}}},
	"mongodb": {label: "Mongo", ssl: true, options: runOptions, helper: "Choose the SSL verification mode for MongoDB connections",
		modes: [][2]string{secureModes[0], secureModes[1], secureModes[2], secureModes[4]}, fields: []formField{
			{"mongoConf", "mongo_conf", anything, "", "Mongo Configuration"},
			{"mongoInitdbRootUsername", "mongo_initdb_root_username", identifier, "Root Username", "Root Username"},
			{"mongoInitdbRootPassword", "mongo_initdb_root_password", password, "Root Password", "Root Password"},
			{"mongoInitdbDatabase", "mongo_initdb_database", identifier, "MongoDB Database", "Database"}}},
	"redis":     {label: "Redis / Valkey", ssl: true, options: dockerOptions, fields: []formField{{"redisConf", "redis_conf", anything, "", "Redis Configuration"}}},
	"keydb":     {label: "KeyDB", ssl: true, late: true, fields: []formField{{"keydbConf", "keydb_conf", plainText, "", ""}, {"keydbPassword", "keydb_password", password, "KeyDB Password", ""}}},
	"dragonfly": {label: "Dragonfly", ssl: true, late: true, fields: []formField{{"dragonflyPassword", "dragonfly_password", password, "Dragonfly Password", ""}}},
	"clickhouse": {label: "Clickhouse", late: true, fields: []formField{
		{"clickhouseAdminUser", "clickhouse_admin_user", identifier, "Admin User", ""},
		{"clickhouseAdminPassword", "clickhouse_admin_password", password, "Admin Password", ""}}},
	"influxdb": {label: "InfluxDB", late: true, fields: []formField{
		{"influxdbAdminUser", "influxdb_admin_user", identifier, "Admin User", ""},
		{"influxdbAdminPassword", "influxdb_admin_password", password, "Admin Password", ""},
		{"influxdbAdminToken", "influxdb_admin_token", password, "Admin Token", ""},
		{"influxdbOrg", "influxdb_org", identifier, "Organization", ""},
		{"influxdbBucket", "influxdb_bucket", identifier, "Bucket", ""}}},
	"sqlite": {late: true, complete: true, fields: []formField{
		{name: "name", column: "name"}, {name: "description", column: "description"},
		{"sqliteDatabases", "sqlite_databases", fileNames, "", ""},
		{name: "image", column: "image"}, {name: "customDockerRunOptions", column: "custom_docker_run_options"},
		{name: "isLogDrainEnabled", column: "is_log_drain_enabled"}}},
}

var commonDatabaseFields = []formField{
	{name: "name", column: "name", attribute: "Name"}, {name: "description", column: "description", attribute: "Description"},
	{name: "image", column: "image", attribute: "Image"}, {name: "portsMappings", column: "ports_mappings", attribute: "Port Mapping"},
	{name: "isPublic", column: "is_public", attribute: "Is Public"}, {name: "publicPort", column: "public_port", attribute: "Public Port"},
	{name: "publicPortTimeout", column: "public_port_timeout", attribute: "Public Port Timeout"},
	{name: "isLogDrainEnabled", column: "is_log_drain_enabled"}, {name: "customDockerRunOptions", column: "custom_docker_run_options"},
}

// all are the fields of DatabaseGeneralSettings::fields(), in its order.
func (f databaseForm) all() []formField {
	if f.complete {
		return f.fields
	}
	return append(commonDatabaseFields[:len(commonDatabaseFields):len(commonDatabaseFields)], f.fields...)
}

// hiddenValue is the value of a column that only users who can change the database see.
func hiddenValue(column string) (value any, hidden bool) {
	switch {
	case strings.HasSuffix(column, "_password"), strings.HasSuffix(column, "_token"):
		return "", true
	case strings.HasSuffix(column, "_conf"), column == "custom_docker_run_options":
		return nil, true
	}
	return nil, false
}

// databaseType is the engine of the database with its form.
func (p *Page) databaseType() (string, databaseForm, error) {
	kind := strings.TrimPrefix(p.Record.Model.Type, "standalone_")
	form, known := databaseForms[kind]
	if !known {
		return kind, form, webauth.NotFound
	}
	return kind, form, nil
}

// credentials are the variables that set the login of Redis.
type credentials struct{ user, password credential }

type credential struct {
	value any
	// locked hides the value, and the form does not change it.
	shared, locked bool
}

func (p *Page) redaction() (*redaction.Resource, error) {
	return redaction.Load(p.Unit.Ctx, p.Unit.Tx, p.Record.Model.Class, p.Record.ID())
}

func (p *Page) credentials(kind string) (*credentials, error) {
	if kind != "redis" {
		return nil, nil
	}
	owner, err := envvars.OwnerOf(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	secrets, err := p.redaction()
	if err != nil {
		return nil, err
	}
	found := &credentials{}
	for key, into := range map[string]*credential{"REDIS_USERNAME": &found.user, "REDIS_PASSWORD": &found.password} {
		into.locked = secrets.Locked(key)
		variable, err := owner.Find(key, false)
		if err != nil {
			return nil, err
		}
		if variable == nil {
			continue
		}
		value, err := envvars.Value(p.Unit, variable)
		if err != nil {
			return nil, err
		}
		into.shared = apiwrite.Bool(variable.Raw("is_shared"))
		if value != nil {
			into.value = *value
		}
	}
	return found, nil
}

// login are redis_username and redis_password.
func (c *credentials) login() (user, password any) {
	if apiwrite.Blank(c.user.value) {
		return "default", c.password.value
	}
	return c.user.value, c.password.value
}

func (p *Page) databaseValues(kind string, form databaseForm, login *credentials, reveal bool) inertia.Props {
	values := inertia.Props{}
	for _, field := range form.all() {
		value, hidden := hiddenValue(field.column)
		if reveal || !hidden {
			value = p.Record.Get(field.column)
		}
		values = append(values, inertia.Prop{Name: field.name, Value: value})
	}
	if kind == "redis" {
		user, password := login.login()
		if login.user.locked {
			user = nil
		}
		if !reveal || login.password.locked {
			password = nil
		}
		values = append(values, inertia.P("redisUsername", user, "redisPassword", password)...)
	}
	return values
}

// saveAbility is the ability that saves the form. Redis and KeyDB save environment variables.
func saveAbility(kind string) string {
	if kind == "redis" || kind == "keydb" {
		return "manageEnvironment"
	}
	return "update"
}

func newRedis(image string) bool {
	parts := strings.Split(image, ":")
	return phpvalue.CompareVersions(append(parts, "0.0")[1], "6.0") >= 0
}

func databaseGeneralProps(p *Page) (inertia.Props, error) {
	kind, form, err := p.databaseType()
	if err != nil {
		return nil, err
	}
	login, err := p.credentials(kind)
	if err != nil {
		return nil, err
	}
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	link, err := p.ConfigLink()
	if err != nil {
		return nil, err
	}
	host, err := p.Host()
	if err != nil {
		return nil, err
	}
	reveal := p.CanIgnoringFile()
	save, err := p.Can(saveAbility(kind))
	if err != nil {
		return nil, err
	}
	redis := any(nil)
	if kind == "redis" {
		redis = inertia.P("version6", newRedis(p.Record.Text("image")), "usernameLocked", login.user.locked, "passwordLocked", login.password.locked,
			"usernameShared", login.user.shared, "passwordShared", login.password.shared)
	}
	connection, sqlite := any(nil), any(nil)
	if kind == "sqlite" {
		sqlite, err = p.sqliteProps()
	} else {
		connection, err = p.connection(kind, form, host, reveal)
	}
	if err != nil {
		return nil, err
	}
	scripts, volume := any(nil), any(nil)
	if kind == "postgresql" && reveal {
		if scripts, err = p.initScripts(); err != nil {
			return nil, err
		}
	}
	if kind == "clickhouse" {
		found, err := databaseops.AnonymousDataVolume(p.Unit, p.Record)
		if err != nil {
			return nil, err
		}
		if found != "" {
			volume = found
		}
	}
	details, err := p.details(host)
	if err != nil {
		return nil, err
	}
	logs, err := p.proxyLogs(host)
	if err != nil {
		return nil, err
	}
	url := func(name string) string { return p.Link("general." + name) }
	return inertia.P(
		"kind", kind,
		"canUpdate", update,
		"configLink", link,
		"canSave", save,
		"hidden", !reveal,
		"startedAt", p.Record.Raw("started_at") != nil,
		"serverMissing", host == nil,
		"values", p.databaseValues(kind, form, login, reveal),
		"redis", redis,
		"connection", connection,
		"initScripts", scripts,
		"anonymousDataVolume", volume,
		"sqlite", sqlite,
		"details", details,
		"proxyLogs", logs,
		"urls", inertia.P("save", url("save"), "public", url("public"), "logDrain", url("log-drain"), "ssl", url("ssl"), "regenerateSsl", url("ssl.regenerate"),
			"initScriptAdd", url("init-scripts.add"), "initScriptSave", url("init-scripts.save"), "initScriptDelete", url("init-scripts.delete"),
			"sqliteConnect", url("sqlite.connect"), "sqliteUnlink", url("sqlite.unlink"), "keepDataVolume", url("keep-data-volume"))), nil
}

// member is the user in the team of the resource, which is not always the team of the session.
func (p *Page) member() (access.Principal, error) {
	var role string
	var grants []byte
	err := p.Unit.Tx.QueryRowContext(p.Unit.Ctx, "SELECT role,access FROM team_user WHERE team_id=$1 AND user_id=$2", p.TeamID, p.User.ID).Scan(&role, &grants)
	return access.Member(p.User.ID, p.TeamID, role, grants), err
}

func (p *Page) connection(kind string, form databaseForm, host *Host, reveal bool) (inertia.Props, error) {
	internal, public, ssl, locked := any(nil), any(nil), any(nil), false
	if reveal {
		if host == nil && apiwrite.Bool(p.Record.Raw("is_public")) && apiwrite.Bool(p.Record.Raw("public_port")) {
			return nil, &webauth.Abort{Status: http.StatusInternalServerError, Message: noServer}
		}
		principal, err := p.member()
		if err != nil {
			return nil, err
		}
		// The user can change this database. The shared variables in its password need the rights of the user.
		principal.Sensitive = true
		urls, err := apidatabases.ConnectionURLs(p, p.Unit.DB, principal, p.Record.UUID())
		if err != nil {
			return nil, err
		}
		if urls == nil {
			return nil, errors.New("webresource: no access to the connection URLs")
		}
		internal, public = urls.Internal, urls.External
		if kind == "redis" || kind == "keydb" || kind == "dragonfly" {
			secrets, err := p.redaction()
			if err != nil {
				return nil, err
			}
			if locked, err = secrets.CredentialLocked(); err != nil {
				return nil, err
			}
		}
	}
	if form.ssl {
		until, state := any(nil), any(nil)
		var end time.Time
		err := p.Unit.Tx.QueryRowContext(p.Unit.Ctx, "SELECT valid_until FROM ssl_certificates WHERE resource_type=$1 AND resource_id=$2 ORDER BY id LIMIT 1", p.Record.Model.Class, p.Record.ID()).Scan(&end)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			now := p.Unit.Now()
			until = end.Format("02.01.2006 15:04:05")
			switch {
			case now.After(end):
				state = "expired"
			case now.AddDate(0, 0, 30).After(end):
				state = "expiring"
			default:
				state = "valid"
			}
		}
		modes := []inertia.Props{}
		for _, option := range form.modes {
			modes = append(modes, inertia.P("value", option[0], "label", option[1]))
		}
		mode := any(nil)
		if form.modes != nil {
			mode = p.Record.Get("ssl_mode")
		}
		ssl = inertia.P("enabled", apiwrite.Bool(p.Record.Raw("enable_ssl")), "mode", mode, "modeOptions", modes, "modeHelper", form.helper,
			"validUntil", until, "validUntilState", state)
	}
	status, err := p.status()
	return inertia.P("label", form.label, "credentialLocked", locked, "internalUrl", internal, "publicUrl", public,
		"showPublicUrlPlaceholder", form.late, "isExited", strings.Contains(status, "exited"), "ssl", ssl), err
}

func (p *Page) initScripts() ([]inertia.Props, error) {
	out := []inertia.Props{}
	scripts, err := p.scripts()
	for _, item := range scripts {
		script, ok := item.(*apiwrite.Map)
		if !ok {
			return nil, errScript
		}
		out = append(out, inertia.P("index", apiwrite.Int(script.Get("index")), "filename", apiwrite.String(script.Get("filename")), "content", apiwrite.String(script.Get("content"))))
	}
	return out, err
}

func (p *Page) serverUUID(id int64) (uuid string, err error) {
	err = p.Unit.Tx.QueryRowContext(p.Unit.Ctx, "SELECT uuid FROM servers WHERE id=$1", id).Scan(&uuid)
	return uuid, err
}

func (p *Page) details(host *Host) (inertia.Props, error) {
	server := any(nil)
	if host != nil {
		uuid, err := p.serverUUID(host.ID)
		if err != nil {
			return nil, err
		}
		server = inertia.P("name", host.Name, "uuid", uuid)
	}
	return inertia.P("name", p.Record.Text("name"), "uuid", p.Record.UUID(),
		"environment", inertia.P("name", p.Environment.Name, "uuid", p.Environment.UUID),
		"project", inertia.P("name", p.Project.Name, "uuid", p.Project.UUID),
		"server", server, "stackApplications", []any{}, "stackDatabases", []any{}), nil
}

func (p *Page) proxyLogs(host *Host) (any, error) {
	if host == nil || !apiwrite.Bool(p.Record.Raw("is_public")) {
		return nil, nil
	}
	timezone := ""
	if err := p.Unit.Tx.QueryRowContext(p.Unit.Ctx, "SELECT COALESCE(server_timezone,'') FROM server_settings WHERE server_id=$1", host.ID).Scan(&timezone); err != nil {
		return nil, err
	}
	if timezone == "" {
		timezone = "UTC"
	}
	member := p.User.TeamByID(p.TeamID)
	return inertia.P("container", p.Record.UUID()+"-proxy", "timezone", timezone, "maxLines", 50000, "canExportRawLogs", member != nil && member.Admin(),
		"urls", inertia.P("logs", p.Link("general.proxy-logs"), "copy", p.Link("general.proxy-logs.copy"), "download", p.Link("general.proxy-logs.download"))), nil
}
