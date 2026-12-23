// Package dbstart records database start plans on a fake transport only.
// It has no connection to a database server, Docker, the host or SSH.
package dbstart

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"app/internal/golden"
)

type plan struct {
	db                              map[string]any
	kind, uuid, image, dir, network string
	tls, nonRoot                    bool
	transport                       *golden.Transport
	host, user                      string
	env, health, afterPull          []string
	command                         any      // string or []string; nil when absent
	volumes                         []string // persistent mounts as "volume-name:/target"
	binds                           []bind
	commands                        []string
}
type bind struct {
	source, target string
	readOnly       bool
}

func (p *plan) value(key string) string { v, _ := p.db[key].(string); return v }

var configPort = regexp.MustCompile(`(?im)^\s*port\s*[=:\s]\s*["']?(\d+)`)
var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// Start uses fixture state only. The caller compares the result with PHP.
func Start(fixture map[string]any) golden.Transcript {
	t := golden.NewTransport(fixture)
	db, _ := fixture["database"].(map[string]any)
	server, _ := fixture["server"].(map[string]any)
	destination, _ := fixture["destination"].(map[string]any)
	p := plan{db: db, transport: t}
	p.kind, p.uuid, p.image = p.value("type"), p.value("uuid"), p.value("image")
	p.dir = "/data/coolify/databases/" + p.uuid
	p.tls = db["enable_ssl"] == true
	p.host, _ = server["name"].(string)
	p.user, _ = server["user"].(string)
	if p.user == "" {
		p.user = "root"
	}
	p.nonRoot = p.user != "root"
	p.network, _ = destination["network"].(string)
	if p.network == "" {
		p.network = "coolify"
	}
	if fixture["operation"] != "database.start" || !identifier.MatchString(p.uuid) || !identifier.MatchString(p.network) || !identifier.MatchString(p.user) || p.image == "" || p.host == "" {
		return t.Transcript(errors.New("invalid database start fixture"))
	}
	err := p.start(fixture)
	return t.Transcript(err)
}

func (p *plan) start(fixture map[string]any) error {
	if p.kind == "clickhouse" {
		if err := p.inspectClickhouse(); err != nil {
			return err
		}
	}
	p.commands = []string{"echo 'Starting database.'"}
	if p.kind != "clickhouse" {
		p.commands = append(p.commands, "echo 'Creating directories.'")
	}
	if !p.nonRoot {
		p.commands = append(p.commands, "mkdir -p /data/coolify && chmod 700 /data/coolify || true")
	}
	p.commands = append(p.commands, "mkdir -p "+p.dir)
	if p.kind == "postgresql" {
		p.commands = append(p.commands, "mkdir -p "+p.dir+"/docker-entrypoint-initdb.d/")
	}
	if p.kind != "clickhouse" {
		p.commands = append(p.commands, "echo 'Directories created successfully.'")
		if p.tls {
			if err := p.prepareTLS(); err != nil {
				return err
			}
		} else {
			p.commands = append(p.commands, "rm -rf "+p.dir+"/ssl")
		}
	}
	switch p.kind {
	case "redis", "keydb", "dragonfly":
		p.kv()
	case "postgresql":
		p.postgres()
	case "mysql", "mariadb":
		p.mysqlFamily()
	case "clickhouse":
		p.clickhouse()
	case "mongodb":
		p.mongo()
	default:
		return errors.New("unsupported database engine")
	}
	composePath := p.dir + "/docker-compose.yml"
	p.write(composePath, p.compose(fixture))
	readme := p.dir + "/README.md"
	p.transport.WriteFile(p.host, readme, fmt.Sprintf("Resource name: %s\nLatest Deployment Date: %s\n", p.value("name"), p.transport.Now.UTC().Format("2006-01-02 15:04:05")))
	pull := "docker compose -f " + composePath + " pull"
	if p.nonRoot {
		pull = `DOCKER_CONTEXT=default DOCKER_CONFIG="$(find "$HOME/.docker/config.json" -maxdepth 0 -exec dirname {} \; 2>/dev/null)" ` + pull
	}
	p.commands = append(p.commands, "echo '<file "+readme+">' | tee "+readme+" > /dev/null", "echo "+shellQuote("Pulling "+p.image+" image."), pull)
	p.commands = append(p.commands, p.afterPull...)
	p.commands = append(p.commands, "docker stop --time=30 "+p.uuid+" 2>/dev/null || true", "docker rm -f "+p.uuid+" 2>/dev/null || true", "docker compose -f "+composePath+" up -d", "echo 'Database started.'")
	if reply := p.batch(p.commands...); reply.ExitCode != 0 {
		return errors.New("database start failed")
	}
	// DatabaseStartJob refreshes status on a best-effort basis.
	p.batch("docker container inspect " + shellQuote(p.uuid) + " --format '{{json .}}'")
	return p.proxy()
}

func shellQuote(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

func (p *plan) write(path, content string) {
	p.transport.WriteFile(p.host, path, content)
	p.commands = append(p.commands, "echo '<file "+path+">' | base64 -d | tee "+path+" > /dev/null")
}

func (p *plan) writeConfig(path, target, content string) {
	p.write(path, content)
	p.commands = append(p.commands, "chmod 644 "+path)
	p.binds = append(p.binds, bind{path, target, true})
}

// The image defines the service user. Change ownership after pulling that image.
func (p *plan) certOwner(user, paths string) {
	p.afterPull = append(p.afterPull, "docker compose -f "+p.dir+"/docker-compose.yml run --rm --no-deps --user root --entrypoint chown "+p.uuid+" "+user+":"+user+" "+paths+" < /dev/null")
}

func (p *plan) batch(lines ...string) golden.Reply {
	if p.nonRoot {
		for i, line := range lines {
			lines[i] = p.sudo(line)
		}
	}
	return p.transport.Call(golden.Call{Via: "batch", Host: p.host, Script: strings.Join(lines, "\n")})
}

// Mirror parseCommandsByLineForSudo for the lines emitted by this planner.
func (p *plan) sudo(line string) string {
	if strings.HasPrefix(line, "sh -c ") {
		return "sudo bash -c " + shellQuote(line)
	}
	if dir, ok := strings.CutPrefix(line, "mkdir -p "); ok && strings.HasPrefix(dir, "/data/coolify/") && !strings.Contains(dir, " ") {
		line += fmt.Sprintf(" && find %s -user root -exec chown -h %s:%s {} + && chmod o-rwx %s", dir, p.user, p.user, dir)
	}
	if !strings.HasPrefix(line, "echo ") {
		line = "sudo " + line
	}
	return strings.NewReplacer("$(", "$(sudo ", "||", "|| sudo", "&&", "&& sudo", " | ", " | sudo ").Replace(line)
}
