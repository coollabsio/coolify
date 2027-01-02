package dbstart

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/databases"
	"app/internal/envvars"
	"app/internal/remote"
	"app/internal/secretmanager"
	"app/models"
)

// serverPassword is the password in the command and the health check, and the argument for the command. The variable
// REDIS_PASSWORD replaces the stored password, but in a database from before exact escaping only when it has a secret of
// a secret manager. Docker Compose splits the command like a shell, so the argument has quotes. Such an old database
// keeps an unquoted password where quotes would change it.
func (s *start) serverPassword(variables []variable, stored string) (password, argument string) {
	password = stored
	secret, old := false, apiwrite.Bool(s.Raw("legacy_password_quoting"))
	if i := slices.IndexFunc(variables, func(v variable) bool { return v.key == "REDIS_PASSWORD" }); i >= 0 {
		if v := variables[i]; v.value != "" && (!old || v.secret) {
			password, secret = v.inFile(), v.secret
		}
	}
	if old && !secret && strings.ContainsAny(password, "\\'\";&|<> \t\r\n") {
		return password, password
	}
	return password, remote.Quote(password)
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
		if v.key == "REDIS_USERNAME" && !v.secret && v.stored != username {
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

func (s *start) changeValue(u *apiwrite.Unit, record *models.EnvironmentVariable, value string) (variable, error) {
	owner, err := envvars.OwnerOf(u, s.Record)
	if err != nil {
		return variable{}, err
	}
	if err := owner.Update(record, apiwrite.M("value", value)); err != nil {
		return variable{}, err
	}
	secrets := secretmanager.For(u, owner, "")
	v, err := resolve(u, owner, secrets, record)
	s.addSecrets(secrets)
	return v, err
}

func (s *start) keydb(variables []variable) {
	s.fallbacks("REDIS_PASSWORD", "keydb_password")
	s.redisFamily(variables, s.Text("keydb_password"), "/etc/keydb/keydb.conf")
}

// redisFamily sets the command and the health check of Redis and KeyDB. A configuration with its own requirepass has a
// password that Coolify does not know.
func (s *start) redisFamily(variables []variable, stored, target string) {
	password, argument := s.serverPassword(variables, stored)
	conf := s.conf(s.engine + "_conf")
	own := databases.RequirePass.MatchString(s.Text(s.engine + "_conf"))
	command := s.engine + "-server"
	if conf != "" {
		path := s.directory() + "/" + s.engine + ".conf"
		s.add(writeFile(path, conf))
		s.binds = append(s.binds, bind(path, target))
		command += " " + target
	}
	if conf == "" || !own {
		command += " --requirepass " + argument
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
	password, argument := s.serverPassword(variables, s.Text("dragonfly_password"))
	command := "dragonfly --requirepass " + argument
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
