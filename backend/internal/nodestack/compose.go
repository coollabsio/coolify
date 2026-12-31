// Package nodestack has the Docker Compose stacks of a cluster. Each service of the file is an application of package workload.
//
// No function here checks a session. The comment of each exported function says what its caller must check.
package nodestack

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/isolation"
	"app/internal/workload"
)

func refuse(format string, args ...any) error {
	return &workload.Refusal{Message: fmt.Sprintf(format, args...)}
}

// definition is a service of the Compose file as it is written.
type definition struct {
	name string
	*php.Array
}

func (d definition) filled(key string) bool { return !php.Blank(d.Get(key)) }

// File is a parsed Compose file.
type File struct {
	services []definition
	includes bool // It reads other Compose files.
}

// Parse reads the services of a Compose file.
func Parse(source string) (*File, error) {
	document, err := compose.ParseDocument(source)
	if err != nil {
		return nil, refuse("The Compose file is not valid YAML: %s", err)
	}
	top, _ := document.(*php.Array)
	var services *php.Array
	if top != nil {
		services, _ = top.Get("services").(*php.Array)
	}
	if services.Len() == 0 {
		return nil, refuse("The Compose file has no services.")
	}
	file := &File{includes: !php.Blank(top.Get("include"))}
	for _, key := range services.Keys() {
		service, _ := services.Get(key).(*php.Array)
		if service == nil {
			service = php.NewArray()
		}
		file.services = append(file.services, definition{php.String(key), service})
	}
	return file, nil
}

func (f *File) service(name string) (definition, bool) {
	at := slices.IndexFunc(f.services, func(d definition) bool { return d.name == name })
	if at < 0 {
		return definition{}, false
	}
	return f.services[at], true
}

// running are the services that Compose starts without a selected profile.
func (f *File) running() []definition {
	return slices.DeleteFunc(slices.Clone(f.services), func(d definition) bool { return d.filled("profiles") })
}

// Features are the parts of a Compose file that every server of the cluster supports.
type Features struct {
	UnderscoreNames, PublishedPorts, ContainerSocket, User, RuntimeOptions, RuntimeOptionsV2 bool
}

// AllFeatures is a cluster with a current Sentinel on every server.
var AllFeatures = Features{true, true, true, true, true, true}

var (
	runtimeOptionKeys   = []string{"shm_size", "ulimits", "tmpfs", "stop_grace_period", "tty", "stdin_open"}
	runtimeOptionV2Keys = []string{"read_only", "pids_limit"}
	isolationKeys       = []string{"cap_add", "cap_drop", "security_opt", "sysctls"}

	// Host files that a Node does not mount, because the container has its own.
	ignoredHostPaths = map[string]string{
		"/etc/localtime": "is not mounted on Nodes. Set the TZ variable for the time zone.",
		"/etc/timezone":  "is not mounted on Nodes. Set the TZ variable for the time zone.",
		"/dev/urandom":   "is not mounted on Nodes. The container has its own random devices.",
		"/dev/random":    "is not mounted on Nodes. The container has its own random devices.",
	}
	// Host paths with content of the server. A volume does not have that content.
	systemHostPaths = []string{"/proc", "/sys", "/dev", "/run", "/var/run", "/etc", "/var/lib/docker", "/var/lib/containers", "/var/lib/coolify", "/data/coolify"}
)

// Unavailable tells why the file cannot run on Nodes, or is empty. A file from Git has the directory of the file in its repository. Only
// such a file can build images.
func (f *File) Unavailable(features Features, git *Git) string {
	if git != nil && f.includes {
		return "The Compose file includes other Compose files (include)."
	}
	for _, service := range f.services {
		if reason := service.unavailable(features, git); reason != "" {
			return "The service " + service.name + " " + reason + "."
		}
		for _, entry := range service.volumesFrom() {
			if entry.container {
				return "The service " + service.name + " mounts the volumes of the container " + entry.service + " (volumes_from), which is not a service of this stack."
			}
			if other, ok := f.service(entry.service); !ok || other.Len() == 0 {
				return "The service " + service.name + " mounts the volumes of " + entry.service + " (volumes_from), which is not a service of this stack."
			}
		}
	}
	return ""
}

func needs(keys []string, capability string) string {
	verb := "need"
	if len(keys) == 1 {
		verb = "needs"
	}
	return "sets " + strings.Join(keys, ", ") + ", which " + verb + " Sentinel with " + capability + " on every server of the cluster"
}

func (d definition) unavailable(features Features, git *Git) string {
	if !validServiceName(d.name, features.UnderscoreNames) {
		if features.UnderscoreNames || !validServiceName(d.name, true) {
			return "has a name that is not a DNS label (letters, digits, and -)"
		}
		return "has a name with _, which needs Sentinel with discovery.names.underscore.v1 on every server of the cluster"
	}
	set := func(key string) bool {
		switch value := d.Get(key).(type) {
		case nil:
			return false
		case bool:
			return value
		case string:
			return value != ""
		case *php.Array:
			return value.Len() > 0
		}
		return true
	}
	builds := git != nil && d.filled("build")
	switch {
	case set("privileged"):
		return "runs privileged, which Nodes do not allow, because it gives the container root on its server"
	case set("devices"):
		return "uses host devices"
	case set("network_mode"):
		return "sets network_mode, which Nodes do not allow: each container on a Node has its own network, and the host network shares the ports and the firewall of the server"
	case set("pid"):
		return "shares a PID namespace (pid), which Nodes do not allow, because the container then sees the processes of its server or of another container"
	case set("ports") && !features.PublishedPorts:
		return "publishes ports, which needs Sentinel with network.firewall.published_ports.v1 on every server of the cluster"
	case set("build") && !builds:
		return "builds an image (build)"
	case !features.User && d.Get("user") != nil && d.Get("user") != "":
		return "sets user:, which needs Sentinel with workload.user.v1 on every server of the cluster"
	}
	unset := func(key string) bool { return !set(key) }
	if keys := slices.DeleteFunc(slices.Clone(runtimeOptionKeys), unset); len(keys) > 0 && !features.RuntimeOptions {
		return needs(keys, "workload.runtime_options.v1")
	}
	if !features.RuntimeOptionsV2 {
		if keys := slices.DeleteFunc(slices.Clone(runtimeOptionV2Keys), func(key string) bool { return !set(key) || d.Get(key) == "false" }); len(keys) > 0 {
			return needs(keys, "workload.runtime_options.v2")
		}
		if keys := slices.DeleteFunc(slices.Clone(isolationKeys), func(key string) bool { return !d.filled(key) }); len(keys) > 0 {
			return needs(keys, "workload.runtime_options.v2")
		}
	}
	if err := d.isolation((&File{services: []definition{d}}).defaults(), apiwrite.M()); err != nil {
		return err.Error()
	}
	if extends, _ := d.Get("extends").(*php.Array); git != nil && extends != nil && !php.Blank(extends.Get("file")) {
		return "extends a service of another Compose file (extends.file)"
	}
	if builds {
		if _, err := readBuild(d.Get("build"), git.Directory); err != nil {
			return err.Error()
		}
	} else if !d.filled("image") {
		return "has no image"
	}
	mounts, err := d.mounts()
	if err != nil {
		return "has a wrong volume: " + strings.TrimSuffix(err.Error(), ".")
	}
	for _, mount := range mounts {
		if mount.kind == socketMount && !features.ContainerSocket {
			return "mounts the Docker socket, which needs Sentinel with workload.container_socket.v1 on every server of the cluster"
		}
		if mount.kind == hostMount && ignoredHostPath(mount.source) == "" {
			if refusal := hostPathRefusal(mount.source, mounts); refusal != "" {
				return refusal
			}
		}
	}
	return ""
}

// AdminOnly tells why only a team admin or owner may create, change or deploy the stack, or is empty: a service mounts the Docker
// socket, or uses an isolation option for an admin.
func (f *File) AdminOnly() string {
	for _, service := range f.services {
		mounts, _ := service.mounts()
		if hasSocket(mounts) {
			return "The service " + service.name + " mounts the Docker socket, which controls every container on its server. Only a team admin or owner can create, change, or deploy it."
		}
	}
	variables := f.defaults()
	for _, service := range f.services {
		options := apiwrite.M()
		if service.isolation(variables, options) != nil {
			continue // Unavailable refuses the value.
		}
		if refusal := isolation.Refusal(options, "This stack: the service "+service.name); refusal != "" {
			return refusal
		}
	}
	return ""
}

var (
	plainName      = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	underscoreName = regexp.MustCompile(`^[a-z0-9]([a-z0-9_-]{0,61}[a-z0-9])?$`)
)

// validServiceName checks that "<service>.<stack>.coolify.internal" works. Compose names often have "_".
func validServiceName(name string, underscore bool) bool {
	if underscore {
		return underscoreName.MatchString(strings.ToLower(name))
	}
	return plainName.MatchString(strings.ToLower(name))
}

const (
	namedMount    = "named"    // A Compose volume. An anonymous one has no source.
	relativeMount = "relative" // A path in the directory of the stack, which becomes a volume.
	contentMount  = "content"  // A file with its content.
	hostMount     = "host"     // An absolute path of the server.
	socketMount   = "socket"   // The Docker or Podman socket.
	tmpfsMount    = "tmpfs"
)

type mount struct {
	kind, source, target, content string
	readOnly                      bool
}

func hasSocket(mounts []mount) bool {
	return slices.ContainsFunc(mounts, func(m mount) bool { return m.kind == socketMount })
}

// items is the (array) cast: a list of one value for a scalar.
func items(value any) []any {
	switch value := value.(type) {
	case nil:
		return nil
	case *php.Array:
		return value.Values()
	}
	return []any{value}
}

func (d definition) mounts() ([]mount, error) {
	var list []mount
	for _, item := range items(d.Get("volumes")) {
		switch volume := item.(type) {
		case string:
			source, target, mode, err := compose.SplitVolume(volume)
			if err != nil {
				return nil, err
			}
			m := mount{kind: namedMount, target: target, readOnly: strings.Contains(mode, "ro")}
			if source != target || strings.Contains(volume, ":") {
				m.kind, m.source = sourceKind(source), compose.VolumeSource(source)
			}
			list = append(list, m)
		case *php.Array:
			if m, ok := longMount(volume); ok {
				list = append(list, m)
			}
		}
	}
	return list, nil
}

func longMount(volume *php.Array) (m mount, ok bool) {
	m = mount{target: php.String(volume.Get("target")), source: php.String(volume.Get("source")), readOnly: php.Truthy(volume.Get("read_only"))}
	if m.target == "" {
		return m, false
	}
	kind := "volume"
	if volume.Get("type") != nil {
		kind = php.String(volume.Get("type"))
	}
	directory := volume.Get("isDirectory")
	if directory == nil {
		directory = volume.Get("is_directory")
	}
	switch {
	case kind == "tmpfs":
		return mount{kind: tmpfsMount, target: m.target}, true
	case kind == "volume":
		m.kind = namedMount
		if php.Blank(m.source) {
			m.source = ""
		}
	case volume.Get("content") != nil && !php.Truthy(directory):
		m.kind, m.content = contentMount, php.String(volume.Get("content"))
	case php.Blank(m.source):
		return m, false
	default:
		m.kind, m.source = sourceKind(m.source), compose.VolumeSource(m.source)
	}
	return m, true
}

func sourceKind(source string) string {
	source = compose.VolumeSource(source)
	switch {
	case strings.Contains(source, "docker.sock"), strings.Contains(source, "podman.sock"):
		return socketMount
	case strings.HasPrefix(source, "."):
		return relativeMount
	case strings.HasPrefix(source, "/"), strings.HasPrefix(source, "~"), strings.HasPrefix(source, "$"):
		return hostMount
	}
	return namedMount
}

type volumesFrom struct {
	service             string
	readOnly, container bool
}

// volumesFrom reads "service", "service:ro", "service:rw" and "container:<name>".
func (d definition) volumesFrom() []volumesFrom {
	var list []volumesFrom
	for _, item := range items(d.Get("volumes_from")) {
		entry := strings.TrimSpace(php.String(item))
		if entry == "" {
			continue
		}
		name, container := strings.CutPrefix(entry, "container:")
		from := volumesFrom{service: name, container: container}
		if at := strings.LastIndex(name, ":"); at >= 0 {
			if mode := strings.ToLower(name[at+1:]); mode == "ro" || mode == "rw" {
				from.service, from.readOnly = name[:at], mode == "ro"
			}
		}
		list = append(list, from)
	}
	return list
}

// cleanPath gives "a/c" for "a/./b/../c". ok is false when the path goes above the root.
func cleanPath(path string) (clean string, ok bool) {
	var segments []string
	for segment := range strings.SplitSeq(path, "/") {
		switch segment {
		case "", ".":
		case "..":
			if len(segments) == 0 {
				return "", false
			}
			segments = segments[:len(segments)-1]
		default:
			segments = append(segments, segment)
		}
	}
	return strings.Join(segments, "/"), true
}

// ignoredHostPath is the note for a host path that a Node does not mount, or is empty.
func ignoredHostPath(source string) string {
	if path, ok := cleanPath(source); ok && ignoredHostPaths["/"+path] != "" {
		return "The host path " + source + " " + ignoredHostPaths["/"+path]
	}
	return ""
}

// hostPathRefusal tells why a Node cannot mount the host path, or is empty when the path becomes a volume of the stack.
func hostPathRefusal(source string, mounts []mount) string {
	if strings.HasPrefix(source, "~") || strings.Contains(source, "$") {
		return "mounts the host path " + source + ". Nodes cannot resolve a path with ~ or a variable"
	}
	path, ok := cleanPath(source)
	if !ok || path == "" {
		return "mounts the host path " + source + ", which is the root of its server"
	}
	if under("/"+path, systemHostPaths) {
		return "mounts the host path " + source + ", which has content of its server. A volume of the stack does not give that content"
	}
	if hasSocket(mounts) {
		return "mounts the host path " + source + " and the Docker socket. The containers that it starts through the socket use the same host path, so a volume of the stack breaks them"
	}
	return ""
}

func under(path string, directories []string) bool {
	return slices.ContainsFunc(directories, func(directory string) bool {
		return path == directory || strings.HasPrefix(path, directory+"/")
	})
}

// Git tells that the Compose file is in a repository.
type Git struct {
	Directory string // Of the Compose file. Empty is the root of the repository.
}

// Build is what the cluster builds for a service from Git.
type Build struct {
	Context    string // Relative to the root of the repository. Empty is the root.
	Dockerfile string // Relative to Context.
	Args       map[string]string
	Target     string
}

type rawBuild struct {
	Build
	args  any
	notes []string
}

var remoteContext = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://|^[^/]+@[^/:]+:|^git@`)

// readBuild resolves "build:" in the repository. The context is relative to the Compose file, and the Dockerfile to the context. An
// error follows "The service <name>".
func readBuild(value any, directory string) (*rawBuild, error) {
	build, ok := value.(*php.Array)
	if path, isText := value.(string); isText {
		build, ok = php.Map("context", path), true
	}
	if !ok {
		return nil, errors.New("has a build that is not a path or a map")
	}
	for _, unsupported := range [][2]string{
		{"dockerfile_inline", "has an inline Dockerfile (build.dockerfile_inline)"},
		{"additional_contexts", "uses additional build contexts (build.additional_contexts)"},
		{"ssh", "forwards SSH to the build (build.ssh)"},
		{"secrets", "uses build secrets (build.secrets)"},
	} {
		if !php.Blank(build.Get(unsupported[0])) {
			return nil, errors.New(unsupported[1])
		}
	}
	or := func(key, fallback string) string {
		if value := strings.TrimSpace(php.String(build.Get(key))); value != "" {
			return value
		}
		return fallback
	}
	context, dockerfile := or("context", "."), or("dockerfile", "Dockerfile")
	if remoteContext.MatchString(context) {
		return nil, fmt.Errorf("builds from a remote context (%s)", context)
	}
	path, inside := cleanPath(directory + "/" + context)
	if !inside || strings.HasPrefix(context, "/") || strings.HasPrefix(context, "~") || strings.Contains(context, "$") {
		return nil, fmt.Errorf("builds from a context outside the repository (%s)", context)
	}
	file, inside := cleanPath(path + "/" + dockerfile)
	relative, below := file, true
	if path != "" {
		relative, below = strings.CutPrefix(file, path+"/")
	}
	if !inside || !below || relative == "" || strings.HasPrefix(dockerfile, "/") {
		return nil, fmt.Errorf("has a Dockerfile outside its build context (%s). The Node builder needs it inside the context", dockerfile)
	}
	raw := &rawBuild{Build: Build{Context: path, Dockerfile: relative}, args: build.Get("args")}
	if !php.Blank(build.Get("target")) {
		raw.Target = php.String(build.Get("target"))
	}
	var ignored []string
	for _, key := range build.Keys() {
		if name := php.String(key); !slices.Contains([]string{"context", "dockerfile", "args", "target"}, name) {
			ignored = append(ignored, "build."+name)
		}
	}
	if len(ignored) > 0 {
		raw.notes = append(raw.notes, strings.Join(ignored, ", ")+" "+isOrAre(ignored)+" not supported on Nodes and ignored.")
	}
	return raw, nil
}

func isOrAre(list []string) string {
	if len(list) == 1 {
		return "is"
	}
	return "are"
}
