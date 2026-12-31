package nodestack

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/isolation"
	"app/internal/nodenetwork"
	"app/internal/workload"
)

// mappingVersion is in compose_mapping_version of a stack. A new version maps an unchanged file again.
const mappingVersion = 6

const (
	maxReplicas     = 50
	minMemory       = 4 << 20
	maxRuntimeBytes = 16 << 30
	maxUlimits      = 16
	maxTmpfs        = 8
	maxStopSeconds  = 600
	maxPids         = 4194304
	maxHealthLength = 4096
)

// Service is a service of the Compose file with its variables resolved.
type Service struct {
	Name        string
	Image       string // Empty when Build is set.
	Build       *Build
	Command     []string
	Environment map[string]string
	Routes      []nodenetwork.Route
	Ports       []workload.PortSpec
	HealthCheck *apiwrite.Map // Nil uses the one of the image.
	Restart     string
	Volumes     []Volume // Only this service mounts them.
	Shared      []Volume // Volumes of the stack.
	Files       []Mounted
	SocketPaths []string
	User        string
	Resources   *apiwrite.Map
	Options     *apiwrite.Map
	DependsOn   []Dependency
	Replicas    int64
	Notes       []string
}

// Dependency is a service that must be started, healthy or completed first.
type Dependency struct{ Service, Condition string }

const (
	afterStart   = "service_started"
	afterHealthy = "service_healthy"
	afterSuccess = "service_completed_successfully"
)

// Services maps each service that Compose starts without a profile. shared are the keys of volumes that stay volumes of the stack, also
// when only one service mounts them.
func (f *File) Services(values map[string]string, git *Git, shared map[string]bool) ([]*Service, error) {
	variables := f.defaults()
	maps.Copy(variables, values)
	storage, err := f.storage(shared)
	if err != nil {
		return nil, err
	}
	once := map[string]bool{} // Another service waits until it ends.
	for _, service := range f.services {
		for _, dependency := range dependencies(service.Get("depends_on")) {
			once[dependency.Service] = once[dependency.Service] || dependency.Condition == afterSuccess
		}
	}
	var services []*Service
	files, size := 0, 0
	for _, definition := range f.running() {
		service, err := definition.mapped(variables, git, storage[definition.name])
		if err != nil {
			return nil, refuse("The service %s %s.", definition.name, strings.TrimSuffix(err.Error(), "."))
		}
		if once[service.Name] {
			service.Restart = "no"
		}
		for _, file := range service.Files {
			files++
			size += len(file.Content)
		}
		services = append(services, service)
	}
	if files > maxFiles || size > maxFilesSize {
		return nil, refuse("A stack can have at most %d file mounts and 4 MiB of file content.", maxFiles)
	}
	return services, nil
}

// mapped gives an error that follows "The service <name>".
func (d definition) mapped(variables map[string]string, git *Git, storage *storage) (*Service, error) {
	s := &Service{
		Name: d.name, Environment: resolvePairs(d.Get("environment"), variables), Routes: routes(d, variables),
		HealthCheck: healthCheck(d.Get("healthcheck"), variables), Restart: restartPolicy(d.Get("restart")),
		Volumes: storage.own, Shared: storage.shared, Files: storage.files, SocketPaths: storage.socketPaths(),
		Resources: apiwrite.M(), Options: apiwrite.M(), DependsOn: dependencies(d.Get("depends_on")),
	}
	if err := d.resources(s, variables); err != nil {
		return nil, err
	}
	d.noteIgnored(s)

	s.Command = words(d.Get("command"), variables)
	if entrypoint := words(d.Get("entrypoint"), variables); len(entrypoint) > 0 {
		s.Command = append(entrypoint, s.Command...)
		s.note("The entrypoint runs as the command, after the entrypoint of the image.")
	}
	if hasProxyLabels(d.Get("labels")) {
		s.note("Proxy labels are ignored on Nodes. Use the domain settings of the service.")
	}
	used := slices.Clone(s.SocketPaths)
	for _, volume := range slices.Concat(s.Volumes, s.Shared) {
		used = append(used, volume.Path)
	}
	for _, file := range s.Files {
		used = append(used, file.Path)
	}
	if err := d.runtimeOptions(s, variables, used); err != nil {
		return nil, err
	}
	if err := d.isolation(variables, s.Options); err != nil {
		return nil, err
	}
	if err := d.runtimeOptionsV2(s, variables); err != nil {
		return nil, err
	}
	if values := isolation.AdminValues(s.Options); len(values) > 0 {
		verb := "need"
		if len(values) == 1 {
			verb = "needs"
		}
		s.note(strings.Join(values, ", ") + " " + verb + " a team admin or owner to create, change, or deploy this service.")
	}
	d.ports(s, variables)
	var err error
	if s.Replicas, err = d.replicas(variables, len(s.Volumes)+len(s.Shared)+len(s.Ports) > 0); err != nil {
		return nil, err
	}
	if s.User, err = d.user(variables); err != nil {
		return nil, err
	}
	if git != nil && d.filled("build") {
		raw, err := readBuild(d.Get("build"), git.Directory)
		if err != nil {
			return nil, err
		}
		s.Build = &raw.Build
		s.Build.Args, s.Build.Target = resolvePairs(raw.args, variables), interpolate(raw.Target, variables)
		s.Notes = append(s.Notes, raw.notes...)
		if d.filled("image") {
			s.note("The image name is ignored: Coolify builds the image and names it itself.")
		}
	} else if s.Image, err = workload.QualifiedImage(interpolate(php.String(d.Get("image")), variables)); err != nil {
		return nil, fmt.Errorf("has a wrong image: %w", err)
	}
	s.Notes = append(s.Notes, storage.notes...)
	return s, nil
}

func (s *Service) note(text string) { s.Notes = append(s.Notes, text) }

// Configuration is the first revision of the service.
func (s *Service) Configuration() *apiwrite.Map {
	configuration := apiwrite.M()
	if len(s.Command) > 0 {
		configuration.Set("command", s.Command)
	}
	configuration.Set("restart_policy", s.Restart)
	if len(s.Files) > 0 {
		files := make([]any, len(s.Files))
		for i, file := range s.Files {
			files[i] = file.setting()
		}
		configuration.Set("files", files)
	}
	if len(s.SocketPaths) > 0 {
		configuration.Set("container_socket_paths", s.SocketPaths)
	}
	if s.User != "" {
		configuration.Set("user", s.User)
	}
	if s.Resources.Len() > 0 {
		configuration.Set("resources", s.Resources)
	}
	if s.Options.Len() > 0 {
		configuration.Set("runtime_options", s.Options)
	}
	return configuration
}

// filledKeys are the keys with a value, without the known ones.
func filledKeys(array *php.Array, prefix string, known ...string) []string {
	var keys []string
	for _, key := range array.Keys() {
		if name := php.String(key); !php.Blank(array.Get(key)) && !slices.Contains(known, name) {
			keys = append(keys, prefix+name)
		}
	}
	return keys
}

func (d definition) noteIgnored(s *Service) {
	var ignored []string
	hint := ""
	for _, key := range []string{"memswap_limit", "ipc", "userns_mode", "working_dir", "env_file", "secrets", "configs"} {
		if !d.filled(key) {
			continue
		}
		ignored = append(ignored, key)
		if key == "env_file" || key == "secrets" || key == "configs" {
			hint = " Set the values in the environment or as file mounts of the service."
		}
	}
	if len(ignored) > 0 {
		s.note(strings.Join(ignored, ", ") + " " + isOrAre(ignored) + " ignored on Nodes." + hint)
	}
}

func cpus(value any, variables map[string]string) (float64, bool) {
	if text, ok := value.(string); ok {
		value = interpolate(text, variables)
	}
	number := php.Float(value)
	return number, php.IsNumeric(value) && number >= 0.01 && number <= 1024
}

func memory(value any, variables map[string]string) (int64, bool) {
	size, ok := bytes(resolve(value, variables))
	return size, ok && size >= minMemory
}

// resources reads deploy.resources, and then the older keys of the service for what it does not set.
func (d definition) resources(s *Service, variables map[string]string) error {
	deploy, _ := d.Get("deploy").(*php.Array)
	ignored := filledKeys(deploy, "deploy.", "resources", "replicas")
	resources, _ := deploy.Get("resources").(*php.Array)
	ignored = append(ignored, filledKeys(resources, "deploy.resources.", "limits", "reservations")...)

	type source struct {
		value               any
		name, field, wanted string
	}
	var sources []source
	for _, group := range [][3]string{{"limits", "cpu_limit", "memory_limit_bytes"}, {"reservations", "cpu_reservation", "memory_reservation_bytes"}} {
		values, _ := resources.Get(group[0]).(*php.Array)
		prefix := "deploy.resources." + group[0] + "."
		ignored = append(ignored, filledKeys(values, prefix, "cpus", "memory")...)
		sources = append(sources, source{value: values.Get("cpus"), name: prefix + "cpus", field: group[1]}, source{value: values.Get("memory"), name: prefix + "memory", field: group[2]})
	}
	for _, key := range [][2]string{{"cpus", "cpu_limit"}, {"mem_limit", "memory_limit_bytes"}, {"mem_reservation", "memory_reservation_bytes"}} {
		sources = append(sources, source{value: d.Get(key[0]), name: key[0], field: key[1]})
	}
	for _, from := range sources {
		if php.Blank(from.value) || s.Resources.Has(from.field) {
			continue
		}
		if strings.HasPrefix(from.field, "cpu") {
			count, ok := cpus(from.value, variables)
			if !ok {
				return fmt.Errorf("sets %s to a value that is not 0.01 to 1024 CPUs", from.name)
			}
			s.Resources.Set(from.field, count)
			continue
		}
		size, ok := memory(from.value, variables)
		if !ok {
			return fmt.Errorf("sets %s to a value that is not a size of at least 4 MiB, for example 512m", from.name)
		}
		s.Resources.Set(from.field, size)
	}
	over := func(reservation, limit string) bool {
		return s.Resources.Has(reservation) && s.Resources.Has(limit) && apiwrite.Float(s.Resources.Get(reservation)) > apiwrite.Float(s.Resources.Get(limit))
	}
	if over("cpu_reservation", "cpu_limit") {
		return errors.New("reserves more CPUs than its limit")
	}
	if over("memory_reservation_bytes", "memory_limit_bytes") {
		return errors.New("reserves more memory than its limit")
	}
	if len(ignored) > 0 {
		s.note(strings.Join(ignored, ", ") + " " + isOrAre(ignored) + " ignored on Nodes. Only deploy.replicas and the CPUs and memory of deploy.resources apply.")
	}
	return nil
}

var integer = regexp.MustCompile(`^[+-]?(0|[1-9]\d{0,17})$`)

// replicas is 1 for a service with a volume or a port, because each replica runs on its own server.
func (d definition) replicas(variables map[string]string, singleServer bool) (int64, error) {
	deploy, _ := d.Get("deploy").(*php.Array)
	value := deploy.Get("replicas")
	if php.Blank(value) {
		return 1, nil
	}
	text := php.String(resolve(value, variables))
	count, err := strconv.ParseInt(text, 10, 64)
	if err != nil || !integer.MatchString(text) || count < 1 || count > maxReplicas {
		return 0, fmt.Errorf("sets deploy.replicas to a value that is not 1 to %d", maxReplicas)
	}
	if count > 1 && singleServer {
		return 0, fmt.Errorf("sets deploy.replicas to %d, but a service with a volume or a published port keeps 1 replica, because each replica runs on its own server", count)
	}
	return count, nil
}

var byteSize = regexp.MustCompile(`(?i)^\s*(\d+(?:\.\d+)?)\s*([kmgt]?)b?\s*$`)

// bytes reads a size such as "128mb", "1g" or 1024, with 1024 as the unit.
func bytes(value any) (int64, bool) {
	if number, ok := value.(int); ok {
		return int64(number), number >= 0
	}
	text, _ := value.(string)
	match := byteSize.FindStringSubmatch(text)
	if match == nil {
		return 0, false
	}
	size, _ := strconv.ParseFloat(match[1], 64)
	if unit := strings.ToLower(match[2]); unit != "" {
		size *= math.Pow(1024, float64(strings.Index("kmgt", unit)+1))
	}
	return int64(size), size < math.MaxInt64
}

var (
	ulimitNames = []string{"nofile", "nproc", "memlock", "core", "stack", "msgqueue", "sigpending", "rtprio"}
	limitNumber = regexp.MustCompile(`^-?\d{1,18}$`)
	pidsNumber  = regexp.MustCompile(`^-?\d{1,8}$`)
)

func number(value any, pattern *regexp.Regexp) (int64, bool) {
	if number, ok := value.(int); ok {
		return int64(number), true
	}
	text, _ := value.(string)
	if !pattern.MatchString(text) {
		return 0, false
	}
	number, err := strconv.ParseInt(text, 10, 64)
	return number, err == nil
}

// flag reads true and false, also as text. A missing value is false.
func flag(value any) (on, ok bool) {
	switch value {
	case true, "true":
		return true, true
	case nil, false, "false", "":
		return false, true
	}
	return false, false
}

// runtimeOptions are the options of workload.runtime_options.v1. A missing key keeps the default of Podman.
func (d definition) runtimeOptions(s *Service, variables map[string]string, used []string) error {
	limit := apiwrite.Int(s.Resources.Get("memory_limit_bytes"))
	checkSize := func(name string, size int64) error {
		if size < 1 || size > maxRuntimeBytes {
			return fmt.Errorf("sets %s to more than 16 GiB or to 0", name)
		}
		if limit > 0 && size > limit {
			return fmt.Errorf("sets %s larger than its memory limit", name)
		}
		return nil
	}
	if value := resolve(d.Get("shm_size"), variables); !php.Blank(value) {
		size, ok := bytes(value)
		if !ok {
			return fmt.Errorf("sets shm_size: %s. Use a size, for example 256m or 1g", php.String(value))
		}
		if err := checkSize("shm_size", size); err != nil {
			return err
		}
		s.Options.Set("shm_size_bytes", size)
	}

	if d.filled("ulimits") {
		ulimits, _ := d.Get("ulimits").(*php.Array)
		if ulimits == nil || ulimits.IsList() {
			return errors.New("sets ulimits: to a value that is not a map of names")
		}
		if ulimits.Len() > maxUlimits {
			return fmt.Errorf("sets more than %d ulimits", maxUlimits)
		}
		var list []any
		for _, key := range ulimits.Keys() {
			name := php.String(key)
			if !slices.Contains(ulimitNames, name) {
				return fmt.Errorf("sets the ulimit %s, which Nodes do not support. Use %s", name, strings.Join(ulimitNames, ", "))
			}
			softValue, hardValue := ulimits.Get(key), ulimits.Get(key)
			if both, ok := softValue.(*php.Array); ok {
				softValue, hardValue = both.Get("soft"), both.Get("hard")
			}
			soft, softOK := number(resolve(softValue, variables), limitNumber)
			hard, hardOK := number(resolve(hardValue, variables), limitNumber)
			unlimited := hard == -1 && soft >= -1
			if !softOK || !hardOK || !unlimited && (soft < 0 || hard < soft) {
				return fmt.Errorf("sets the ulimit %s to an invalid value. Use a number, or soft and hard with soft not above hard; -1 is unlimited", name)
			}
			list = append(list, apiwrite.M("name", name, "soft", soft, "hard", hard))
		}
		s.Options.Set("ulimits", list)
	}

	if d.filled("tmpfs") {
		entries := items(d.Get("tmpfs"))
		if len(entries) > maxTmpfs {
			return fmt.Errorf("sets more than %d tmpfs mounts", maxTmpfs)
		}
		var list []any
		for _, entry := range entries {
			text, ok := resolve(entry, variables).(string)
			if !ok {
				return errors.New("sets tmpfs: to a value that is not a path")
			}
			path, options, _ := strings.Cut(text, ":")
			size := int64(0)
			for option := range strings.SplitSeq(options, ",") {
				if option == "" {
					continue
				}
				value, isSize := strings.CutPrefix(option, "size=")
				parsed, ok := bytes(value)
				if !isSize || !ok {
					return fmt.Errorf("sets the tmpfs option %s at %s. Nodes support only size=, for example /tmp:size=64m", option, path)
				}
				if err := checkSize("the size of the tmpfs at "+path, parsed); err != nil {
					return err
				}
				size = parsed
			}
			if !validMountPath(path) {
				return fmt.Errorf("mounts a tmpfs at %s, which cannot be a mount target on Nodes", path)
			}
			if slices.Contains(used, path) {
				return fmt.Errorf("mounts a tmpfs and another mount at %s", path)
			}
			used = append(used, path)
			list = append(list, apiwrite.M("path", path, "size_bytes", size))
		}
		s.Options.Set("tmpfs", list)
	}

	if value := resolve(d.Get("stop_grace_period"), variables); !php.Blank(value) {
		seconds, ok := duration(value)
		if !ok || seconds < 1 || seconds > maxStopSeconds {
			return fmt.Errorf("sets stop_grace_period: %s. Use 1s to 10m", php.String(value))
		}
		s.Options.Set("stop_timeout_seconds", seconds)
	}
	for _, key := range []string{"tty", "stdin_open"} {
		on, ok := flag(resolve(d.Get(key), variables))
		if !ok {
			return fmt.Errorf("sets %s: to a value that is not true or false", key)
		}
		if on {
			s.Options.Set(key, true)
		}
	}
	return nil
}

func (d definition) runtimeOptionsV2(s *Service, variables map[string]string) error {
	readOnly, ok := flag(resolve(d.Get("read_only"), variables))
	if !ok {
		return errors.New("sets read_only: to a value that is not true or false")
	}
	if readOnly {
		s.Options.Set("read_only", true)
	}
	if value := resolve(d.Get("pids_limit"), variables); value != nil && value != "" {
		limit, ok := number(value, pidsNumber)
		if !ok || limit != -1 && (limit < 1 || limit > maxPids) {
			return fmt.Errorf("sets pids_limit: to a value that is not -1 or 1 to %d", maxPids)
		}
		s.Options.Set("pids_limit", limit)
	}
	return nil
}

func (d definition) isolation(variables map[string]string, options *apiwrite.Map) error {
	texts := func(key string) (list []string) {
		if !d.filled(key) {
			return nil
		}
		for _, item := range items(d.Get(key)) {
			if text := strings.TrimSpace(interpolate(php.String(item), variables)); text != "" {
				list = append(list, text)
			}
		}
		return list
	}
	values := isolation.Values{CapAdd: texts("cap_add"), CapDrop: texts("cap_drop"), SecurityOpt: texts("security_opt")}
	sysctls, _ := d.Get("sysctls").(*php.Array)
	for _, key := range sysctls.Keys() {
		value := sysctls.Get(key)
		name, isName := key.(string)
		if !isName {
			var assigned string
			name, assigned, _ = strings.Cut(php.String(value), "=")
			value = assigned
		} else if on, isBool := value.(bool); isBool {
			value = 0
			if on {
				value = 1
			}
		}
		values.Sysctls = append(values.Sysctls, isolation.Sysctl{Name: strings.TrimSpace(name), Value: strings.TrimSpace(interpolate(php.String(value), variables))})
	}
	return isolation.Parse(values, options)
}

var userPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,31})?$`)

// user is empty for the user of the image.
func (d definition) user(variables map[string]string) (string, error) {
	value := d.Get("user")
	if value != nil && !php.IsString(value) && !php.IsInt(value) {
		return "", errors.New("sets user: to a value that is not a name or a uid")
	}
	user := strings.TrimSpace(interpolate(php.String(value), variables))
	if user != "" && !userPattern.MatchString(user) {
		return "", fmt.Errorf("sets user: %s. Use a user name or a uid, with an optional group name or gid, for example 1000:1000", user)
	}
	return user, nil
}

// hasProxyLabels finds Traefik and Caddy labels. The domain settings of the service replace them.
func hasProxyLabels(value any) bool {
	labels, _ := value.(*php.Array)
	for _, key := range labels.Keys() {
		name := php.String(key)
		if labels.IsList() {
			name, _, _ = strings.Cut(php.String(labels.Get(key)), "=")
		}
		name = strings.ToLower(strings.TrimSpace(name))
		if strings.HasPrefix(name, "traefik.") || strings.HasPrefix(name, "caddy") {
			return true
		}
	}
	return false
}

func isPort(value string) bool {
	port, err := strconv.ParseUint(value, 10, 16)
	return err == nil && port > 0
}

// ports publishes "HOST:CONTAINER[/PROTOCOL]" and the long syntax. An entry that a Node cannot publish gets a note.
func (d definition) ports(s *Service, variables map[string]string) {
	text := func(value any) string { return strings.TrimSpace(interpolate(php.String(value), variables)) }
	for _, entry := range items(d.Get("ports")) {
		var label, hostIP, host, container string
		protocol := "tcp"
		if long, ok := entry.(*php.Array); ok {
			hostIP, host, container = text(long.Get("host_ip")), text(long.Get("published")), text(long.Get("target"))
			label = "target " + container
			if long.Get("protocol") != nil {
				protocol = text(long.Get("protocol"))
			}
		} else {
			label = text(entry)
			mapping, suffix, hasProtocol := strings.Cut(label, "/")
			if hasProtocol {
				protocol = suffix
			}
			parts := strings.Split(mapping, ":")
			container = parts[len(parts)-1]
			if len(parts) > 1 {
				host = parts[len(parts)-2]
			}
			if len(parts) > 2 {
				hostIP = strings.Join(parts[:len(parts)-2], ":")
			}
		}
		protocol = strings.ToLower(protocol)
		reason := ""
		switch {
		case hostIP != "" && hostIP != "0.0.0.0":
			reason = "it binds the host address " + hostIP + ", and every server of the cluster publishes on all its addresses"
		case strings.Contains(host+container, "-"):
			reason = "it is a port range"
		case host == "":
			reason = "it has no host port"
		case protocol != "tcp" && protocol != "udp":
			reason = "the protocol " + protocol + " is not TCP or UDP"
		case !isPort(host) || !isPort(container):
			reason = "it is not a port between 1 and 65535"
		}
		if reason != "" {
			s.note("The port " + label + " is not published: " + reason + ".")
			continue
		}
		port := workload.PortSpec{Protocol: protocol, Host: int64(php.Int(host)), Container: int64(php.Int(container))}
		if !slices.ContainsFunc(s.Ports, func(other workload.PortSpec) bool {
			return other.Protocol == port.Protocol && other.Host == port.Host && other.Container == port.Container
		}) {
			s.Ports = append(s.Ports, port)
		}
	}
	slices.SortStableFunc(s.Ports, func(a, b workload.PortSpec) int {
		if a.Protocol != b.Protocol {
			return strings.Compare(a.Protocol, b.Protocol)
		}
		return int(a.Host - b.Host)
	})
}

var lineEnds = regexp.MustCompile(`\s*[\r\n]+\s*`)

// healthCheck is the Compose health check with the fields of a workload. "NONE" and "disable: true" give nil.
func healthCheck(value any, variables map[string]string) *apiwrite.Map {
	check, _ := value.(*php.Array)
	if check == nil || check.Get("disable") == true || !check.Has("test") {
		return nil
	}
	var command string
	if test, ok := check.Get("test").(*php.Array); ok {
		if test.Len() == 0 {
			return nil
		}
		parts := make([]string, test.Len()-1)
		for i, part := range test.Values()[1:] {
			parts[i] = php.String(part)
		}
		switch strings.ToUpper(php.String(test.Values()[0])) {
		case "CMD-SHELL":
			command = interpolate(strings.Join(parts, " "), variables)
		case "CMD": // It runs without a shell, so an image without /bin/sh keeps its health check.
			for i := range parts {
				parts[i] = interpolate(parts[i], variables)
			}
			var text strings.Builder
			encoder := json.NewEncoder(&text)
			encoder.SetEscapeHTML(false)
			if encoder.Encode(parts) != nil {
				return nil
			}
			command = text.String()
		}
	} else {
		command = interpolate(php.String(check.Get("test")), variables)
	}
	command = strings.TrimSpace(lineEnds.ReplaceAllString(strings.TrimSpace(command), " "))
	if command == "" || len(command) > maxHealthLength {
		return nil
	}
	retries := int64(3)
	if check.Get("retries") != nil {
		retries = int64(php.Int(check.Get("retries")))
	}
	return apiwrite.M("command", command, "description", command,
		"interval_seconds", seconds(check.Get("interval"), 30, 1), "timeout_seconds", seconds(check.Get("timeout"), 30, 1),
		"retries", min(max(retries, 1), 100), "start_period_seconds", seconds(check.Get("start_period"), 0, 0))
}

var (
	durationPart = regexp.MustCompile(`(\d+(?:\.\d+)?)(h|ms|m|s|us|ns)`)
	wholeTime    = regexp.MustCompile(`^(\d+(?:\.\d+)?(h|ms|m|s|us|ns))+$`)
	unitSeconds  = map[string]float64{"h": 3600, "m": 60, "s": 1, "ms": 0.001}
)

func sumSeconds(text string) int64 {
	total := 0.0
	for _, part := range durationPart.FindAllStringSubmatch(text, -1) {
		amount, _ := strconv.ParseFloat(part[1], 64)
		total += amount * unitSeconds[part[2]]
	}
	return int64(math.Ceil(min(total, 1e9)))
}

// seconds reads a duration of a health check, such as "1m30s" or 10, up to an hour.
func seconds(value any, fallback, least int64) int64 {
	if value == nil || value == "" {
		return fallback
	}
	result := int64(0)
	if php.IsNumeric(value) {
		result = int64(php.Int(value))
	} else {
		result = sumSeconds(php.String(value))
	}
	return min(max(result, least), 3600)
}

func duration(value any) (int64, bool) {
	if result, ok := number(value, limitNumber); ok {
		return result, true
	}
	text, _ := value.(string)
	return sumSeconds(text), wholeTime.MatchString(text)
}

func restartPolicy(value any) string {
	policy := strings.ToLower(strings.TrimSpace(php.String(value)))
	switch {
	case value == true || policy == "always":
		return "always"
	case value == false || policy == "no":
		return "no"
	case strings.HasPrefix(policy, "on-failure"):
		return "on-failure"
	}
	return "unless-stopped"
}

func dependencies(value any) []Dependency {
	array, ok := value.(*php.Array)
	if !ok {
		array = php.List(items(value)...)
	}
	var list []Dependency
	for _, key := range array.Keys() {
		dependency := Dependency{php.String(key), afterStart}
		if _, isIndex := key.(int); isIndex {
			dependency.Service = php.String(array.Get(key))
		} else if options, ok := array.Get(key).(*php.Array); ok {
			if condition := php.String(options.Get("condition")); condition == afterHealthy || condition == afterSuccess {
				dependency.Condition = condition
			}
		}
		if at := slices.IndexFunc(list, func(d Dependency) bool { return d.Service == dependency.Service }); at >= 0 {
			list[at] = dependency
		} else {
			list = append(list, dependency)
		}
	}
	return list
}

// words are the arguments of a "command" or "entrypoint": a list as written, or a text that is split like a shell does.
func words(value any, variables map[string]string) []string {
	var list []string
	if array, ok := value.(*php.Array); ok {
		for _, word := range array.Values() {
			list = append(list, interpolate(php.String(word), variables))
		}
		return list
	}
	for _, word := range splitWords(php.String(value)) {
		list = append(list, interpolate(word, variables))
	}
	return list
}

func splitWords(value string) []string {
	var list []string
	var word strings.Builder
	quote, started := byte(0), false
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case quote != 0 && c == quote:
			quote = 0
		case c == '\\' && quote != '\'' && i+1 < len(value):
			i++
			word.WriteByte(value[i])
			started = true
		case quote != 0:
			word.WriteByte(c)
		case c == '"' || c == '\'':
			quote, started = c, true
		case strings.IndexByte(" \t\n\r\v\f", c) >= 0:
			if started {
				list = append(list, word.String())
			}
			word.Reset()
			started = false
		default:
			word.WriteByte(c)
			started = true
		}
	}
	if started {
		list = append(list, word.String())
	}
	return list
}
