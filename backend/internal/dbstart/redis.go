package dbstart

import (
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/envvars"
	"app/internal/remote"
)

// serverPassword is the REDIS_PASSWORD variable that sets the server password. A database from before exact escaping
// keeps its stored password.
func (s *start) serverPassword(variables []variable, stored string) string {
	if apiwrite.Bool(s.Raw("legacy_password_quoting")) {
		return stored
	}
	for _, v := range variables {
		if v.key == "REDIS_PASSWORD" {
			if v.value != "" {
				return v.inFile()
			}
			break
		}
	}
	return stored
}

// passwordArgument quotes the password, because Docker Compose splits the command like a shell. An old database keeps an
// unquoted password where quotes would change it.
func (s *start) passwordArgument(password string) string {
	if apiwrite.Bool(s.Raw("legacy_password_quoting")) && strings.ContainsAny(password, "\\'\";&|<> \t\r\n") {
		return password
	}
	return remote.Quote(password)
}

// first gives the stored value of the first variable with the key.
func first(variables []variable, key string) string {
	for _, v := range variables {
		if v.key == key {
			return v.stored
		}
	}
	return ""
}

// redis reads the password and the user name from the variables: a Redis database has no columns for them.
func (s *start) redis(u *apiwrite.Unit, variables []variable) error {
	username := first(variables, "REDIS_USERNAME")
	if php.Blank(username) {
		username = "default"
	}
	for _, v := range variables {
		if v.key == "REDIS_USERNAME" && v.stored != username {
			shared, err := envvars.IsShared(u, v.record)
			if err == nil && !shared {
				v, err = s.changeValue(u, v.record, username)
			}
			if err != nil {
				return err
			}
		}
		value := ""
		if !v.null {
			value = v.listed()
		}
		s.env.add(v.key, value)
	}
	s.env.coolify(s.Database)
	s.redisFamily(variables, first(variables, "REDIS_PASSWORD"), "/usr/local/etc/redis/redis.conf")
	if s.tls && len(s.binds) == 2 {
		s.binds[0], s.binds[1] = s.binds[1], s.binds[0]
	}
	return nil
}

func (s *start) changeValue(u *apiwrite.Unit, record *apiwrite.Record, value string) (variable, error) {
	owner, err := envvars.OwnerOf(u, s.Record)
	if err != nil {
		return variable{}, err
	}
	if err := record.Set("value", value); err != nil {
		return variable{}, err
	}
	if err := owner.Save(record); err != nil {
		return variable{}, err
	}
	return resolve(u, owner, record)
}

func (s *start) keydb(variables []variable) {
	s.fallbacks("REDIS_PASSWORD", "keydb_password")
	s.redisFamily(variables, s.Text("keydb_password"), "/etc/keydb/keydb.conf")
}

// redisFamily sets the command and the health check of Redis and KeyDB. A configuration with its own requirepass has a
// password that Coolify does not know.
func (s *start) redisFamily(variables []variable, stored, target string) {
	password := s.serverPassword(variables, stored)
	conf := s.conf(s.engine + "_conf")
	own := requirePass.MatchString(s.Text(s.engine + "_conf"))
	command := s.engine + "-server"
	if conf != "" {
		path := s.directory() + "/" + s.engine + ".conf"
		s.add(writeFile(path, conf))
		s.binds = append(s.binds, bind(path, target))
		command += " " + target
	}
	if conf == "" || !own {
		command += " --requirepass " + s.passwordArgument(password)
	}
	if conf == "" {
		command += " --appendonly yes"
	}
	s.bindCA("coolify-ca.crt")
	if s.tls {
		mount := s.certificateMount()
		command += " --tls-port 6380 --tls-cert-file " + mount + "/server.crt --tls-key-file " + mount + "/server.key --tls-ca-cert-file " + mount + "/coolify-ca.crt --tls-auth-clients optional"
	}
	s.ownKeyFiles()
	if conf != "" {
		s.afterPull = append(s.afterPull, "chown 999:999 "+s.directory()+"/"+s.engine+".conf")
	}
	s.command = command

	port := portArguments(s.Text(s.engine+"_conf"), "-p")
	s.health = []string{"CMD", s.engine + "-cli"}
	switch {
	case own:
		s.health = append(s.health, port...)
	case s.engine == "keydb":
		s.health = append(append(s.health, "--pass", password), port...)
	default:
		s.health = append(append(s.health, port...), "-a", password, "--no-auth-warning")
		if !oldRedisCLI.MatchString(s.Text("image")) {
			s.health = append(s.health, "-e")
		}
	}
	s.health = append(s.health, "ping")
}

func (s *start) ownKeyFiles() {
	if s.tls {
		s.afterPull = append(s.afterPull, "chown -R 999:999 "+s.directory()+"/ssl/server.key "+s.directory()+"/ssl/server.crt")
	}
}

func (s *start) dragonfly(variables []variable) {
	s.fallbacks("REDIS_PASSWORD", "dragonfly_password")
	password := s.serverPassword(variables, s.Text("dragonfly_password"))
	command := "dragonfly --requirepass " + s.passwordArgument(password)
	s.health = []string{"CMD", "redis-cli", "-a", password}
	s.bindCA("coolify-ca.crt")
	if s.tls {
		mount := s.certificateMount()
		command += " --tls --tls_cert_file " + mount + "/server.crt --tls_key_file " + mount + "/server.key --tls_ca_cert_file " + mount + "/coolify-ca.crt"
		s.health = append(s.health, "--tls", "--cacert", mount+"/coolify-ca.crt", "--cert", mount+"/server.crt", "--key", mount+"/server.key")
	}
	s.ownKeyFiles()
	s.command = command
	s.health = append(s.health, "ping")
}
