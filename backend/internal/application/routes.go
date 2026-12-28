package application

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/composestore"
	"app/internal/phpvalue"
	"app/models"
)

// Server is a server with what the proxy of an application depends on.
type Server struct {
	*compose.Server
	ID           int64
	Swarm, Build bool

	caddyMajor, caddyMinor int
	traefik                string // detected version, "" when unknown
}

// LoadServer reads the server of a destination.
func LoadServer(u *apiwrite.Unit, id int64) (*Server, error) {
	loaded, err := composestore.LoadServer(u, id)
	if err != nil {
		return nil, err
	}
	s := &Server{Server: loaded, ID: id}
	var proxy, version any
	err = u.Tx.QueryRowContext(u.Ctx, `SELECT s.proxy,s.detected_traefik_version,coalesce(c.is_swarm_manager,false) OR coalesce(c.is_swarm_worker,false),
 CASE WHEN c.server_role IS NULL THEN coalesce(c.is_build_server,false) ELSE c.server_role='build' END
 FROM servers s JOIN server_settings c ON c.server_id=s.id WHERE s.id=$1`, id).Scan(&proxy, &version, &s.Swarm, &s.Build)
	if err != nil {
		return nil, err
	}
	s.traefik = strings.TrimLeft(anyBytes(version), "v")
	if settings, ok := php.DecodeJSON(anyBytes(proxy)).(*php.Array); ok {
		s.caddyMajor, s.caddyMinor = composestore.CaddyVersion(settings, s.ProxyType)
	}
	return s, nil
}

func anyBytes(value any) string {
	if raw, ok := value.([]byte); ok {
		return string(raw)
	}
	return apiwrite.String(value)
}

// RunsProxy is Server::isProxyShouldRun().
func (s *Server) RunsProxy() bool { return s.ProxyType != "NONE" && !s.Build }

func (s *Server) caddy(minor int) bool {
	return s.caddyMajor > 2 || s.caddyMajor == 2 && s.caddyMinor >= minor
}

// SupportsArgon2id is Server::caddySupportsArgon2idBasicAuth().
func (s *Server) SupportsArgon2id() bool { return s.caddy(11) }

// Application is an application with its settings and its place. The settings
// and the application can be unsaved.
type Application struct {
	*apiwrite.Record
	Settings    *apiwrite.Record
	Destination *apiwrite.Record
	Server      *Server

	unit *apiwrite.Unit
}

// Open reads the settings, the destination and the server of an application.
func Open(u *apiwrite.Unit, app *apiwrite.Record) (*Application, error) {
	// Without a lock, as in PHP. Pages call this too, and the views of one application would wait for each other.
	settings, err := u.List("application_setting", "id", "application_id=$1", app.ID())
	if err != nil {
		return nil, err
	}
	if len(settings) == 0 {
		return nil, errors.New("the application has no settings")
	}
	kind := "standalone_docker"
	if app.Raw("destination_type") == apiwrite.ModelOf("swarm_docker").Class {
		kind = "swarm_docker"
	}
	destinations, err := u.List(kind, "id", "id=$1", app.Raw("destination_id"))
	if err != nil {
		return nil, err
	}
	if len(destinations) == 0 {
		return nil, errors.New("the application has no destination")
	}
	server, err := LoadServer(u, apiwrite.Int(destinations[0].Raw("server_id")))
	if err != nil {
		return nil, err
	}
	return Join(u, app, settings[0], destinations[0], server), nil
}

// Join makes an Application from records that the caller already has.
func Join(u *apiwrite.Unit, app, settings, destination *apiwrite.Record, server *Server) *Application {
	return &Application{Record: app, Settings: settings, Destination: destination, Server: server, unit: u}
}

func (a *Application) setting(field string) bool { return apiwrite.Bool(a.Settings.Get(field)) }

// Labels is generateLabelsApplication() as the text of custom_labels.
func (a *Application) Labels() (string, error) {
	labels, err := a.LabelsFor(nil)
	return strings.Join(labels, "\n"), err
}

// LabelsFor is generateLabelsApplication() for a preview, or for the application with nil.
func (a *Application) LabelsFor(preview *models.ApplicationPreview) ([]string, error) {
	domains := a.Text("fqdn")
	if preview != nil {
		domains = phpvalue.OrEmpty(preview.FQDN)
	} else if !apiwrite.Bool(domains) {
		return nil, nil
	}
	port, _, _ := strings.Cut(a.Text("ports_exposes"), ",")
	if a.setting("is_static") {
		port = "80"
	}
	overrides, _ := php.DecodeJSON(apiwrite.String(a.Raw("domain_port_overrides"))).(*php.Array)
	resolver := a.Settings.Text("traefik_certificate_resolver")
	switch {
	case apiwrite.Blank(resolver):
		resolver = a.Server.CertificateResolver
	case resolver == "none":
		resolver = ""
	}
	routes := compose.ApplicationRoutes{
		UUID: a.UUID(), Domains: domains, Noindex: a.NoindexDomains(), PortOverrides: overrides, Port: port,
		ForceHTTPS: a.setting("is_force_https_enabled"), PermanentRedirect: a.setting("is_permanent_redirect_enabled"),
		Gzip: a.setting("is_gzip_enabled"), StripPrefix: a.setting("is_stripprefix_enabled"),
		Redirect: a.Text("redirect"), CertificateResolver: resolver, Network: a.Destination.Text("network"),
		Analytics: a.Server.TrafficAnalytics, LogAppend: a.Server.CaddyLogAppend, IPAllowlist: a.Text("ip_allowlist"), Retry: preview == nil,
		Traefik: !a.Server.ExactLabels || a.Server.ProxyType == "TRAEFIK",
		Caddy:   !a.Server.ExactLabels || a.Server.ProxyType == "CADDY",
	}
	var err error
	if preview == nil {
		routes.TraefikBalancer, routes.CaddyBalancer, err = a.balancerOptions()
	} else {
		routes.UUID += "-pr-" + strconv.FormatInt(preview.PullRequestID, 10)
		routes.Noindex, routes.Redirect = strings.Split(domains, ","), "both"
		routes.PortOverrides = nil
		if preview.DomainPortOverrides != nil {
			routes.PortOverrides, _ = php.DecodeJSON(string(*preview.DomainPortOverrides)).(*php.Array)
		}
		if !apiwrite.Bool(domains) {
			routes.Domains, routes.Noindex = "", nil
		}
	}
	if err != nil {
		return nil, err
	}
	if routes.BasicAuth, err = a.basicAuth(routes.Traefik, routes.Caddy); err != nil {
		return nil, err
	}
	return compose.ApplicationLabels(routes), nil
}

// NoindexDomains is HasNoindexDomains::noindexDomains().
func (a *Application) NoindexDomains() []string {
	stored, _ := a.Get("noindex_domains").([]any)
	var domains []string
	for _, item := range stored {
		if domain, ok := item.(string); ok && !apiwrite.Blank(domain) {
			domains = append(domains, compose.DomainWithoutPort(compose.NormalizeDomain(domain)))
		}
	}
	return unique(domains)
}

func unique(list []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, item := range list {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	return out
}

func (a *Application) basicAuth(traefik, caddy bool) (*compose.BasicAuth, error) {
	password := a.Get("http_basic_auth_password")
	if !apiwrite.Bool(a.Get("is_http_basic_auth_enabled")) || a.Get("http_basic_auth_username") == nil || password == nil {
		return nil, nil
	}
	secret := []byte(apiwrite.String(password))
	auth := &compose.BasicAuth{
		Username: a.Text("http_basic_auth_username"), Directive: a.Server.caddyMajor > 0,
		Argon2id: a.Text("http_basic_auth_hash_algorithm") == "argon2id" && a.Server.SupportsArgon2id(),
	}
	cost := bcrypt.DefaultCost
	if value := a.Get("http_basic_auth_bcrypt_cost"); value != nil {
		cost = int(apiwrite.Int(value))
	}
	var err error
	if traefik {
		if auth.TraefikHash, err = bcryptHash(secret, cost); err != nil {
			return nil, err
		}
	}
	if caddy && auth.Argon2id {
		auth.CaddyHash, err = argon2idHash(secret, uint32(apiwrite.Int(a.Get("http_basic_auth_argon2id_memory_cost"))), uint32(apiwrite.Int(a.Get("http_basic_auth_argon2id_time_cost"))))
	} else if caddy {
		auth.CaddyHash, err = bcryptHash(secret, cost)
	}
	return auth, err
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
