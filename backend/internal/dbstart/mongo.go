package dbstart

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Starting with a new data volume would hide the current ClickHouse data.
func (p *plan) inspectClickhouse() error {
	const format = `{{range .Mounts}}{{if eq .Destination "/var/lib/clickhouse"}}{{.Type}} {{.Name}}{{end}}{{end}}`
	reply := p.batch("docker inspect --format " + shellQuote(format) + " " + shellQuote(p.uuid) + " 2>/dev/null || true")
	kind, name, _ := strings.Cut(strings.TrimSpace(reply.Stdout), " ")
	if reply.ExitCode != 0 || kind != "volume" || !identifier.MatchString(name) || name == "clickhouse-data-"+p.uuid {
		return nil
	}
	return fmt.Errorf(`This ClickHouse database keeps its current data in the unnamed Docker volume %s, not in its data volume. A start or restart would use the data volume, and the current data would seem lost. On the database's General page, click "Keep current data" first.`, name)
}

func (p *plan) clickhouse() {
	user := p.value("clickhouse_admin_user")
	password := p.value("clickhouse_admin_password")
	db := p.value("clickhouse_db")
	if _, specified := p.db["clickhouse_db"]; !specified {
		db = "default"
	}
	p.env = []string{"CLICKHOUSE_USER=" + user, "CLICKHOUSE_PASSWORD=" + password, "CLICKHOUSE_DB=" + db}
	p.health = []string{"CMD", "clickhouse-client", "--user", user, "--password", password, "--query", "SELECT 1"}
	p.volumes = []string{"clickhouse-data-" + p.uuid + ":/var/lib/clickhouse"}
}

func (p *plan) mongo() {
	user := p.value("mongo_initdb_root_username")
	password := p.value("mongo_initdb_root_password")
	db := p.value("mongo_initdb_database")
	p.env = []string{"MONGO_INITDB_ROOT_USERNAME=" + user, "MONGO_INITDB_ROOT_PASSWORD=" + password, "MONGO_INITDB_DATABASE=" + db}
	p.volumes = append([]string{"mongodb-configdb-" + p.uuid + ":/data/configdb", "mongodb-db-" + p.uuid + ":/data/db"}, p.volumes...)
	p.command = "mongod"
	args := []string{"mongod"}
	conf := p.value("mongo_conf")
	if conf != "" && conf != "0" {
		p.writeConfig(p.dir+"/mongod.conf", "/etc/mongo/mongod.conf", conf)
		args = append(args, "--config", "/etc/mongo/mongod.conf")
		p.command = args
	}

	initDir := p.dir + "/docker-entrypoint-initdb.d"
	initFile := initDir + "/01-default-database.js"
	p.commands = append(p.commands, "mkdir -p "+initDir)
	p.write(initFile, mongoInit(db, user, password))
	p.commands = append(p.commands, "chmod 755 "+initDir, "chmod 644 "+initFile)
	p.binds = append(p.binds, bind{initDir, "/docker-entrypoint-initdb.d", true})

	mode := p.value("ssl_mode")
	if mode == "" {
		mode = "require"
	}
	if p.tls {
		p.binds = append(p.binds, bind{"/data/coolify/ssl/coolify-ca.crt", "/etc/mongo/certs/ca.pem", true})
		switch mode {
		case "allow", "prefer", "require":
			args = append(args, "--tlsMode="+mode+"TLS", "--tlsAllowConnectionsWithoutCertificates", "--tlsAllowInvalidHostnames")
		case "verify-full":
			args = append(args, "--tlsMode=requireTLS", "--tlsAllowInvalidHostnames")
		}
		p.command = append(args, "--tlsCAFile", "/etc/mongo/certs/ca.pem", "--tlsCertificateKeyFile", "/etc/mongo/certs/server.pem")
		p.certOwner("mongodb", "/etc/mongo/certs/server.pem")
	}
	p.health = []string{"CMD-SHELL", "if command -v mongosh >/dev/null 2>&1; then " + p.mongoProbe("mongosh", conf, mode) + "; else " + p.mongoProbe("mongo", conf, mode) + "; fi"}
}

// Mongo images before version 5 only provide the legacy shell.
func (p *plan) mongoProbe(shell, conf, mode string) string {
	args := []string{shell, "--quiet", "--host", p.uuid}
	if ports := configPort.FindAllStringSubmatch(conf, -1); len(ports) > 0 {
		args = append(args, "--port", ports[len(ports)-1][1])
	}
	if p.tls {
		option, key := "--tls", "--tlsCertificateKeyFile"
		if shell == "mongo" {
			option, key = "--ssl", "--sslPEMKeyFile"
		}
		args = append(args, option, option+"CAFile", "/etc/mongo/certs/ca.pem")
		if mode == "verify-full" {
			args = append(args, key, "/etc/mongo/certs/server.pem")
		}
	}
	args = append(args, "--eval", "quit(db.adminCommand({ ping: 1 }).ok === 1 ? 0 : 1)")
	for i, arg := range args {
		args[i] = shellQuote(arg)
	}
	return strings.Join(args, " ")
}

func mongoInit(db, user, password string) string {
	// JSON string literals keep credentials and names out of the JavaScript syntax.
	name, _ := json.Marshal(db)
	username, _ := json.Marshal(user)
	pwd, _ := json.Marshal(password)
	return fmt.Sprintf(`db = db.getSiblingDB(%[1]s);db.createCollection('init_collection');db.createUser({user: %[2]s, pwd: %[3]s, roles: [{role:"readWrite",db:%[1]s}]});`, name, username, pwd)
}
