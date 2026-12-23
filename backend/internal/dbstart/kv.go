package dbstart

import (
	"regexp"
	"strings"
)

var (
	requirePass = regexp.MustCompile(`(?m)^[ \t]*requirepass[ \t]+\S`)
	oldRedisCLI = regexp.MustCompile(`(^|/)redis:([0-5]|6\.[01])\b`)
)

// Redis stores its credentials as environment variables. KeyDB and Dragonfly
// use their own stored password unless REDIS_PASSWORD supplies an override.
func (p *plan) kvPassword() string {
	password := p.value(p.kind + "_password")
	vars, _ := p.db["environment_variables"].([]any)
	defined := false
	for _, variable := range vars {
		entry, _ := variable.(map[string]any)
		key, _ := entry["key"].(string)
		value, _ := entry["value"].(string)
		if key == "REDIS_PASSWORD" && !defined {
			defined = true
			if value != "" {
				password = strings.ReplaceAll(value, "$", "$$")
			}
		}
		if p.kind == "redis" && key == "REDIS_USERNAME" && strings.TrimSpace(value) == "" {
			value = "default"
		}
		if entry["is_literal"] == true || entry["is_multiline"] == true {
			value = strings.ReplaceAll(value, "$", "$$")
		}
		p.env = append(p.env, key+"="+value)
	}
	if !defined && p.kind != "redis" {
		p.env = append(p.env, "REDIS_PASSWORD="+password)
	}
	return password
}

func (p *plan) kv() {
	p.volumes = append([]string{p.kind + "-data-" + p.uuid + ":/data"}, p.volumes...)
	password := p.kvPassword()
	argument := shellQuote(password)
	certs := "/etc/" + p.kind + "/certs/"
	if p.tls {
		p.binds = append(p.binds, bind{"/data/coolify/ssl/coolify-ca.crt", certs + "coolify-ca.crt", true})
		p.afterPull = append(p.afterPull, "chown -R 999:999 "+p.dir+"/ssl/server.key "+p.dir+"/ssl/server.crt")
	}

	var command string
	if p.kind == "dragonfly" {
		command = "dragonfly --requirepass " + argument
		p.health = []string{"CMD", "redis-cli", "-a", password}
		if p.tls {
			command += " --tls --tls_cert_file " + certs + "server.crt --tls_key_file " + certs + "server.key --tls_ca_cert_file " + certs + "coolify-ca.crt"
			p.health = append(p.health, "--tls", "--cacert", certs+"coolify-ca.crt", "--cert", certs+"server.crt", "--key", certs+"server.key")
		}
	} else {
		command = p.redisCommand(password, argument, certs)
	}
	p.health = append(p.health, "ping")
	p.command = command
}

// A real requirepass directive owns the password. A comment mentioning it
// does not. When the password is unknown, the probe only checks for a reply.
func (p *plan) redisCommand(password, argument, certs string) string {
	conf := p.value(p.kind + "_conf")
	if conf == "0" {
		conf = ""
	}
	own := requirePass.MatchString(conf)
	command := p.kind + "-server"
	if conf != "" {
		host := p.dir + "/" + p.kind + ".conf"
		p.write(host, conf)
		mount := bind{host, "/etc/keydb/keydb.conf", true}
		if p.kind == "redis" {
			mount.target = "/usr/local/etc/redis/redis.conf"
			p.binds = append(p.binds, mount)
		} else {
			p.binds = append([]bind{mount}, p.binds...)
		}
		p.afterPull = append(p.afterPull, "chown 999:999 "+host)
		command += " " + mount.target
	}
	if !own {
		command += " --requirepass " + argument
	}
	if conf == "" {
		command += " --appendonly yes"
	}
	if p.tls {
		command += " --tls-port 6380 --tls-cert-file " + certs + "server.crt --tls-key-file " + certs + "server.key --tls-ca-cert-file " + certs + "coolify-ca.crt --tls-auth-clients optional"
	}
	p.health = []string{"CMD", p.kind + "-cli"}
	if !own && p.kind == "keydb" {
		p.health = append(p.health, "--pass", password)
	}
	if ports := configPort.FindAllStringSubmatch(conf, -1); len(ports) > 0 {
		p.health = append(p.health, "-p", ports[len(ports)-1][1])
	}
	if !own && p.kind == "redis" {
		p.health = append(p.health, "-a", password, "--no-auth-warning")
		if !oldRedisCLI.MatchString(p.image) {
			p.health = append(p.health, "-e")
		}
	}
	return command
}
