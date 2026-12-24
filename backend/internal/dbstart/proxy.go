package dbstart

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/dockerconf"
	"app/internal/handoff"
	"app/internal/remote"
	"app/internal/stopping"
)

// Public is a database that nginx can publish on a port of its server: a standalone database or a ServiceDatabase.
type Public struct {
	*apiwrite.Record
	kind      string // standalone-redis
	container string
	network   string
	server    *stopping.Server
	team      int64
}

// Public gives the proxy settings of a standalone database.
func (db *Database) Public() *Public {
	return &Public{Record: db.Record, kind: "standalone-" + db.engine, container: db.UUID(), network: db.network, server: db.server, team: db.team}
}

// LoadServiceDatabase reads a database of a service for its proxy.
func LoadServiceDatabase(ctx context.Context, d Deps, id int64) (*Public, error) {
	p := &Public{}
	var server sql.NullInt64
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		rows, err := u.List("service_database", "id", "id=$1", id)
		if err != nil || len(rows) == 0 {
			return errors.Join(err, ErrMissing)
		}
		p.Record = rows[0]
		err = u.Tx.QueryRowContext(ctx, `SELECT s.uuid, p.team_id, coalesce(d.server_id, w.server_id) FROM services s
 JOIN environments e ON e.id=s.environment_id JOIN projects p ON p.id=e.project_id
 LEFT JOIN standalone_dockers d ON d.id=s.destination_id AND s.destination_type='App\Models\StandaloneDocker'
 LEFT JOIN swarm_dockers w ON w.id=s.destination_id AND s.destination_type='App\Models\SwarmDocker'
 WHERE s.id=$1 AND s.deleted_at IS NULL`, p.Raw("service_id")).Scan(&p.network, &p.team, &server)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("the database has no service")
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	p.container = p.Text("name") + "-" + p.network
	if p.kind = "standalone-" + p.Text("custom_type"); php.Blank(p.Text("custom_type")) {
		p.kind = compose.DatabaseTypeOfImage(p.Text("image"))
	}
	if server.Valid {
		p.server, err = stopping.LoadServer(ctx, d.DB, server.Int64, false)
	}
	if err == nil && p.server == nil {
		err = errNoServer
	}
	return p, err
}

func (p *Public) port() (int, error) {
	switch p.kind {
	case "standalone-mariadb", "standalone-mysql":
		return 3306, nil
	case "standalone-postgresql", "standalone-supabase/postgres":
		return 5432, nil
	case "standalone-redis", "standalone-keydb", "standalone-dragonfly":
		if apiwrite.Bool(p.Raw("enable_ssl")) {
			return 6380, nil
		}
		return 6379, nil
	case "standalone-clickhouse":
		return 9000, nil
	case "standalone-influxdb":
		return 8086, nil
	case "standalone-cassandra":
		return 9042, nil
	case "standalone-mongodb":
		return 27017, nil
	}
	return 0, errors.New("Unsupported database type: " + p.kind)
}

// StartProxy is StartDatabaseProxy: it runs nginx in front of a public database. When the port is in use, it makes the
// database private and tells the team.
func (d Deps) StartProxy(ctx context.Context, p *Public) error {
	if p.Raw("public_port") == nil {
		return nil
	}
	if p.Model.Type == "service_database" && !apiwrite.PatternOf("CONTAINER_NAME_PATTERN").Match(p.container) {
		return errors.New("The database name is not a valid container name.")
	}
	upstream, err := p.port()
	if err != nil {
		return err
	}
	server := p.server.Server.Server
	if dockerconf.Dev() && server.IP == "coolify-testing-host" {
		return ErrRunInPHP // Its containers run on the Docker of the development host, with other paths.
	}
	out, err := d.Remote.Run(ctx, server, []string{"docker network inspect " + remote.Quote(p.network) + " --format '{{.EnableIPv6}}'"}, remote.Opts{IgnoreErrors: true})
	if err != nil {
		return err
	}
	name := p.UUID() + "-proxy"
	dir := databaseDirectory + p.UUID() + "/proxy"
	docker := "docker compose --project-directory " + dir + " -f " + dir + "/docker-compose.yaml"
	_, err = d.Remote.Run(ctx, server, []string{
		"mkdir -p " + dir,
		writeFile(dir+"/nginx.conf", p.nginx(upstream, php.TrimSpace(out.Text) == "true")),
		writeFile(dir+"/docker-compose.yaml", p.proxyCompose(name, dir)),
		docker + " pull",
		// After the pull, so a failed pull keeps the old proxy.
		stopping.RemoveCommand(name),
		docker + " up -d",
	}, remote.Opts{})
	if err == nil || ctx.Err() != nil || !portInUse(err.Error()) {
		return err
	}
	if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		if err := p.Set("is_public", false); err != nil {
			return err
		}
		return u.Save(p.Record)
	}); err != nil {
		return err
	}
	return d.Notify(ctx, p.team, `Container\ContainerRestarted`, handoff.Args{
		"name":   "TCP Proxy for " + p.Text("name") + " database has been disabled due to error: " + err.Error(),
		"server": handoff.Model("Server", server.ID),
	})
}

func portInUse(message string) bool {
	return strings.Contains(message, "port is already allocated") || strings.Contains(message, "address already in use") || strings.Contains(message, "Bind for")
}

func (p *Public) nginx(upstream int, ipv6 bool) string {
	port := apiwrite.Int(p.Raw("public_port"))
	listen := fmt.Sprintf("listen %d;", port)
	if ipv6 {
		// Docker publishes the port on [::] too.
		listen += fmt.Sprintf("\n        listen [::]:%d;", port)
	}
	timeout := apiwrite.Int(p.Raw("public_port_timeout"))
	if timeout < 1 {
		timeout = 3600
	}
	// nginx resolves a variable upstream again, so the proxy follows a restarted database. A fixed worker count does not
	// use up fs.aio-max-nr of a large host.
	return fmt.Sprintf(`user  nginx;
worker_processes  2;

error_log  /var/log/nginx/error.log;

events {
    worker_connections  1024;
}
stream {
   resolver 127.0.0.11 valid=10s;
   server {
        %s
        set $upstream %s:%d;
        proxy_pass $upstream;
        proxy_timeout %ds;
   }
}`, listen, p.container, upstream, timeout)
}

func (p *Public) proxyCompose(name, dir string) string {
	port := strconv.FormatInt(apiwrite.Int(p.Raw("public_port")), 10)
	return yaml.Dump(php.Map(
		"services", php.Map(name, php.Map(
			"image", "nginx:stable-alpine",
			"container_name", name,
			"restart", "unless-stopped",
			"labels", php.Map("coolify.databaseProxyConfigVersion", "3"),
			"ports", php.Strings(port+":"+port),
			"networks", php.Strings(p.network),
			"volumes", php.List(php.Map("type", "bind", "source", dir+"/nginx.conf", "target", "/etc/nginx/nginx.conf")),
			"healthcheck", php.Map("test", php.Strings("CMD", "stat", "/etc/nginx/nginx.conf"), "interval", "5s", "timeout", "5s", "retries", 3, "start_period", "1s"),
		)),
		"networks", php.Map(p.network, dockerconf.ExternalNetwork(p.network)),
	), yaml.Options{Inline: 4, Indent: 2})
}
