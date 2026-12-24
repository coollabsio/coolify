package webresource

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"app/internal/access"
	"app/internal/apidatabases"
	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/inertia"
)

func init() {
	AddSection(Section{Routes: []string{"project.database.configuration"}, Component: "DatabaseGeneral", Props: databaseGeneralProps})
}

// databaseForm is a database type of App\Support\DatabaseGeneralSettings.
type databaseForm struct {
	label  string
	fields [][2]string
	ssl    bool
	modes  [][2]string
	helper any
}

var secureModes = [][2]string{{"allow", "allow (insecure)"}, {"prefer", "prefer (secure)"}, {"require", "require (secure)"}, {"verify-ca", "verify-ca (secure)"}, {"verify-full", "verify-full (secure)"}}

var databaseForms = map[string]databaseForm{
	"postgresql": {"Postgres", [][2]string{{"postgresUser", "postgres_user"}, {"postgresPassword", "postgres_password"}, {"postgresDb", "postgres_db"},
		{"postgresInitdbArgs", "postgres_initdb_args"}, {"postgresHostAuthMethod", "postgres_host_auth_method"}, {"postgresConf", "postgres_conf"}},
		true, secureModes, "Choose the SSL verification mode for PostgreSQL connections"},
	"mysql": {"MySQL", [][2]string{{"mysqlRootPassword", "mysql_root_password"}, {"mysqlUser", "mysql_user"}, {"mysqlPassword", "mysql_password"},
		{"mysqlDatabase", "mysql_database"}, {"mysqlConf", "mysql_conf"}},
		true, [][2]string{{"PREFERRED", "Prefer (secure)"}, {"REQUIRED", "Require (secure)"}, {"VERIFY_CA", "Verify CA (secure)"}, {"VERIFY_IDENTITY", "Verify Full (secure)"}},
		"Choose the SSL verification mode for MySQL connections"},
	"mariadb": {"MariaDB", [][2]string{{"mariadbRootPassword", "mariadb_root_password"}, {"mariadbUser", "mariadb_user"}, {"mariadbPassword", "mariadb_password"},
		{"mariadbDatabase", "mariadb_database"}, {"mariadbConf", "mariadb_conf"}}, true, nil, nil},
	"mongodb": {"Mongo", [][2]string{{"mongoConf", "mongo_conf"}, {"mongoInitdbRootUsername", "mongo_initdb_root_username"},
		{"mongoInitdbRootPassword", "mongo_initdb_root_password"}, {"mongoInitdbDatabase", "mongo_initdb_database"}},
		true, [][2]string{secureModes[0], secureModes[1], secureModes[2], secureModes[4]}, "Choose the SSL verification mode for MongoDB connections"},
	"clickhouse": {"Clickhouse", [][2]string{{"clickhouseAdminUser", "clickhouse_admin_user"}, {"clickhouseAdminPassword", "clickhouse_admin_password"}}, false, nil, nil},
	"influxdb": {"InfluxDB", [][2]string{{"influxdbAdminUser", "influxdb_admin_user"}, {"influxdbAdminPassword", "influxdb_admin_password"},
		{"influxdbAdminToken", "influxdb_admin_token"}, {"influxdbOrg", "influxdb_org"}, {"influxdbBucket", "influxdb_bucket"}}, false, nil, nil},
}

var commonDatabaseFields = [][2]string{
	{"name", "name"}, {"description", "description"}, {"image", "image"}, {"portsMappings", "ports_mappings"}, {"isPublic", "is_public"}, {"publicPort", "public_port"},
	{"publicPortTimeout", "public_port_timeout"}, {"isLogDrainEnabled", "is_log_drain_enabled"}, {"customDockerRunOptions", "custom_docker_run_options"},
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

func databaseGeneralProps(p *Page) (inertia.Props, error) {
	kind := strings.TrimPrefix(p.Record.Model.Type, "standalone_")
	form, known := databaseForms[kind]
	if !known {
		return nil, Unported("Go does not show the settings of this database type yet")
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
	values := inertia.Props{}
	for _, field := range append(commonDatabaseFields[:len(commonDatabaseFields):len(commonDatabaseFields)], form.fields...) {
		value, hidden := hiddenValue(field[1])
		if reveal || !hidden {
			value = p.Record.Get(field[1])
		}
		values = append(values, inertia.Prop{Name: field[0], Value: value})
	}
	connection, err := p.connection(form, reveal)
	if err != nil {
		return nil, err
	}
	scripts, volume := any(nil), any(nil)
	if kind == "postgresql" && reveal {
		scripts = p.initScripts()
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
		"canSave", update,
		"hidden", !reveal,
		"startedAt", p.Record.Raw("started_at") != nil,
		"serverMissing", host == nil,
		"values", values,
		"redis", nil,
		"connection", connection,
		"initScripts", scripts,
		"anonymousDataVolume", volume,
		"sqlite", nil,
		"details", details,
		"proxyLogs", logs,
		"urls", inertia.P("save", url("save"), "public", url("public"), "logDrain", url("log-drain"), "ssl", url("ssl"), "regenerateSsl", url("ssl.regenerate"),
			"initScriptAdd", url("init-scripts.add"), "initScriptSave", url("init-scripts.save"), "initScriptDelete", url("init-scripts.delete"),
			"sqliteConnect", url("sqlite.connect"), "sqliteUnlink", url("sqlite.unlink"), "keepDataVolume", url("keep-data-volume"))), nil
}

func (p *Page) connection(form databaseForm, reveal bool) (inertia.Props, error) {
	internal, public, ssl := any(nil), any(nil), any(nil)
	if reveal {
		// The user can change this database in its own team, which is not always the team of the session.
		principal := access.Member(p.User.ID, p.TeamID, "owner", nil)
		principal.Sensitive = true
		urls, err := apidatabases.ConnectionURLs(p, p.Unit.DB, principal, p.Record.UUID())
		if err != nil {
			return nil, err
		}
		if urls == nil {
			return nil, Unported("the connection URLs need more access")
		}
		internal, public = urls.Internal, urls.External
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
		for _, mode := range form.modes {
			modes = append(modes, inertia.P("value", mode[0], "label", mode[1]))
		}
		ssl = inertia.P("enabled", apiwrite.Bool(p.Record.Raw("enable_ssl")), "mode", p.Record.Get("ssl_mode"), "modeOptions", modes, "modeHelper", form.helper,
			"validUntil", until, "validUntilState", state)
	}
	status, err := p.status()
	return inertia.P("label", form.label, "credentialLocked", false, "internalUrl", internal, "publicUrl", public,
		"showPublicUrlPlaceholder", !form.ssl, "isExited", strings.Contains(status, "exited"), "ssl", ssl), err
}

func (p *Page) initScripts() []inertia.Props {
	out := []inertia.Props{}
	list, _ := p.Record.Get("init_scripts").([]any)
	for _, item := range list {
		script, _ := item.(*apiwrite.Map)
		if script == nil {
			continue
		}
		out = append(out, inertia.P("index", apiwrite.Int(script.Get("index")), "filename", apiwrite.String(script.Get("filename")), "content", apiwrite.String(script.Get("content"))))
	}
	return out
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
