package compose

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"

	"app/internal/compose/php"
)

// BasicAuthSettings are the HTTP basic authentication settings of an application.
type BasicAuthSettings struct {
	Username, Password       string
	BcryptCost               int
	Argon2id, Directive      bool // what the Caddy proxy supports; Directive: basic_auth instead of basicauth
	Argon2Memory, Argon2Time uint32
}

// BasicAuth holds the password hash for each proxy.
type BasicAuth struct {
	Username, TraefikHash, CaddyHash string
	CaddyUser                        string // the label text between the directive and the hash
	Argon2id, Directive              bool
}

// Hash makes the password hashes for the proxies that get labels.
func (s *BasicAuthSettings) Hash(traefik, caddy bool) (*BasicAuth, error) {
	if s == nil {
		return nil, nil
	}
	auth := &BasicAuth{Username: s.Username, CaddyUser: caddyUser(s.Username), Argon2id: s.Argon2id, Directive: s.Directive}
	var err error
	if traefik || caddy && !s.Argon2id {
		if auth.TraefikHash, err = bcryptHash([]byte(s.Password), s.BcryptCost); err != nil {
			return nil, err
		}
		auth.CaddyHash = auth.TraefikHash
	}
	if caddy && s.Argon2id {
		auth.CaddyHash, err = argon2idHash([]byte(s.Password), s.Argon2Memory, s.Argon2Time)
	}
	return auth, err
}

// caddyUser starts the Caddy label of a user. A label key ends at "=", and caddy-docker-proxy splits it on dots and
// stops on an empty part. So such a username goes into the value, and Caddy replaces the key, an unset variable, with
// nothing.
func caddyUser(name string) string {
	endsWithBackslash := strings.HasSuffix(name, `\`)
	if name != "" && !endsWithBackslash && !strings.ContainsAny(name, ".={") {
		return name + "="
	}
	// Caddy reads "{text}" as a placeholder. Old versions keep the backslash before "}" in a name without "{".
	if strings.Contains(name, "{") {
		name = strings.NewReplacer("{", `\{`, "}", `\}`).Replace(name)
	}
	if endsWithBackslash {
		// caddy-docker-proxy drops a backslash before the closing quote. The quote in the name of this unset variable
		// makes it write the value between backticks, which keep the backslash.
		name += `{$COOLIFY_NO_VALUE"}`
	}
	return `{$COOLIFY_NO_VALUE}="` + strings.ReplaceAll(name, `"`, `\"`) + `" `
}

// bcryptHash is password_hash(), which uses the first 72 bytes and the prefix $2y$.
func bcryptHash(password []byte, cost int) (string, error) {
	hash, err := bcrypt.GenerateFromPassword(password[:min(len(password), 72)], cost)
	if err != nil {
		return "", err
	}
	return "$2y$" + string(hash[4:]), nil
}

func argon2idHash(password []byte, memory, time uint32) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey(password, salt, time, memory, 1, 32)
	encode := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=1$%s$%s", argon2.Version, memory, time, encode(salt), encode(hash)), nil
}

// proxyAccess limits who can open the domains of a route.
type proxyAccess struct {
	allowlist []string
	basicAuth *BasicAuth
}

// composeAccess is the access of all services of a Compose application. They share one hash, because Caddy merges
// the services of one host into one site and rejects a user with two hashes. Docker Compose reads "$$" as "$".
func (p *parser) composeAccess() proxyAccess {
	a := p.application
	auth, err := a.BasicAuth.Hash(true, true)
	if err != nil {
		failAs("RuntimeException", err.Error())
	}
	if auth != nil {
		for _, text := range []*string{&auth.Username, &auth.CaddyUser, &auth.TraefikHash, &auth.CaddyHash} {
			*text = strings.ReplaceAll(*text, "$", "$$")
		}
	}
	return proxyAccess{allowlist: validAllowlist(a.IPAllowlist), basicAuth: auth}
}

// accessID names the middlewares of a route. Traefik drops a middleware that two containers declare with different
// values, for example during a deployment, so each Compose service has its own.
func (r *proxyRoute) accessID() string {
	if r.service != "" && r.service != "0" {
		return r.uuid + "-" + routerName(r.service)
	}
	return r.uuid
}

func (r *proxyRoute) allowlistMiddleware() []string {
	if len(r.access.allowlist) == 0 {
		return nil
	}
	return []string{"ip-allowlist-" + r.accessID()}
}

func (r *proxyRoute) declareAccess(labels *php.Array) {
	const middlewares = "traefik.http.middlewares."
	if auth := r.access.basicAuth; auth != nil {
		labels.Append(middlewares + "http-basic-auth-" + r.accessID() + ".basicauth.users=" + auth.Username + ":" + auth.TraefikHash)
	}
	if len(r.access.allowlist) > 0 {
		labels.Append(middlewares + "ip-allowlist-" + r.accessID() + ".ipallowlist.sourcerange=" + strings.Join(r.access.allowlist, ","))
	}
}

func (a proxyAccess) caddyLabels(add func(...string), site, handle, index string) {
	if len(a.allowlist) > 0 {
		add(site, ".@ip_not_allowed=not remote_ip ", strings.Join(a.allowlist, " "))
		add(handle, ".", index, "_respond=@ip_not_allowed 403")
	}
	if a.basicAuth == nil {
		return
	}
	directive := ".basicauth"
	if a.basicAuth.Directive {
		directive = ".basic_auth"
	}
	if a.basicAuth.Argon2id {
		add(site, directive, "=argon2id")
	}
	add(site, directive, ".", a.basicAuth.CaddyUser, `"`, a.basicAuth.CaddyHash, `"`)
}
