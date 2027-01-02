// Package compose is a port of Coolify's Compose parsers. The files legacy*.go
// have the parser of compose_parsing_version 1 and 2, the other files the one
// of version 3 to 5. It never reads a database, a host or the clock:
// the caller passes the rows, and the parser changes them in place. The caller
// writes the changed rows. New rows have ID 0.
package compose

import (
	"slices"
	"strings"
	"time"

	"app/internal/compose/php"
)

// Resource is the part of a service or an application that both parsers use.
type Resource struct {
	UUID            string
	Name            string
	ParsingVersion  string // compose_parsing_version, "" for the current version
	ComposeRaw      string
	Compose         *string // written by the parser
	EscapeLabels    bool    // is_container_label_escape_enabled
	IncludeDefaults bool    // include_coolify_default_variables
	Variables       []*Variable
	Shared          []SharedVariable
	Server          *Server
	Project         string
	Environment     string
	Network         string // network of the destination
	Warnings        []string
	Changes         []Change `json:"-"` // the writes of the last call in the order of PHP

	Version   string // Coolify version
	Now       time.Time
	Generator Generator `json:"-"`
	// RotatesKey tells that the instance has previous encryption keys. A written value then counts as changed, also with
	// the same text, because it gets the new key.
	RotatesKey bool

	isApplication bool
}

// Server holds the settings of the server that the resource runs on.
type Server struct {
	IP                  string
	WildcardDomain      string
	FallbackDomain      string // the sslip.io URL, used without a wildcard domain
	ProxyType           string // "TRAEFIK", "CADDY" or another type
	CertificateResolver string // default resolver; "" for none
	ExactLabels         bool   // generate_exact_labels
	TrafficAnalytics    bool
	CaddyLogAppend      bool
	CaddyArgon2id       bool       // caddySupportsArgon2idBasicAuth()
	LogDrain            *php.Array // the logging section of drained containers; nil without a log drain
	HostPaths           []HostPath // development only: where the Docker host sees the paths of Coolify
}

// HostPath maps a directory in the Coolify container to a directory on the Docker host.
type HostPath struct{ Container, Host string }

// SharedVariable is a variable of the team, project, environment or server of
// the resource. The caller selects the rows of that scope only.
type SharedVariable struct{ Type, Key, Value string }

// Storages are the storage rows of an application or of a part of a service.
type Storages struct {
	Volumes []*Volume
	Files   []*File
}

// Volume is a LocalPersistentVolume.
type Volume struct {
	ID                  int
	Name                string
	MountPath           string
	HostPath            *string
	IsExternal          bool
	PreviewSuffix       bool // is_preview_suffix_enabled
	IgnoreDriverOptions bool // ignores_compose_driver_options
}

// File is a LocalFileVolume.
type File struct {
	ID             int
	FsPath         string
	MountPath      string
	VariableFsPath *string
	Content        *string
	IsDirectory    bool
	IsHostFile     bool
	PreviewSuffix  bool
	ComposeStatus  *string
	Pending        bool // pending_initialization
	HasBackups     bool
	Touched        bool `json:"-"` // PHP saves the row on each parse, also without a change.
}

const (
	composeStatusActive   = "active"
	composeStatusDetached = "detached"
)

// Service is a service with its applications and databases.
type Service struct {
	Resource
	Type         string // service_type
	TemplatePort *int   // port of the service template
	Parts        []*Part
	MovedDomains []MovedDomains
}

// MovedDomains tells the caller to move the managed DNS records too.
type MovedDomains struct{ From, To *Part }

// Part is a ServiceApplication or a ServiceDatabase.
type Part struct {
	Storages
	ID                  int
	UUID                string
	Name                string
	HumanName           *string
	IsDatabase          bool
	Image               *string
	IsMigrated          bool
	IsRemoved           bool // is_removed_from_compose
	ExcludeFromStatus   bool
	LogDrain            bool
	Ports               *string
	FQDN                *string
	DomainPortOverrides *php.Array // domain without port => port
	DomainEndpoints     *php.Array // domain => endpoint key
	NoindexDomains      []string
	DomainDNSStatuses   *php.Array
	IsDomainRemoved     bool
	Redirect            *string
	ForceHTTPS          bool
	PermanentRedirect   bool
	Gzip                bool
	StripPrefix         bool
	CertificateResolver *string
	Touched             bool `json:"-"` // PHP saves the row on each parse, also without a change.
}

// Application is a Compose application.
type Application struct {
	Resource
	Storages
	BuildPack             string
	FQDN                  *string
	DomainPortOverrides   *php.Array
	NoindexDomains        []string
	ComposeDomains        *string // docker_compose_domains, JSON text
	ImageOverrides        *php.Array
	GitBranch             string
	PreviewURLTemplate    string
	Previews              []*Preview
	Databases             []*Database
	Settings              ApplicationSettings
	BasicAuth             *BasicAuthSettings // nil when it is off
	IPAllowlist           string
	UsePullRequestCompose bool // the preview deploys the Compose file of its pull request
}

type ApplicationSettings struct {
	ForceHTTPS                 bool
	PermanentRedirect          bool
	Gzip                       bool
	StripPrefix                bool
	LogDrain                   bool
	ConnectToDockerNetwork     bool
	ConsistentContainerName    bool
	CustomInternalName         string
	CustomContainerNamePrefix  string
	ProductionValuesInPreviews bool // use_production_values_in_previews
	PublicPreviews             bool // previews are enabled and public
	RawComposeDeployment       bool
	CertificateResolver        *string
}

// Preview is an ApplicationPreview.
type Preview struct {
	ID                   int
	PullRequestID        int
	FQDN                 *string
	DomainPortOverrides  *php.Array
	ComposeDomains       *string
	KeepsProductionValue bool // keeps_production_values
}

// Database is a database of a Compose application that Coolify can back up.
type Database struct {
	ID             int
	Name           string
	Image          *string
	CustomType     *string
	IsRemoved      bool
	DisableBackups bool // the caller disables the scheduled backups
}

const configurationDirectory = "/data/coolify"

// parsing is (int) $resource->compose_parsing_version.
func (r *Resource) parsing() int {
	if r.ParsingVersion == "" {
		return 6
	}
	return php.Int(r.ParsingVersion)
}

// IsLegacy tells whether parseDockerComposeFile() parses the resource.
func (r *Resource) IsLegacy() bool { return r.parsing() < 3 }

// directory is the directory of "./" sources on the server. Services before version 4 use the one of the applications.
func (r *Resource) directory() string {
	if r.isApplication || r.parsing() < 4 {
		return configurationDirectory + "/applications/" + r.UUID
	}
	return configurationDirectory + "/services/" + r.UUID
}

func (r *Resource) warn(warning string) {
	if !slices.Contains(r.Warnings, warning) {
		r.Warnings = append(r.Warnings, warning)
	}
}

// hostPath is devHostDockerPath().
func (s *Server) hostPath(path string) string {
	for _, mount := range s.HostPaths {
		if path == mount.Container || strings.HasPrefix(path, mount.Container+"/") {
			return mount.Host + path[len(mount.Container):]
		}
	}
	return path
}
