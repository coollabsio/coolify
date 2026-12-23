package dbstart

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	pgMajor       = regexp.MustCompile(`(?i):(?:pg)?([0-9]+)`)
	supabaseImage = regexp.MustCompile(`(^|/)supabase/postgres(:|@|$)`)
)

func (p *plan) mysqlFamily() {
	p.volumes = append([]string{p.kind + "-data-" + p.uuid + ":/var/lib/mysql"}, p.volumes...)
	for _, key := range []string{"root_password", "database", "user", "password"} {
		field := p.kind + "_" + key
		p.env = append(p.env, strings.ToUpper(field)+"="+p.value(field))
	}
	if p.kind == "mariadb" {
		p.health = []string{"CMD", "healthcheck.sh", "--connect", "--innodb_initialized"}
	} else {
		p.health = []string{"CMD", "mysqladmin", "ping", "-h", "localhost", "-u", "root", "-p" + p.value("mysql_root_password")}
	}
	if p.tls {
		const dir = "/etc/mysql/certs"
		p.binds = append(p.binds, bind{"/data/coolify/ssl/coolify-ca.crt", dir + "/coolify-ca.crt", true})
		p.command = []string{p.kind + "d", "--ssl-cert=" + dir + "/server.crt", "--ssl-key=" + dir + "/server.key", "--ssl-ca=" + dir + "/coolify-ca.crt", "--require-secure-transport=1"}
		p.certOwner("mysql", dir+"/server.key "+dir+"/server.crt")
	}
	if conf := p.value(p.kind + "_conf"); conf != "" && conf != "0" {
		p.writeConfig(p.dir+"/custom-config.cnf", "/etc/mysql/conf.d/custom-config.cnf", conf)
	}
}

func (p *plan) postgres() {
	// Match the creation hook. PostgreSQL 18 moved the mount up a directory.
	mount := "/var/lib/postgresql/data"
	if tag := pgMajor.FindStringSubmatch(p.image); tag != nil {
		if major, _ := strconv.Atoi(tag[1]); major >= 18 {
			mount = "/var/lib/postgresql"
		}
	}
	p.volumes = append([]string{"postgres-data-" + p.uuid + ":" + mount}, p.volumes...)
	user, password, database := p.value("postgres_user"), p.value("postgres_password"), p.value("postgres_db")
	p.env = append(p.env, "POSTGRES_USER="+user, "PGUSER="+user, "POSTGRES_PASSWORD="+password, "PGPASSWORD="+password, "POSTGRES_DB="+database)
	for _, key := range []string{"postgres_initdb_args", "postgres_host_auth_method"} {
		if value := p.value(key); strings.TrimSpace(value) != "" {
			p.env = append(p.env, strings.ToUpper(key)+"="+value)
		}
	}

	conf := p.value("postgres_conf")
	supabase := supabaseImage.MatchString(p.image)
	p.health = []string{"CMD", "psql"}
	if supabase {
		p.health = append(p.health, "-h", "127.0.0.1")
	}
	if ports := configPort.FindAllStringSubmatch(conf, -1); len(ports) > 0 {
		p.health = append(p.health, "-p", ports[len(ports)-1][1])
	}
	p.health = append(p.health, "-U", user, "-d", database, "-c", "SELECT 1")

	p.commands = append(p.commands, "find "+p.dir+"/docker-entrypoint-initdb.d -mindepth 1 -maxdepth 1 -exec rm -rf {} + 2>/dev/null || true")
	path := p.dir + "/custom-postgres.conf"
	cmd := []string{"postgres"}
	if strings.TrimSpace(conf) != "" {
		if !strings.Contains(conf, "listen_addresses") {
			conf += "\nlisten_addresses = '*'"
		}
		const target = "/etc/postgresql/postgresql.conf"
		p.writeConfig(path, target, conf)
		cmd = append(cmd, "-c", "config_file="+target)
	} else {
		p.commands = append(p.commands, "rm -f "+path)
		if p.tls && supabase {
			cmd = append(cmd, "-D", "/etc/postgresql")
		}
	}
	if p.tls {
		const dir = "/var/lib/postgresql/certs"
		cmd = append(cmd, "-c", "ssl=on", "-c", "ssl_cert_file="+dir+"/server.crt", "-c", "ssl_key_file="+dir+"/server.key")
		p.certOwner("postgres", dir+"/server.key "+dir+"/server.crt")
	}
	if len(cmd) > 1 {
		p.command = cmd
	}
}
