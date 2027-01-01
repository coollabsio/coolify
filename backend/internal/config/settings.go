package config

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"app/internal/compose/php"
	"app/internal/phpvalue"

	laravel "go.laravel.com/config"
)

// Settings is the configuration of the Go programs. The embedded sections of the framework (App, Session, Database, Redis,
// Cache and so on) have the defaults of config/*.php of Coolify, and the other fields are the settings of Coolify itself.
//
// Read it with Get, and do not change it. Do not read environment variables in another package: add a field here.
type Settings struct {
	*laravel.Config

	ID      string // APP_ID
	Version string // COOLIFY_VERSION, or the stable version of release.json. Empty when neither exists.
	Cloud   bool   // COOLIFY_CLOUD, or SELF_HOSTED=false: this instance is Coolify Cloud.
	GoOnly  bool   // COOLIFY_GO_ONLY: the installation has no PHP.
	// Headless serves the API, the webhooks and MCP without web pages: COOLIFY_HEADLESS.
	Headless bool
	Port     string // APP_PORT: the public port of the container.
	UIStack  string // UI_STACK

	// CacheURL and QueueURL are the "cache" and "default" Redis connections of PHP with their databases.
	CacheURL, QueueURL string
	RedisPrefix        string // REDIS_PREFIX: of each key.
	CachePrefix        string // REDIS_PREFIX followed by CACHE_PREFIX: of each cache key.
	HorizonPrefix      string // HORIZON_PREFIX

	Paths        Paths
	Sessions     Sessions
	API          API
	Worker       Worker
	Scheduler    Scheduler
	SSH          SSH
	Audit        Audit
	Pusher       Pusher
	Terminal     Terminal
	Nodes        Nodes
	Images       Images
	Downloads    Downloads
	Billing      Billing
	Domains      DomainConnect
	RootUser     RootUser
	Development  Development
	Testing      Testing
	SeedDefaults bool   // SEEDER_ENABLED
	Migrate      bool   // MIGRATION_ENABLED
	AutoUpdate   *bool  // AUTOUPDATE. Nil when the instance settings decide.
	MemoryLimit  string // COOLIFY_GO_MEMORY_LIMIT, for each program. Empty for the default of the program.
	WebListen    string // COOLIFY_GO_WEB_LISTEN: the loopback address of "coolify web".

	BcryptRounds          int           // BCRYPT_ROUNDS, or 0 when it is not a number.
	PasskeySecret         string        // PASSKEYS_USER_HANDLE_SECRET, or APP_KEY.
	OIDCLabel             string        // OIDC_LOGIN_LABEL
	EHLODomain            string        // MAIL_EHLO_DOMAIN
	ResendURL             string        // RESEND_BASE_URL
	ServeoURL             string        // SERVEO_URL
	FeedbackWebhook       string        // FEEDBACK_DISCORD_WEBHOOK
	SentinelForceInterval time.Duration // SENTINEL_PUSH_FORCE_INTERVAL_SECONDS, or 0 when it is not a number.

	problems map[string][]error
}

// Paths are directories. The data directory is on the servers, the others are in the container.
type Paths struct {
	Root       string // COOLIFY_ROOT: the directory with templates, release.json and storage.
	Storage    string // COOLIFY_STORAGE_PATH
	WebStorage string // COOLIFY_STORAGE: the storage directory of the web program.
	Public     string // COOLIFY_PUBLIC
	Data       string // BASE_CONFIG_PATH
}

// Sessions has the settings of config/session.php that the framework does not have.
type Sessions struct {
	Store         string // SESSION_STORE
	Serialization string // SESSION_SERIALIZATION
	Partitioned   bool   // SESSION_PARTITIONED_COOKIE
}

// API has the parts of the API program that are on.
type API struct {
	Rate, FailedRate int  // API_RATE_LIMIT and API_FAILED_REQUEST_RATE_LIMIT
	Extended         bool // COOLIFY_EXTENDED_API
	Effects          bool // COOLIFY_API_EFFECTS
	Writes           bool // COOLIFY_API_WRITES
	ProjectWrites    bool // COOLIFY_PROJECT_WRITES
	Webhooks         bool // COOLIFY_GO_WEBHOOKS
	MCP              bool // COOLIFY_GO_MCP
}

// Worker has the WORKER_ variables, or the HORIZON_ variables of an installation that had PHP. A number is 0 when it is
// not set.
type Worker struct {
	On            bool           // COOLIFY_GO_WORKER: this program may run jobs.
	Enabled       bool           // WORKER_ENABLED
	Timeout       int            // WORKER_TIMEOUT in seconds, before the limits of the callers.
	MaxProcesses  int            // WORKER_MAX_PROCESSES
	Processes     map[string]int // WORKER_<QUEUE>_PROCESSES by the queue name in lower case.
	Grace         int            // WORKER_GRACE in seconds
	DBConnections int            // WORKER_DB_CONNECTIONS
	GoJobs        []string       // COOLIFY_GO_JOBS
}

type Scheduler struct {
	On           bool   // COOLIFY_GO_SCHEDULER: this program may run the schedule.
	Enabled      bool   // SCHEDULER_ENABLED
	DispatchMode string // SCHEDULED_JOBS_DISPATCH_MODE in lower case.
}

// SSH has the ssh values of config/constants.php. The times are seconds.
type SSH struct {
	MuxEnabled            bool
	MuxPersistTime        string
	MuxHealthCheckEnabled bool
	MuxHealthCheckTimeout int
	MuxLockTTL            int
	MuxLockTimeout        int
	MuxOrphanMinAge       int
	MuxOrphanReap         bool
	CommandTimeout        int
	MaxRetries            int
	HandshakeMaxRetries   int
	RetryBaseDelay        float64
	RetryMaxDelay         float64
	RetryMultiplier       float64
	HostKeyChecking       string
}

type Audit struct {
	Level  string // LOG_AUDIT_LEVEL in lower case.
	Days   int    // LOG_AUDIT_DAYS: the number of files to keep, 0 for all.
	Redact bool   // LOG_REDACTION_ENABLED
}

// Pusher is the server for live updates. Host and Port are the address for browsers.
type Pusher struct {
	ID, Key, Secret                         string
	Host, Port                              string
	BackendScheme, BackendHost, BackendPort string
}

type Terminal struct {
	Protocol, Host, Port string // The address for browsers.
	AuthHost             string // TERMINAL_AUTH_HOST
	Debug                bool   // TERMINAL_DEBUG
}

// Nodes has the addresses for the connections of the Sentinels (the package nodelink).
type Nodes struct {
	PublicURL string // FLUX_PUBLIC_URL. Empty when the instance settings decide.
	Port      int    // FLUX_PORT: the public port. The program always listens on Listen, which the compose file publishes.
	Listen    string
	Socket    string // COOLIFY_NODES_SOCKET: the Unix socket of "coolify server" for the other programs.
	// ACMEDirectory gives the certificates of the ingress servers: ACME_DIRECTORY_URL. Without it, clusters serve only HTTP. A
	// development instance has none by default.
	ACMEDirectory string
	ACMECAFile    string // ACME_CA_FILE: the only root CA that the issuer trusts for the directory, for a test CA. Empty for the system roots.
	// IngressIP is where DNS sends the domains of a development instance, because its ingress servers have private addresses: DEV_SEED_IP.
	IngressIP string
	// BuilderImage is the container that Sentinel starts for a build (decision 0006).
	BuilderImage string
	BuildTime    time.Duration // NODE_BUILD_TIMEOUT_MINUTES
	// How long the rows of ended operations stay: NODE_OPERATION_SUCCESS_RETENTION_DAYS and NODE_OPERATION_FAILURE_RETENTION_DAYS.
	KeepSucceeded, KeepFailed time.Duration
}

// builderImage is a release of coollabsio/coolify-builder. The digest pins it.
const builderImage = "ghcr.io/coollabsio/coolify-builder:1.2.8@sha256:40a8af49956f99c7f395ba05d0c95ec7eef83d75e8f7d640ad6824386b315e24"

const letsEncrypt = "https://acme-v02.api.letsencrypt.org/directory"

// Images are the container images that an installation can replace. Empty means the image of the release.
type Images struct {
	Registry   string // REGISTRY_URL
	Helper     string // HELPER_IMAGE
	Rclone     string // RCLONE_IMAGE
	Runner     string // GITHUB_RUNNER_IMAGE
	RunnerDind string // GITHUB_RUNNER_DIND_IMAGE
}

// Downloads are the URLs of the release data.
type Downloads struct {
	Versions, UpgradeScript, Releases string
}

// Billing is the Stripe account of Coolify Cloud.
type Billing struct {
	Provider      string // SUBSCRIPTION_PROVIDER
	APIKey        string // STRIPE_API_KEY
	WebhookSecret string // STRIPE_WEBHOOK_SECRET
	MonthlyPrice  string // STRIPE_PRICE_ID_DYNAMIC_MONTHLY
	YearlyPrice   string // STRIPE_PRICE_ID_DYNAMIC_YEARLY
	ExcludedPlans string // STRIPE_EXCLUDED_PLANS
	RetentionDays string // CLOUD_DATA_RETENTION_DAYS
}

type DomainConnect struct {
	Provider, Service, KeyID, PrivateKey string
}

// RootUser is the first account of a new installation.
type RootUser struct {
	Email, Password, Name string
}

type Development struct {
	BackupsVolume string // DEV_COOLIFY_BACKUPS_VOLUME
	DataVolume    string // DEV_COOLIFY_DATA_VOLUME
}

// Testing has the variables of the comparison with PHP.
type Testing struct {
	Now             string // COOLIFY_TEST_NOW
	OutboundFixture string // COOLIFY_OUTBOUND_FIXTURE
}

var current atomic.Pointer[Settings]

// Get returns the settings of this process. Before Load or Use, as in a unit test, it reads the environment each time.
func Get() *Settings {
	if s := current.Load(); s != nil {
		return s
	}
	return read(os.Environ())
}

// Use keeps the settings of the current environment for the life of the process. The programs that "coolify start" runs call
// it first in main, because they get an environment that Load prepared. It returns the invalid values of the given
// sections: api, session, worker or audit.
func Use(sections ...string) (*Settings, error) {
	s := read(os.Environ())
	current.Store(s)
	return s, s.Err(sections...)
}

// Err returns the invalid values of the sections. Another program can run without them.
func (s *Settings) Err(sections ...string) error {
	var found []error
	for _, section := range sections {
		found = append(found, s.problems[section]...)
	}
	return errors.Join(found...)
}

func (s *Settings) problem(section, format string, args ...any) {
	s.problems[section] = append(s.problems[section], fmt.Errorf(format, args...))
}

// Local tells whether this is a development instance.
func (s *Settings) Local() bool { return s.App.Env == laravel.Local }

func read(variables []string) *Settings {
	e := environment{}
	for _, variable := range variables {
		if name, value, found := strings.Cut(variable, "="); found {
			e[name] = value
		}
	}
	slug := strings.ReplaceAll(php.Slug(e.text("APP_NAME", "laravel")), "-", "_")
	s := &Settings{Config: e.framework(slug), problems: map[string][]error{}}

	s.ID, s.Port, s.UIStack = e.text("APP_ID", ""), e.filled("APP_PORT", "8000"), e.text("UI_STACK", "")
	// Without the second condition, a program that starts without Load would open Coolify Cloud to teams without a plan.
	s.Cloud = e.is("COOLIFY_CLOUD", false) || !phpvalue.Truthy(e.text("SELF_HOSTED", "1"))
	s.GoOnly, s.Headless = e.is("COOLIFY_GO_ONLY", false), e.is("COOLIFY_HEADLESS", false)
	s.CacheURL, s.QueueURL = e.text("COOLIFY_CACHE_URL", ""), e.text("COOLIFY_QUEUE_URL", "")
	s.RedisPrefix = e.text("REDIS_PREFIX", slug+"_database_")
	s.CachePrefix = s.RedisPrefix + e.text("CACHE_PREFIX", slug+"_cache_")
	s.HorizonPrefix = e.filled("HORIZON_PREFIX", slug+"_horizon:")

	root := e.filled("COOLIFY_ROOT", "..")
	s.Paths = Paths{Root: root, Storage: e.filled("COOLIFY_STORAGE_PATH", filepath.Join(root, "storage")), WebStorage: e.filled("COOLIFY_STORAGE", filepath.Join(root, "storage")),
		Public: e.filled("COOLIFY_PUBLIC", filepath.Join(root, "public")), Data: e.filled("BASE_CONFIG_PATH", "/data/coolify")}
	if s.Version = strings.TrimSpace(e.text("COOLIFY_VERSION", "")); !phpvalue.Truthy(s.Version) {
		s.Version, _ = stableVersion(root)
	}

	s.Sessions = Sessions{Store: e.text("SESSION_STORE", ""), Serialization: e.filled("SESSION_SERIALIZATION", "php"), Partitioned: e.is("SESSION_PARTITIONED_COOKIE", false)}
	if minutes, err := strconv.Atoi(e.text("SESSION_LIFETIME", "10080")); err != nil || minutes < 1 {
		s.problem("session", "SESSION_LIFETIME must be a number of minutes")
		s.Session.Lifetime = 10080 * time.Minute
	}
	switch strings.ToLower(e.text("SESSION_SAME_SITE", "")) {
	case "", "lax", "strict", "none":
	default:
		s.problem("session", "SESSION_SAME_SITE is not supported")
	}

	s.API = API{
		Rate: s.whole(e, "api", "API_RATE_LIMIT", 200, 0), FailedRate: s.whole(e, "api", "API_FAILED_REQUEST_RATE_LIMIT", 30, 0),
		Extended: e.is("COOLIFY_EXTENDED_API", false), Effects: e.is("COOLIFY_API_EFFECTS", false), Writes: e.is("COOLIFY_API_WRITES", false),
		ProjectWrites: e.is("COOLIFY_PROJECT_WRITES", false), Webhooks: e.is("COOLIFY_GO_WEBHOOKS", false), MCP: e.is("COOLIFY_GO_MCP", false),
	}
	s.Worker = s.worker(e)
	s.Scheduler = Scheduler{On: e.is("COOLIFY_GO_SCHEDULER", false), Enabled: e.is("SCHEDULER_ENABLED", true),
		DispatchMode: strings.ToLower(strings.TrimSpace(e.text("SCHEDULED_JOBS_DISPATCH_MODE", "")))}
	s.SSH = SSH{
		MuxEnabled:            e.is("MUX_ENABLED", e.is("SSH_MUX_ENABLED", true)),
		MuxPersistTime:        e.text("SSH_MUX_PERSIST_TIME", "3600"),
		MuxHealthCheckEnabled: e.is("SSH_MUX_HEALTH_CHECK_ENABLED", true),
		MuxHealthCheckTimeout: int(e.number("SSH_MUX_HEALTH_CHECK_TIMEOUT", 5)),
		MuxLockTTL:            int(e.number("SSH_MUX_LOCK_TTL", 30)),
		MuxLockTimeout:        int(e.number("SSH_MUX_LOCK_TIMEOUT", 10)),
		MuxOrphanMinAge:       int(e.number("SSH_MUX_ORPHAN_MIN_AGE", 600)),
		MuxOrphanReap:         e.is("SSH_MUX_ORPHAN_REAP_ENABLED", false),
		CommandTimeout:        int(e.number("SSH_COMMAND_TIMEOUT", 3600)),
		MaxRetries:            int(e.number("SSH_MAX_RETRIES", 3)),
		HandshakeMaxRetries:   int(e.number("SSH_HANDSHAKE_MAX_RETRIES", 5)),
		RetryBaseDelay:        e.number("SSH_RETRY_BASE_DELAY", 2),
		RetryMaxDelay:         e.number("SSH_RETRY_MAX_DELAY", 30),
		RetryMultiplier:       e.number("SSH_RETRY_MULTIPLIER", 2),
		HostKeyChecking:       strings.ToLower(phpvalue.Trim(e.text("SSH_HOST_KEY_CHECKING", "warn"))),
	}
	if s.SSH.CommandTimeout <= 0 {
		s.SSH.CommandTimeout = 3600
	}
	if s.SSH.MuxLockTTL <= 0 {
		// Without an end, the lock of a process that was killed stays forever.
		s.SSH.MuxLockTTL = 30
	}
	s.Audit = Audit{Level: strings.ToLower(e.filled("LOG_AUDIT_LEVEL", "info")), Days: s.whole(e, "audit", "LOG_AUDIT_DAYS", 90, 0), Redact: s.Cloud || e["LOG_REDACTION_ENABLED"] == "" || e.is("LOG_REDACTION_ENABLED", true)}

	s.Pusher = Pusher{ID: e.text("PUSHER_APP_ID", "coolify"), Key: e.text("PUSHER_APP_KEY", "coolify"), Secret: e.text("PUSHER_APP_SECRET", "coolify"),
		Host: e.text("PUSHER_HOST", ""), Port: e.text("PUSHER_PORT", ""),
		BackendScheme: e.filled("PUSHER_BACKEND_SCHEME", "http"), BackendHost: strings.TrimSpace(e.text("PUSHER_BACKEND_HOST", "")), BackendPort: e.filled("PUSHER_BACKEND_PORT", "6001")}
	if s.Pusher.BackendHost == "" || s.Pusher.BackendHost == "coolify-realtime" {
		s.Pusher.BackendHost = "127.0.0.1" // The former coolify-realtime container is gone.
	}
	s.Terminal = Terminal{Protocol: e.text("TERMINAL_PROTOCOL", ""), Host: e.text("TERMINAL_HOST", ""), Port: e.text("TERMINAL_PORT", ""),
		AuthHost: e.filled("TERMINAL_AUTH_HOST", "127.0.0.1"), Debug: e.is("TERMINAL_DEBUG", false)}
	s.Nodes = Nodes{PublicURL: e.text("FLUX_PUBLIC_URL", ""), Port: int(e.number("FLUX_PORT", 7443)), Listen: "0.0.0.0:7443",
		Socket: e.filled("COOLIFY_NODES_SOCKET", "/run/coolify/nodes.sock"), ACMEDirectory: e.text("ACME_DIRECTORY_URL", letsEncrypt), ACMECAFile: e.text("ACME_CA_FILE", ""),
		BuilderImage: e.filled("NODE_BUILDER_IMAGE", builderImage), BuildTime: time.Duration(e.number("NODE_BUILD_TIMEOUT_MINUTES", 30)) * time.Minute,
		KeepSucceeded: time.Duration(e.number("NODE_OPERATION_SUCCESS_RETENTION_DAYS", 30)) * 24 * time.Hour,
		KeepFailed:    time.Duration(e.number("NODE_OPERATION_FAILURE_RETENTION_DAYS", 90)) * 24 * time.Hour}
	if s.Local() {
		s.Nodes.ACMEDirectory, s.Nodes.IngressIP = e.text("ACME_DIRECTORY_URL", ""), e.filled("DEV_SEED_IP", "127.0.0.1")
	}
	s.Images = Images{Registry: e.filled("REGISTRY_URL", "docker.io"), Helper: e.text("HELPER_IMAGE", ""), Rclone: e.text("RCLONE_IMAGE", ""),
		Runner: e.text("GITHUB_RUNNER_IMAGE", ""), RunnerDind: e.text("GITHUB_RUNNER_DIND_IMAGE", "")}
	cdn := e.text("CDN_URL", "https://cdn.coollabs.io")
	s.Downloads = Downloads{Versions: e.text("VERSIONS_URL", cdn+"/coolify/versions.json"), UpgradeScript: e.text("UPGRADE_SCRIPT_URL", cdn+"/coolify/upgrade.sh"),
		Releases: e.text("RELEASES_URL", "https://cdn.coollabs.io/coolify/releases.json")}
	s.Billing = Billing{Provider: e.text("SUBSCRIPTION_PROVIDER", ""), APIKey: e.text("STRIPE_API_KEY", ""), WebhookSecret: e.text("STRIPE_WEBHOOK_SECRET", ""),
		MonthlyPrice: e.text("STRIPE_PRICE_ID_DYNAMIC_MONTHLY", ""), YearlyPrice: e.text("STRIPE_PRICE_ID_DYNAMIC_YEARLY", ""), ExcludedPlans: e.text("STRIPE_EXCLUDED_PLANS", ""),
		RetentionDays: e.text("CLOUD_DATA_RETENTION_DAYS", "")}
	s.Domains = DomainConnect{Provider: e.text("DOMAIN_CONNECT_PROVIDER_ID", "coolify.io"), Service: e.text("DOMAIN_CONNECT_SERVICE_ID", "hosting"),
		KeyID: e.text("DOMAIN_CONNECT_KEY_ID", "_dcpubkeyv1"), PrivateKey: e.text("DOMAIN_CONNECT_PRIVATE_KEY", "")}
	s.RootUser = RootUser{Email: e.text("ROOT_USER_EMAIL", ""), Password: e.text("ROOT_USER_PASSWORD", ""), Name: e.text("ROOT_USERNAME", "")}
	s.Development = Development{BackupsVolume: e.text("DEV_COOLIFY_BACKUPS_VOLUME", ""), DataVolume: e.text("DEV_COOLIFY_DATA_VOLUME", "")}
	s.Testing = Testing{Now: e.text("COOLIFY_TEST_NOW", ""), OutboundFixture: e.text("COOLIFY_OUTBOUND_FIXTURE", "")}

	s.SeedDefaults, s.Migrate = e.is("SEEDER_ENABLED", true), e.is("MIGRATION_ENABLED", true)
	if raw, found := e["AUTOUPDATE"]; found && raw != "null" && raw != "(null)" {
		on := phpvalue.Truthy(native(raw))
		s.AutoUpdate = &on
	}
	s.MemoryLimit, s.WebListen = e.text("COOLIFY_GO_MEMORY_LIMIT", ""), e.text("COOLIFY_GO_WEB_LISTEN", "")
	s.BcryptRounds, _ = strconv.Atoi(e.text("BCRYPT_ROUNDS", ""))
	s.PasskeySecret = e.text("PASSKEYS_USER_HANDLE_SECRET", s.App.Key)
	s.OIDCLabel, s.EHLODomain, s.ResendURL = strings.TrimSpace(e.text("OIDC_LOGIN_LABEL", "")), e.text("MAIL_EHLO_DOMAIN", ""), e.text("RESEND_BASE_URL", "")
	s.ServeoURL, s.FeedbackWebhook = e.text("SERVEO_URL", ""), e.text("FEEDBACK_DISCORD_WEBHOOK", "")
	if seconds, err := strconv.Atoi(e.text("SENTINEL_PUSH_FORCE_INTERVAL_SECONDS", "")); err == nil {
		s.SentinelForceInterval = time.Duration(seconds) * time.Second
	}
	return s
}

// framework builds the settings of Laravel Go. Its defaults are those of a new application, so the defaults of config/*.php
// that existing installations depend on come first.
func (e environment) framework(slug string) *laravel.Config {
	variables := map[string]string{
		"APP_NAME": "Coolify", "SESSION_DRIVER": "database", "SESSION_LIFETIME": "10080", "SESSION_ENCRYPT": "true",
		"SESSION_COOKIE": slug + "_session", "CACHE_STORE": "redis", "QUEUE_CONNECTION": "redis",
	}
	for name, value := range e {
		if value != "" {
			variables[name] = value
		}
	}
	// "pgsql" names the driver in PHP, but a further connection in Go.
	delete(variables, "DB_CONNECTION")
	config := laravel.FromEnv(laravel.NewEnv(variables))
	// Signatures and links depend on the exact text.
	config.App.URL, config.App.Key = e.filled("APP_URL", "http://localhost"), e.text("APP_KEY", "")
	for name, variable := range map[string]string{"default": "COOLIFY_QUEUE_URL", "cache": "COOLIFY_CACHE_URL"} {
		if address := e.text(variable, ""); address != "" {
			connection := config.Redis.Connections[name]
			connection.URL = address
			config.Redis.Connections[name] = connection
		}
	}
	return config
}

func (s *Settings) worker(e environment) Worker {
	w := Worker{On: e.is("COOLIFY_GO_WORKER", false), Enabled: e.is(e.workerKey("ENABLED"), true), Timeout: 39600, Processes: map[string]int{},
		MaxProcesses: s.positive(e, e.workerKey("MAX_PROCESSES")), Grace: s.positive(e, "WORKER_GRACE"), DBConnections: s.positive(e, "WORKER_DB_CONNECTIONS"),
		GoJobs: strings.Split(e.text("COOLIFY_GO_JOBS", ""), ",")}
	if seconds, err := strconv.Atoi(e.text(e.workerKey("TIMEOUT"), "")); err == nil {
		w.Timeout = seconds
	}
	for name := range e {
		_, option, found := strings.Cut(name, "_")
		queue, isProcesses := strings.CutSuffix(option, "_PROCESSES")
		if !found || !isProcesses || name != e.workerKey(option) || queue == "MAX" || queue == "MIN" {
			continue
		}
		if slots := s.positive(e, name); slots > 0 {
			w.Processes[strings.ToLower(queue)] = slots
		}
	}
	return w
}

// workerKey is the variable that sets an option of the worker that Horizon has too. An empty WORKER_ variable counts as not
// set. Only these options have a meaning in Go: ENABLED, TIMEOUT, MAX_PROCESSES, and <QUEUE>_PROCESSES.
func (e environment) workerKey(option string) string {
	if e["WORKER_"+option] != "" {
		return "WORKER_" + option
	}
	return "HORIZON_" + option
}

// positive reads a whole number above zero, or 0 when it is not set.
//
// An invalid number is a problem: a worker that silently runs with another number of slots than the one that was set is
// found only when a queue is late. A HORIZON_ variable then counts as not set, as in Horizon, so that an upgrade does not
// stop the worker.
func (s *Settings) positive(e environment, name string) int {
	raw := e.text(name, "")
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err == nil && n > 0 {
		return n
	}
	if strings.HasPrefix(name, "HORIZON_") {
		log.Printf("config: %s is not a positive number, so the worker uses the default", name)
	} else {
		s.problem("worker", "%s must be a positive number", name)
	}
	return 0
}

// whole reads a whole number that is not below the minimum.
func (s *Settings) whole(e environment, section, name string, fallback, minimum int) int {
	raw := e.text(name, "")
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < minimum {
		s.problem(section, "invalid %s", name)
		return fallback
	}
	return n
}

// filled is text, but an empty value also gives the fallback.
func (e environment) filled(name, fallback string) string {
	return cmp.Or(e.text(name, ""), fallback)
}

// is reads a condition. Everything except an empty value, 0 and the words for no counts as true, as in PHP.
func (e environment) is(name string, fallback bool) bool {
	value, found := e[name]
	if !found {
		return fallback
	}
	switch strings.ToLower(strings.TrimSpace(native(value))) {
	case "", "0", "f", "off", "no":
		return false
	case "1", "t", "y", "on", "yes":
	default:
		log.Printf("config: %s is not true or false, so it counts as true", name)
	}
	return true
}

// number is a number of PHP: a value that is not a number is 0.
func (e environment) number(name string, fallback float64) float64 {
	value, found := e[name]
	if !found {
		return fallback
	}
	number, _ := strconv.ParseFloat(strings.TrimSpace(value), 64)
	return number
}
