// Package nodeengine has the database engines that run on the servers of a cluster: image, credentials, start command, health check,
// configuration file and SSL. It is App\Enums\NodeDatabaseType. SQLite is not here, because no other container could reach it
// (decision 0007).
package nodeengine

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
)

// InitScriptsPath is where PostgreSQL reads the scripts for a new data directory.
const InitScriptsPath = "/docker-entrypoint-initdb.d"

// ClusterCAPath is the CA certificate of the cluster in its applications, which the connection URLs name (decision 0034).
const ClusterCAPath = "/etc/ssl/certs/coolify-ca.crt"

// Credential is an environment variable with a login.
type Credential struct {
	Key, Label string
	Default    string // Empty for a generated password.
	File       bool   // A secret file at /run/secrets/<Key>, which the image reads through <Key>_FILE (decision 0008).
}

// Secret tells that the value is a password.
func (c Credential) Secret() bool { return c.Default == "" }

// Mode is an SSL mode.
type Mode struct{ Value, Title, Label string }

// Engine is one kind of database.
type Engine struct {
	Type, Label, Image string
	Port               int64
	// TLSPort is the port of the connection URL with SSL. It is Port when the engine uses TLS on it.
	TLSPort     int64
	Credentials []Credential
	// Command is the start command, or nil for the one of the image. The shell reads the password from the environment, so that the
	// revision does not store it.
	Command     []string
	Modes       []Mode // Empty when the engine has no SSL modes.
	DefaultMode string
	ConfigPath  string // Of the custom configuration file, or empty.
	InitScripts bool
	// Dumps tells whether Sentinel can dump and restore it (decision 0010). ClickHouse writes a backup only to a disk or with the S3 key.
	Dumps bool
	// DatabaseKey is the credential with the database that a new backup schedule dumps. It is empty when a dump has the whole instance.
	DatabaseKey string

	directory string
	health    string // The command, or empty for the HTTP check of ClickHouse.
}

var redisHealth = "redis-cli ping"

// Engines are in the order of the forms.
var Engines = []*Engine{
	{Type: "postgresql", Label: "PostgreSQL", Image: "postgres:16-alpine", Port: 5432, TLSPort: 5432, directory: "/var/lib/postgresql/data",
		Credentials: []Credential{{"POSTGRES_USER", "Username", "postgres", false}, {"POSTGRES_PASSWORD", "Password", "", true}, {"POSTGRES_DB", "Initial database", "postgres", false}},
		health:      "pg_isready -h 127.0.0.1", ConfigPath: "/etc/postgresql/postgresql.conf", InitScripts: true, Dumps: true, DatabaseKey: "POSTGRES_DB",
		DefaultMode: "require", Modes: []Mode{
			{"allow", "Allow insecure connections", "allow (insecure)"}, {"prefer", "Prefer secure connections", "prefer (secure)"},
			{"require", "Require secure connections", "require (secure)"}, {"verify-ca", "Verify CA certificate", "verify-ca (secure)"},
			{"verify-full", "Verify full certificate", "verify-full (secure)"}}},
	{Type: "mysql", Label: "MySQL", Image: "mysql:8", Port: 3306, TLSPort: 3306, directory: "/var/lib/mysql",
		Credentials: []Credential{{"MYSQL_ROOT_PASSWORD", "Root password", "", true}, {"MYSQL_USER", "Normal user", "mysql", false},
			{"MYSQL_PASSWORD", "Normal user password", "", true}, {"MYSQL_DATABASE", "Initial database", "default", false}},
		health: "mysqladmin ping -h 127.0.0.1", ConfigPath: "/etc/mysql/conf.d/custom-config.cnf", Dumps: true, DatabaseKey: "MYSQL_DATABASE",
		DefaultMode: "REQUIRED", Modes: []Mode{
			{"PREFERRED", "Prefer secure connections", "Prefer (secure)"}, {"REQUIRED", "Require secure connections", "Require (secure)"},
			{"VERIFY_CA", "Verify CA certificate", "Verify CA (secure)"}, {"VERIFY_IDENTITY", "Verify full certificate", "Verify Full (secure)"}}},
	{Type: "mariadb", Label: "MariaDB", Image: "mariadb:11", Port: 3306, TLSPort: 3306, directory: "/var/lib/mysql",
		Credentials: []Credential{{"MARIADB_ROOT_PASSWORD", "Root password", "", true}, {"MARIADB_USER", "Normal user", "mariadb", false},
			{"MARIADB_PASSWORD", "Normal user password", "", true}, {"MARIADB_DATABASE", "Initial database", "default", false}},
		health: "healthcheck.sh --connect --innodb_initialized", ConfigPath: "/etc/mysql/conf.d/custom-config.cnf", Dumps: true, DatabaseKey: "MARIADB_DATABASE"},
	{Type: "mongodb", Label: "MongoDB", Image: "mongo:7", Port: 27017, TLSPort: 27017, directory: "/data/db",
		Credentials: []Credential{{"MONGO_INITDB_ROOT_USERNAME", "Initial username", "root", false}, {"MONGO_INITDB_ROOT_PASSWORD", "Initial password", "", true},
			{"MONGO_INITDB_DATABASE", "Initial database", "default", false}},
		health: "mongosh --quiet --eval 1", ConfigPath: "/etc/mongo/mongod.conf", Dumps: true, DatabaseKey: "MONGO_INITDB_DATABASE",
		DefaultMode: "require", Modes: []Mode{
			{"allow", "Allow insecure connections", "allow (insecure)"}, {"prefer", "Prefer secure connections", "prefer (secure)"},
			{"require", "Require secure connections", "require (secure)"}, {"verify-full", "Verify full certificate", "verify-full (secure)"}}},
	// Redis allows DEBUG from inside the container only: the restore of a dump reloads it with DEBUG RELOAD.
	{Type: "redis", Label: "Redis", Image: "redis:7.2", Port: 6379, TLSPort: 6380, directory: "/data",
		Credentials: []Credential{{"REDIS_USERNAME", "Username", "default", false}, {"REDIS_PASSWORD", "Password", "", false}},
		Command:     []string{"sh", "-c", `exec redis-server --requirepass "$REDIS_PASSWORD" --appendonly yes --enable-debug-command local`},
		health:      redisHealth, ConfigPath: "/usr/local/etc/redis/redis.conf", Dumps: true},
	{Type: "keydb", Label: "KeyDB", Image: "eqalpha/keydb:latest", Port: 6379, TLSPort: 6380, directory: "/data",
		Credentials: []Credential{{"REDIS_PASSWORD", "Password", "", false}},
		Command:     []string{"sh", "-c", `exec keydb-server --requirepass "$REDIS_PASSWORD" --appendonly yes`},
		health:      "keydb-cli ping", ConfigPath: "/etc/keydb/keydb.conf", Dumps: true},
	{Type: "dragonfly", Label: "Dragonfly", Image: "docker.dragonflydb.io/dragonflydb/dragonfly", Port: 6379, TLSPort: 6380, directory: "/data",
		Credentials: []Credential{{"REDIS_PASSWORD", "Password", "", false}},
		Command:     []string{"sh", "-c", `exec dragonfly --requirepass "$REDIS_PASSWORD"`}, health: redisHealth, Dumps: true},
	{Type: "clickhouse", Label: "ClickHouse", Image: "clickhouse/clickhouse-server:25.11", Port: 9000, TLSPort: 9440, directory: "/var/lib/clickhouse",
		Credentials: []Credential{{"CLICKHOUSE_USER", "Username", "default", false}, {"CLICKHOUSE_PASSWORD", "Password", "", false}, {"CLICKHOUSE_DB", "Database", "default", false}}},
}

// HTTPSPort is the port of ClickHouse for HTTP with SSL.
const HTTPSPort = 8443

// Find gives the engine of a type, or nil.
func Find(kind string) *Engine {
	at := slices.IndexFunc(Engines, func(e *Engine) bool { return e.Type == kind })
	if at < 0 {
		return nil
	}
	return Engines[at]
}

var postgresMajor = regexp.MustCompile(`:(?:pg)?([0-9]+)`)

// DataDirectory is the path of the data volume. PostgreSQL 18 and later keep their data one level higher.
func (e *Engine) DataDirectory(image string) string {
	if e.Type == "postgresql" {
		image, _, _ = strings.Cut(image, "@")
		if found := postgresMajor.FindStringSubmatch(image[strings.LastIndex(image, "/")+1:]); found != nil {
			if major, _ := strconv.Atoi(found[1]); major >= 18 {
				return "/var/lib/postgresql"
			}
		}
	}
	return e.directory
}

// HealthCheck has the columns of the workload. The commands need no login, because a health check cannot read variables.
func (e *Engine) HealthCheck() *apiwrite.Map {
	check := apiwrite.M("health_check_type", "cmd", "health_check_command", e.health)
	if e.health == "" {
		check = apiwrite.M("health_check_type", "http", "health_check_host", "localhost", "health_check_port", "8123", "health_check_path", "/ping")
	}
	check.Set("health_check_enabled", true)
	check.Set("health_check_interval", 15)
	check.Set("health_check_timeout", 5)
	check.Set("health_check_retries", 5)
	check.Set("health_check_start_period", 5)
	return check
}

// Mode is the SSL mode to use: the stored one, or the default. It is empty when the engine has no modes.
func (e *Engine) Mode(stored string) string {
	if slices.ContainsFunc(e.Modes, func(m Mode) bool { return m.Value == stored }) {
		return stored
	}
	return e.DefaultMode
}

// BlocksRestore tells whether a container with this command cannot restore a dump.
func (e *Engine) BlocksRestore(command []string) bool {
	return e.Type == "redis" && !strings.Contains(strings.Join(command, " "), "--enable-debug-command")
}

// EarlierCommand tells whether the command is one that Coolify set before, so that Command can replace it.
func (e *Engine) EarlierCommand(command []string) bool {
	return e.Type == "redis" && slices.Equal(command, []string{"sh", "-c", `exec redis-server --requirepass "$REDIS_PASSWORD" --appendonly yes`})
}

// URL is the connection URL for applications of the cluster. mode is empty without SSL modes.
func (e *Engine) URL(values map[string]string, host string, ssl bool, mode string) string {
	login := func(user, password string) string { return escape(values[user]) + ":" + escape(values[password]) + "@" }
	port := e.Port
	if ssl {
		port = e.TLSPort
	}
	address := host + ":" + strconv.FormatInt(port, 10)
	mode = e.Mode(mode)
	when := func(condition bool, text string) string {
		if condition {
			return text
		}
		return ""
	}
	switch e.Type {
	case "postgresql":
		return "postgres://" + login("POSTGRES_USER", "POSTGRES_PASSWORD") + address + "/" + escape(values["POSTGRES_DB"]) +
			when(ssl, "?sslmode="+mode+when(mode == "verify-ca" || mode == "verify-full", "&sslrootcert="+ClusterCAPath))
	case "mysql":
		return "mysql://" + login("MYSQL_USER", "MYSQL_PASSWORD") + address + "/" + escape(values["MYSQL_DATABASE"]) +
			when(ssl, "?ssl-mode="+mode+when(mode == "VERIFY_CA" || mode == "VERIFY_IDENTITY", "&ssl-ca="+ClusterCAPath))
	case "mariadb":
		return "mysql://" + login("MARIADB_USER", "MARIADB_PASSWORD") + address + "/" + escape(values["MARIADB_DATABASE"])
	case "mongodb":
		return "mongodb://" + login("MONGO_INITDB_ROOT_USERNAME", "MONGO_INITDB_ROOT_PASSWORD") + address + "/?directConnection=true" +
			when(ssl, "&tls=true&tlsCAFile="+ClusterCAPath)
	case "clickhouse":
		return "clickhouse://" + login("CLICKHOUSE_USER", "CLICKHOUSE_PASSWORD") + address + "/" + escape(values["CLICKHOUSE_DB"]) + when(ssl, "?secure=true")
	}
	return "redis" + when(ssl, "s") + "://" + login("REDIS_USERNAME", "REDIS_PASSWORD") + address + "/0" // KeyDB and Dragonfly have no user.
}

// escape is rawurlencode().
func escape(value string) string { return strings.ReplaceAll(url.QueryEscape(value), "+", "%20") }

func quoted(options []string) string {
	list := make([]string, len(options))
	for i, option := range options {
		list[i] = "'" + strings.ReplaceAll(option, "'", `'\''`) + "'"
	}
	return strings.Join(list, " ")
}

// script tells whether a command is `sh -c <script>`.
func script(command []string) bool {
	return len(command) == 3 && slices.Contains([]string{"sh", "bash", "/bin/sh", "/bin/bash"}, command[0]) && command[1] == "-c"
}

// WithConfigFile is the command that reads the custom configuration file. Redis and KeyDB need the file as the first argument, and it
// decides about appendonly. MySQL and MariaDB read each file in conf.d.
func (e *Engine) WithConfigFile(command []string) []string {
	var program string
	var options []string
	switch e.Type {
	case "postgresql":
		program, options = "postgres", []string{"-c", "config_file=" + e.ConfigPath}
	case "mongodb":
		program, options = "mongod", []string{"--config", e.ConfigPath}
	case "redis":
		program, options = "redis-server", []string{e.ConfigPath}
	case "keydb":
		program, options = "keydb-server", []string{e.ConfigPath}
	default:
		return command
	}
	switch {
	case len(command) == 0:
		return append([]string{program}, options...)
	case script(command):
		text := command[2]
		if at := wordIndex(text, program); at >= 0 {
			end := at + len(program)
			text = text[:end] + " " + quoted(options) + text[end:]
		} else {
			text += " " + quoted(options)
		}
		if e.Type == "redis" || e.Type == "keydb" {
			text = strings.ReplaceAll(text, " --appendonly yes", "")
		}
		return []string{command[0], "-c", text}
	case command[0] == program:
		return slices.Concat([]string{program}, options, command[1:])
	}
	return slices.Concat(command, options)
}

// wordIndex finds the first program name that is not a part of a path, an option or another word.
func wordIndex(text, program string) int {
	for from := 0; ; {
		at := strings.Index(text[from:], program)
		if at < 0 {
			return -1
		}
		at += from
		end := at + len(program)
		before := at == 0 || !strings.ContainsRune("/.-_", rune(text[at-1])) && !alphanumeric(text[at-1])
		if before && (end == len(text) || strings.ContainsRune(" \t\r\n", rune(text[end]))) {
			return at
		}
		from = end
	}
}

func alphanumeric(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

// The secret files of a database with SSL.
const (
	caFile          = "coolify-ca.crt"
	CertificateFile = "coolify-ssl-server.crt"
	keyFile         = "coolify-ssl-server.key"
	PEMFile         = "coolify-ssl-server.pem"

	secrets = "/run/secrets/"
)

// WithSSL is the command with the SSL options.
func (e *Engine) WithSSL(command []string, mode string) []string {
	const certificate, key, ca = secrets + CertificateFile, secrets + keyFile, secrets + caFile
	var program string
	var options []string
	switch e.Type {
	case "postgresql":
		program, options = "postgres", []string{"-c", "ssl=on", "-c", "ssl_cert_file=" + certificate, "-c", "ssl_key_file=" + key}
	case "mysql", "mariadb":
		program = map[string]string{"mysql": "mysqld", "mariadb": "mariadbd"}[e.Type]
		options = []string{"--ssl-cert=" + certificate, "--ssl-key=" + key, "--ssl-ca=" + ca, "--require-secure-transport=1"}
	case "mongodb":
		program = "mongod"
		switch e.Mode(mode) {
		case "allow":
			options = []string{"--tlsMode=allowTLS", "--tlsAllowConnectionsWithoutCertificates"}
		case "prefer":
			options = []string{"--tlsMode=preferTLS", "--tlsAllowConnectionsWithoutCertificates"}
		case "verify-full":
			options = []string{"--tlsMode=requireTLS"}
		default:
			options = []string{"--tlsMode=requireTLS", "--tlsAllowConnectionsWithoutCertificates"}
		}
		options = append(options, "--tlsAllowInvalidHostnames", "--tlsCAFile", ca, "--tlsCertificateKeyFile", secrets+PEMFile)
	case "redis", "keydb":
		program = e.Type + "-server"
		options = []string{"--tls-port", strconv.FormatInt(e.TLSPort, 10), "--tls-cert-file", certificate, "--tls-key-file", key, "--tls-ca-cert-file", ca, "--tls-auth-clients", "optional"}
	case "dragonfly":
		// It has TLS only on its main port, so that one moves. The admin port keeps connections without TLS on the usual port, with the
		// password, for the health check and the dumps. --tls_ca_cert_file would require a client certificate.
		program = "dragonfly"
		options = []string{"--port", strconv.FormatInt(e.TLSPort, 10), "--tls", "--tls_cert_file", certificate, "--tls_key_file", key,
			"--admin_port", strconv.FormatInt(e.Port, 10), "--admin_bind", "0.0.0.0", "--no_tls_on_admin_port"}
	case "clickhouse":
		// The entrypoint gives the arguments after -- to the server as configuration.
		program = "--"
		options = []string{"--tcp_port_secure=" + strconv.FormatInt(e.TLSPort, 10), "--https_port=" + strconv.Itoa(HTTPSPort),
			"--openSSL.server.certificateFile=" + certificate, "--openSSL.server.privateKeyFile=" + key}
	}
	if len(command) == 0 {
		return append([]string{program}, options...)
	}
	if program == "--" && !slices.Contains(command, "--") {
		options = append([]string{"--"}, options...)
	}
	if script(command) {
		return []string{command[0], "-c", command[2] + " " + quoted(options)}
	}
	return slices.Concat(command, options)
}

// WithSSLHealthCheck adds the TLS options to a check that cannot connect without them. Only MongoDB can refuse connections without TLS.
func (e *Engine) WithSSLHealthCheck(command, mode string) string {
	rest, found := strings.CutPrefix(command, "mongosh ")
	if e.Type != "mongodb" || !found {
		return command
	}
	options := "--tls --tlsAllowInvalidHostnames --tlsCAFile " + secrets + caFile
	if e.Mode(mode) == "verify-full" {
		options += " --tlsCertificateKeyFile " + secrets + PEMFile
	}
	return "mongosh " + options + " " + rest
}

// SSLSecrets are the certificate files, with the owner and the mode that the engine accepts for its key. PostgreSQL needs a key of
// root with the group of the server, which is 70 in Alpine images and 999 in the others. ClickHouse runs as 101, the rest as 999.
func (e *Engine) SSLSecrets(certificate, key, ca, image string) map[string]any {
	owned := func(value string, uid, gid, mode int64) *apiwrite.Map {
		return apiwrite.M("value", value, "uid", uid, "gid", gid, "mode", mode)
	}
	out := map[string]any{caFile: ca, CertificateFile: certificate}
	switch e.Type {
	case "mongodb":
		delete(out, CertificateFile)
		out[PEMFile] = owned(strings.TrimRight(certificate, " \t\r\n")+"\n"+key, 999, 999, 0o400)
	case "postgresql":
		group := int64(999)
		if strings.Contains(image, "alpine") {
			group = 70
		}
		out[keyFile] = owned(key, 0, group, 0o640)
	default:
		owner := int64(999)
		if e.Type == "clickhouse" {
			owner = 101
		}
		out[keyFile] = owned(key, owner, owner, 0o400)
	}
	return out
}

// Credential gives the credential with this key.
func (e *Engine) Credential(key string) (Credential, bool) {
	at := slices.IndexFunc(e.Credentials, func(c Credential) bool { return c.Key == key })
	if at < 0 {
		return Credential{}, false
	}
	return e.Credentials[at], true
}

// ConfigHelp explains the custom configuration file on the page.
func (e *Engine) ConfigHelp() string {
	text := map[string]string{
		"postgresql": "PostgreSQL starts with -c config_file, so the file replaces the default configuration. Keep listen_addresses = '*'.",
		"mongodb":    "MongoDB starts with --config.",
		"redis":      "The server reads the file first. Coolify still sets the password and no longer forces appendonly yes.",
	}
	text["keydb"] = text["redis"]
	return "Mounted at " + e.ConfigPath + ". " + cmp.Or(text[e.Type], "The server reads it with its other configuration files.") +
		" Redeploy the database to apply a change. At most 1 MiB."
}
