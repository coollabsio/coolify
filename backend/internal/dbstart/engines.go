package dbstart

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/dbstart/certs"
	"app/internal/remote"
)

var (
	configPort    = regexp.MustCompile(`(?im)^\s*port\s*[=:\s]\s*["']?(\d+)`)
	requirePass   = regexp.MustCompile(`(?m)^[ \t]*requirepass[ \t]+\S`)
	oldRedisCLI   = regexp.MustCompile(`(^|/)redis:([0-5]|6\.[01])\b`)
	supabaseImage = regexp.MustCompile(`(^|/)supabase/postgres(:|@|$)`)
)

// portArguments is healthCheckPortArguments().
func portArguments(conf, option string) []string {
	ports := configPort.FindAllStringSubmatch(conf, -1)
	if len(ports) == 0 {
		return nil
	}
	return []string{option, ports[len(ports)-1][1]}
}

// certificateMount is the directory of the certificate in the container. It is empty for an engine without TLS.
func (db *Database) certificateMount() string {
	switch db.engine {
	case "postgresql":
		return "/var/lib/postgresql/certs"
	case "mysql", "mariadb":
		return "/etc/mysql/certs"
	case "mongodb":
		return "/etc/mongo/certs"
	case "redis", "keydb", "dragonfly":
		return "/etc/" + db.engine + "/certs"
	}
	return ""
}

// configure sets the environment, the command and the health check of the engine, and adds the commands that write its
// configuration files.
func (s *start) configure(u *apiwrite.Unit, variables []variable) error {
	switch s.engine {
	case "postgresql":
		return s.postgresql(u, variables)
	case "redis":
		return s.redis(u, variables)
	}
	s.list(variables)
	switch s.engine {
	case "mysql":
		s.mysql(variables)
	case "mariadb":
		s.mariadb(variables)
	case "mongodb":
		s.mongodb(variables)
	case "keydb":
		s.keydb(variables)
	case "dragonfly":
		s.dragonfly(variables)
	case "clickhouse":
		s.clickhouse(variables)
	case "influxdb":
		s.influxdb()
	case "sqlite":
		s.env.fallback("SQLITE_DATABASES", s.Text("sqlite_databases"))
		s.health = []string{"CMD", "healthcheck.sh"}
	}
	s.env.coolify(s.Database)
	return nil
}

func (s *start) list(variables []variable) {
	for _, v := range variables {
		s.env.add(v.key, v.listed())
	}
}

// fallbacks adds the columns that the user did not override, as KEY, column pairs.
func (s *start) fallbacks(pairs ...string) {
	for pair := range slices.Chunk(pairs, 2) {
		s.env.fallback(pair[0], s.Text(pair[1]))
	}
}

// used gives the value of the last variable with the key, or the column.
func (s *start) used(variables []variable, key, column string, value func(variable) string) string {
	for _, v := range slices.Backward(variables) {
		if v.key == key {
			return value(v)
		}
	}
	return s.Text(column)
}

func bind(source, target string) any {
	return php.Map("type", "bind", "source", source, "target", target, "read_only", true)
}

func (s *start) bindCA(name string) {
	if s.tls {
		s.binds = append(s.binds, bind(certs.CAFile, s.certificateMount()+"/"+name))
	}
}

// config writes a configuration file and mounts it. The container user must read it, also with a strict umask.
func (s *start) config(name, target, content string) {
	path := s.directory() + "/" + name
	s.add(writeFile(path, content), "chmod 644 "+path)
	s.binds = append(s.binds, bind(path, target))
}

// ownCertificates gives the certificate to a user that only the image knows.
func (s *start) ownCertificates(user string, files ...string) {
	if !s.tls {
		return
	}
	command := "docker compose -f " + s.composeFile() + " run --rm --no-deps --user root --entrypoint chown " + s.UUID() + " " + user + ":" + user
	for _, file := range files {
		command += " " + s.certificateMount() + "/" + file
	}
	s.afterPull = append(s.afterPull, command+" < /dev/null")
}

func (s *start) postgresql(u *apiwrite.Unit, variables []variable) error {
	s.list(variables)
	user := s.used(variables, "POSTGRES_USER", "postgres_user", variable.inFile)
	database := s.used(variables, "POSTGRES_DB", "postgres_db", variable.inFile)
	password := s.used(variables, "POSTGRES_PASSWORD", "postgres_password", variable.listed)
	s.fallbacks("POSTGRES_USER", "postgres_user", "PGUSER", "postgres_user", "POSTGRES_PASSWORD", "postgres_password")
	s.env.fallback("PGPASSWORD", password)
	s.fallbacks("POSTGRES_DB", "postgres_db")
	for _, column := range []string{"postgres_initdb_args", "postgres_host_auth_method"} {
		if value := s.Text(column); !php.Blank(value) {
			s.env.fallback(strings.ToUpper(column), value)
		}
	}
	s.env.coolify(s.Database)

	scripts := s.directory() + "/docker-entrypoint-initdb.d"
	s.add("find " + scripts + " -mindepth 1 -maxdepth 1 -exec rm -rf {} + 2>/dev/null || true")
	list, _ := s.Get("init_scripts").([]any)
	for _, script := range list {
		script, _ := script.(*apiwrite.Map)
		if script == nil {
			script = apiwrite.M()
		}
		// basename() keeps a stored name with a path inside the directory.
		path := scripts + "/" + basename(apiwrite.String(script.Get("filename")))
		s.add(writeFile(remote.Quote(path), apiwrite.String(script.Get("content"))), "chmod 644 "+remote.Quote(path))
		s.binds = append(s.binds, bind(path, "/docker-entrypoint-initdb.d/"+basename(path)))
	}

	supabase := supabaseImage.MatchString(s.Text("image"))
	command := []string{"postgres"}
	conf := s.Text("postgres_conf")
	if php.Blank(conf) {
		s.add("rm -f " + s.directory() + "/custom-postgres.conf")
	} else {
		if !strings.Contains(conf, "listen_addresses") {
			conf += "\nlisten_addresses = '*'"
			if err := s.Set("postgres_conf", conf); err != nil {
				return err
			}
			if err := u.Save(s.Record); err != nil {
				return err
			}
		}
		const target = "/etc/postgresql/postgresql.conf"
		s.config("custom-postgres.conf", target, conf)
		command = append(command, "-c", "config_file="+target)
	}
	if s.tls {
		mount := s.certificateMount()
		command = append(command, "-c", "ssl=on", "-c", "ssl_cert_file="+mount+"/server.crt", "-c", "ssl_key_file="+mount+"/server.key")
	}
	if len(command) > 1 {
		if php.Blank(conf) && supabase {
			// The image keeps its configuration there, and this command replaces the command of the image.
			command = slices.Insert(command, 1, "-D", "/etc/postgresql")
		}
		s.command = php.Strings(command...)
	}
	s.ownCertificates("postgres", "server.key", "server.crt")

	s.health = []string{"CMD", "psql"}
	if supabase {
		s.health = append(s.health, "-h", "127.0.0.1")
	}
	s.health = append(append(s.health, portArguments(conf, "-p")...), "-U", user, "-d", database, "-c", "SELECT 1")
	return nil
}

func basename(path string) string {
	path = strings.TrimRight(path, "/")
	return path[strings.LastIndexByte(path, '/')+1:]
}

func (s *start) mysql(variables []variable) {
	s.fallbacks("MYSQL_ROOT_PASSWORD", "mysql_root_password", "MYSQL_DATABASE", "mysql_database", "MYSQL_USER", "mysql_user", "MYSQL_PASSWORD", "mysql_password")
	password := s.used(variables, "MYSQL_ROOT_PASSWORD", "mysql_root_password", variable.inFile)
	s.health = []string{"CMD", "mysqladmin", "ping", "-h", "localhost", "-u", "root", "-p" + password}
	s.mysqlFiles()
}

func (s *start) mariadb(variables []variable) {
	s.env = nil
	for _, v := range variables {
		value := ""
		if !v.null {
			value = v.listed()
		}
		s.env.add(v.key, value)
	}
	s.fallbacks("MARIADB_ROOT_PASSWORD", "mariadb_root_password", "MARIADB_DATABASE", "mariadb_database", "MARIADB_USER", "mariadb_user", "MARIADB_PASSWORD", "mariadb_password")
	s.health = []string{"CMD", "healthcheck.sh", "--connect", "--innodb_initialized"}
	s.mysqlFiles()
}

func (s *start) mysqlFiles() {
	s.bindCA("coolify-ca.crt")
	if s.tls {
		mount := s.certificateMount()
		s.command = php.Strings(s.engine+"d", "--ssl-cert="+mount+"/server.crt", "--ssl-key="+mount+"/server.key", "--ssl-ca="+mount+"/coolify-ca.crt", "--require-secure-transport=1")
	}
	if conf := s.conf(s.engine + "_conf"); conf != "" {
		s.config("custom-config.cnf", "/etc/mysql/conf.d/custom-config.cnf", conf)
	}
	s.ownCertificates("mysql", "server.key", "server.crt")
}

func (s *start) mongodb(variables []variable) {
	s.fallbacks("MONGO_INITDB_ROOT_USERNAME", "mongo_initdb_root_username", "MONGO_INITDB_ROOT_PASSWORD", "mongo_initdb_root_password", "MONGO_INITDB_DATABASE", "mongo_initdb_database")
	literal := func(key, column string) string {
		value := s.used(variables, key, column, func(v variable) string { return v.value })
		return strings.ReplaceAll(php.EncodeJSON(value), `\/`, "/")
	}
	database := literal("MONGO_INITDB_DATABASE", "mongo_initdb_database")
	user, password := literal("MONGO_INITDB_ROOT_USERNAME", "mongo_initdb_root_username"), literal("MONGO_INITDB_ROOT_PASSWORD", "mongo_initdb_root_password")

	command := []string{"mongod"}
	s.command = "mongod"
	conf := s.conf("mongo_conf")
	if conf != "" {
		s.config("mongod.conf", "/etc/mongo/mongod.conf", conf)
		command = append(command, "--config", "/etc/mongo/mongod.conf")
		s.command = php.Strings(command...)
	}

	directory := s.directory() + "/docker-entrypoint-initdb.d"
	file := directory + "/01-default-database.js"
	s.add("mkdir -p "+directory,
		writeFile(file, "db = db.getSiblingDB("+database+");db.createCollection('init_collection');db.createUser({user: "+user+", pwd: "+password+`, roles: [{role:"readWrite",db:`+database+"}]});"),
		"chmod 755 "+directory, "chmod 644 "+file)
	s.binds = append(s.binds, bind(directory, "/docker-entrypoint-initdb.d"))
	s.bindCA("ca.pem")

	mode := s.Text("ssl_mode")
	if s.tls {
		switch mode {
		case "allow", "prefer", "require":
			command = append(command, "--tlsMode="+mode+"TLS", "--tlsAllowConnectionsWithoutCertificates", "--tlsAllowInvalidHostnames")
		case "verify-full":
			command = append(command, "--tlsMode=requireTLS", "--tlsAllowInvalidHostnames")
		}
		s.command = php.Strings(append(command, "--tlsCAFile", "/etc/mongo/certs/ca.pem", "--tlsCertificateKeyFile", "/etc/mongo/certs/server.pem")...)
	}
	s.ownCertificates("mongodb", "server.pem")
	s.health = []string{"CMD-SHELL", "if command -v mongosh >/dev/null 2>&1; then " + s.mongoProbe("mongosh", conf, mode) + "; else " + s.mongoProbe("mongo", conf, mode) + "; fi"}
}

// mongoProbe is the health check for one shell. Images before MongoDB 5 have only the old one, mongo.
func (s *start) mongoProbe(shell, conf, mode string) string {
	arguments := append([]string{shell, "--quiet", "--host", s.UUID()}, portArguments(conf, "--port")...)
	if s.tls {
		option, key := "--tls", "--tlsCertificateKeyFile"
		if shell == "mongo" {
			option, key = "--ssl", "--sslPEMKeyFile"
		}
		arguments = append(arguments, option, option+"CAFile", "/etc/mongo/certs/ca.pem")
		if mode == "verify-full" {
			arguments = append(arguments, key, "/etc/mongo/certs/server.pem")
		}
	}
	arguments = append(arguments, "--eval", "quit(db.adminCommand({ ping: 1 }).ok === 1 ? 0 : 1)")
	for i, argument := range arguments {
		arguments[i] = remote.Quote(argument)
	}
	return strings.Join(arguments, " ")
}

func (s *start) clickhouse(variables []variable) {
	s.fallbacks("CLICKHOUSE_USER", "clickhouse_admin_user", "CLICKHOUSE_PASSWORD", "clickhouse_admin_password", "CLICKHOUSE_DB", "clickhouse_db")
	s.health = []string{"CMD", "clickhouse-client",
		"--user", s.used(variables, "CLICKHOUSE_USER", "clickhouse_admin_user", variable.inFile),
		"--password", s.used(variables, "CLICKHOUSE_PASSWORD", "clickhouse_admin_password", variable.inFile), "--query", "SELECT 1"}
}

func (s *start) influxdb() {
	const prefix = "DOCKER_INFLUXDB_INIT_"
	s.env.fallback(prefix+"MODE", "setup")
	s.fallbacks(prefix+"USERNAME", "influxdb_admin_user", prefix+"PASSWORD", "influxdb_admin_password", prefix+"ORG", "influxdb_org",
		prefix+"BUCKET", "influxdb_bucket", prefix+"ADMIN_TOKEN", "influxdb_admin_token")
	s.health = []string{"CMD", "influx", "ping", "--host", "http://127.0.0.1:8086"}
}
