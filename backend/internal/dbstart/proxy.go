package dbstart

import (
	"errors"
	"fmt"
	"strings"
)

// proxy records the separate StartDatabaseProxy job after the database starts.
func (p *plan) proxy() error {
	if p.db["is_public"] != true || p.db["public_port"] == nil {
		return nil
	}
	port, ok := p.db["public_port"].(int)
	if !ok || port < 1 || port > 65535 {
		return errors.New("invalid database proxy port")
	}
	upstream := p.upstreamPort()
	if upstream == 0 {
		return errors.New("unsupported database proxy type")
	}
	timeout, _ := p.db["public_port_timeout"].(int)
	if timeout < 1 {
		timeout = 3600
	}
	inspect := p.batch("docker network inspect " + shellQuote(p.network) + " --format '{{.EnableIPv6}}'")
	ipv6 := inspect.ExitCode == 0 && strings.TrimSpace(inspect.Stdout) == "true"

	dir := p.dir + "/proxy"
	name := p.uuid + "-proxy"
	compose := "docker compose --project-directory " + dir + " -f " + dir + "/docker-compose.yaml"
	p.commands = []string{"mkdir -p " + dir}
	p.write(dir+"/nginx.conf", proxyConfig(p.uuid, port, upstream, timeout, ipv6))
	p.write(dir+"/docker-compose.yaml", proxyCompose(name, p.network, dir, port))
	// Pull first so a pull failure leaves the old proxy running.
	p.commands = append(p.commands, compose+" pull", removeProxy(name), compose+" up -d")
	reply := p.batch(p.commands...)
	if reply.ExitCode != 0 {
		// StartDatabaseProxy handles a port conflict locally and stops retrying.
		for _, message := range []string{"port is already allocated", "address already in use", "Bind for"} {
			if strings.Contains(reply.Stderr, message) {
				return nil
			}
		}
		return errors.New("RuntimeException: " + strings.TrimSpace(reply.Stderr))
	}
	return nil
}

func (p *plan) upstreamPort() int {
	switch p.kind {
	case "mysql", "mariadb":
		return 3306
	case "postgresql":
		return 5432
	case "redis", "keydb", "dragonfly":
		if p.tls {
			return 6380
		}
		return 6379
	case "clickhouse":
		return 9000
	case "mongodb":
		return 27017
	case "influxdb":
		return 8086
	}
	return 0
}

func proxyConfig(host string, port, upstream, timeout int, ipv6 bool) string {
	listen := fmt.Sprintf("listen %d;", port)
	if ipv6 {
		listen += fmt.Sprintf("\n        listen [::]:%d;", port)
	}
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
}`, listen, host, upstream, timeout)
}

// Match the two-space indentation and inline depth of StartDatabaseProxy.
func proxyCompose(name, network, dir string, port int) string {
	return fmt.Sprintf(`services:
  %[1]s:
    image: 'nginx:stable-alpine'
    container_name: %[1]s
    restart: unless-stopped
    labels:
      coolify.databaseProxyConfigVersion: '3'
    ports:
      - '%[4]d:%[4]d'
    networks:
      - %[2]s
    volumes:
      - { type: bind, source: %[3]s/nginx.conf, target: /etc/nginx/nginx.conf }
    healthcheck:
      test: [CMD, stat, /etc/nginx/nginx.conf]
      interval: 5s
      timeout: 5s
      retries: 3
      start_period: 1s
networks:
  %[2]s:
    external: true
    name: %[2]s
    attachable: true
`, yamlString(name), yamlString(network), dir, port)
}

// Preserve dockerRemoveCommand's handling of an already absent proxy.
func removeProxy(name string) string {
	script := `{ errors=$({ docker rm -f ` + shellQuote(name) + `; } 2>&1 1>&3 3>&-); exit_code=$?; } 3>&1; if [ "$exit_code" -ne 0 ] && [ -n "$errors" ] && ! printf '%s\n' "$errors" | grep -Ev 'No such container:' | grep -q .; then exit 0; fi; if [ -z "$errors" ]; then exit $exit_code; fi; if [ "$exit_code" -ne 0 ]; then printf '%s\n' "$errors" >&2; else printf '%s\n' "$errors"; fi; exit $exit_code`
	return "bash -c " + shellQuote(script)
}
