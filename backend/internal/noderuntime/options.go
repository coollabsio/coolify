package noderuntime

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/dockerconf"
	"app/internal/isolation"
)

const (
	maxRuntimeBytes = 16 << 30
	maxUlimits      = 16
	maxTmpfs        = 8
	maxLabelLength  = 300000
)

var (
	reservedLabelPrefixes = []string{"coolify.", "io.containers.", "io.podman."}
	v2Keys                = []string{"init", "read_only", "pids_limit", "hostname", "entrypoint", "extra_hosts", "cap_add", "cap_drop", "no_new_privileges", "sysctls"}
	otherPages            = map[string]string{
		"-e": "Environment Variables", "--env": "Environment Variables", "--env-file": "Environment Variables",
		"-v": "Persistent Storage", "--volume": "Persistent Storage", "--mount": "Persistent Storage",
		"-p": "Published Ports", "--publish": "Published Ports", "-P": "Published Ports", "--expose": "Published Ports",
		"-m": "Resource Limits", "--memory": "Resource Limits", "--memory-reservation": "Resource Limits",
		"--cpus": "Resource Limits", "--cpu-shares": "Resource Limits",
		"-u": "the user of the image", "--user": "the user of the image",
		"--health-cmd": "Healthcheck", "--restart": "the restart policy of Coolify",
		"-l": "Container Labels", "--label": "Container Labels",
	}
	refusedOptions = []struct{ key, flag, reason string }{
		{"privileged", "--privileged", "it gives the container root on the server"},
		{"devices", "--device", "it gives the container a device of the server. Use the GPU settings for a GPU"},
		{"ip", "--ip", "Coolify gives each container its address, and the cluster firewall uses it"},
		{"ip6", "--ip6", "Coolify gives each container its address, and the cluster firewall uses it"},
		{"dns", "--dns", "the container must use the DNS of the cluster for service discovery"},
		{"runtime", "--runtime", "a server has one container runtime. A GPU uses CDI, not the NVIDIA runtime"},
	}

	hostnameRule    = regexp.MustCompile(`^[A-Za-z0-9-]{1,63}$`)
	hostLabelRule   = regexp.MustCompile(`^[A-Za-z0-9-]{1,63}$`)
	byteSize        = regexp.MustCompile(`(?i)^\s*(\d+(?:\.\d+)?)\s*([kmgt]?)b?\s*$`)
	limitPattern    = regexp.MustCompile(`^-?\d{1,19}$`)
	pidsPattern     = regexp.MustCompile(`^-?\d{1,8}$`)
	labelKey        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,254}$`)
	gpuIDRule       = regexp.MustCompile(`^(?:[0-9]{1,3}|GPU-[0-9a-fA-F-]{8,64})$`)
	mountPathForbid = regexp.MustCompile("[,:\\x00-\\x1f\\x7f]|//|(^|/)\\.\\.?(/|$)")
	ulimitNames     = []string{"nofile", "nproc", "memlock", "core", "stack", "msgqueue", "sigpending", "rtprio"}
	forbiddenPaths  = []string{"/proc", "/sys", "/dev", "/run/secrets"}
)

func refuse(format string, args ...any) error { return fmt.Errorf(format, args...) }

func phpTrim(text string) string { return strings.Trim(text, " \t\n\r\x00\x0b") }

func filled(value any) bool {
	if flag, ok := value.(bool); ok && !flag {
		return false
	}
	return !php.Blank(value)
}

func asStringList(value any) []string {
	var list []any
	switch v := value.(type) {
	case *php.Array:
		list = v.Values()
	case []any:
		list = v
	case []string:
		for _, item := range v {
			list = append(list, item)
		}
	default:
		list = []any{value}
	}
	out := []string{}
	for _, item := range list {
		for _, part := range strings.Split(php.String(item), ",") {
			part = phpTrim(part)
			if part != "" && !slices.Contains(out, part) {
				out = append(out, part)
			}
		}
	}
	return out
}

func nestedMap(value any, keys ...any) any {
	current := value
	for _, key := range keys {
		array, ok := current.(*php.Array)
		if !ok {
			return nil
		}
		current = array.Get(key)
	}
	return current
}

// ParseDockerRunOptions is NodeRuntimeOptions::parseDockerRunOptions(): the text as the typed fields of Sentinel. It never
// gives the text to Sentinel. An error has the text for the user.
func ParseDockerRunOptions(text string) (ParsedDockerOptions, error) {
	text = phpTrim(text)
	parsed := ParsedDockerOptions{RuntimeOptions: apiwrite.M()}
	if text == "" {
		return parsed, nil
	}
	if len(text) > 16384 {
		return parsed, errors.New("Custom Docker Options can have at most 16384 characters.")
	}
	for _, flag := range dockerconf.UnsupportedRunOptions(text) {
		if page, known := otherPages[flag]; known {
			return parsed, fmt.Errorf("Nodes do not support the Docker option %s. Use %s instead.", flag, page)
		}
		return parsed, fmt.Errorf("Nodes do not support the Docker option %s.", flag)
	}
	compose := dockerconf.RunOptions(text)
	for _, refused := range refusedOptions {
		if value := compose.Get(refused.key); filled(value) && value != false {
			return parsed, fmt.Errorf("Nodes do not support the Docker option %s, because %s.", refused.flag, refused.reason)
		}
	}

	options := apiwrite.M()
	if err := parseRuntimeV1(options, compose); err != nil {
		return parsed, err
	}
	if value, ok := compose.Get("init").(bool); ok && value {
		options.Set("init", true)
	}
	if value, ok := compose.Get("read_only").(bool); ok && value {
		options.Set("read_only", true)
	}
	if compose.Has("pids_limit") {
		limit := int64(php.Int(compose.Get("pids_limit")))
		if limit != -1 && (limit < 1 || limit > MaxPidsLimit) {
			return parsed, errors.New("--pids-limit must be -1 or 1 to 4194304.")
		}
		options.Set("pids_limit", limit)
	}
	if value, ok := compose.Get("hostname").(string); ok && filled(value) {
		hostname := value
		if len(hostname) > 63 || !hostnameRule.MatchString(hostname) || hostname[0] == '-' || hostname[len(hostname)-1] == '-' {
			return parsed, fmt.Errorf("--hostname %s is not one DNS label of at most 63 letters, digits, and -.", hostname)
		}
		options.Set("hostname", hostname)
	}
	if value, ok := compose.Get("entrypoint").(string); ok && filled(value) {
		words := splitCommand(phpTrim(value))
		if len(words) == 0 || len(words) > MaxEntrypointWords || slices.ContainsFunc(words, func(word string) bool {
			return len(word) > 4096 || strings.ContainsRune(word, 0)
		}) {
			return parsed, errors.New("--entrypoint must have 1 to 64 words with at most 4096 characters each.")
		}
		list := make([]any, len(words))
		for i, word := range words {
			list[i] = word
		}
		options.Set("entrypoint", list)
	}

	hosts := asStringList(compose.Get("extra_hosts"))
	if len(hosts) > MaxExtraHosts {
		return parsed, errors.New("Use --add-host at most 32 times.")
	}
	var extraHosts []any
	for _, host := range hosts {
		pair, err := parseExtraHost(host)
		if err != nil {
			return parsed, err
		}
		if !slices.ContainsFunc(extraHosts, func(item any) bool {
			entry, _ := item.(*apiwrite.Map)
			return entry != nil && entry.Get("name") == pair.Get("name") && entry.Get("ip") == pair.Get("ip")
		}) {
			extraHosts = append(extraHosts, pair)
		}
	}
	if len(extraHosts) > 0 {
		options.Set("extra_hosts", extraHosts)
	}

	isoValues := isolation.Values{
		CapAdd: asStringList(compose.Get("cap_add")), CapDrop: asStringList(compose.Get("cap_drop")),
		SecurityOpt: asStringList(compose.Get("security_opt")),
	}
	for _, value := range asStringList(compose.Get("sysctls")) {
		name, assigned, found := strings.Cut(value, "=")
		if !found {
			assigned = ""
		}
		isoValues.Sysctls = append(isoValues.Sysctls, isolation.Sysctl{Name: phpTrim(name), Value: phpTrim(assigned)})
	}
	iso := apiwrite.M()
	if err := isolation.Parse(isoValues, iso); err != nil {
		message := err.Error()
		for _, pair := range [][2]string{{"cap_drop", "--cap-drop"}, {"cap_add", "--cap-add"}, {"security_opt", "--security-opt"}, {"sysctls", "--sysctl"}} {
			message = strings.ReplaceAll(message, pair[0], pair[1])
		}
		return parsed, fmt.Errorf("Custom Docker Options %s.", message)
	}
	for _, key := range iso.Keys() {
		if !options.Has(key) {
			options.Set(key, iso.Get(key))
		}
	}

	// Like PHP, an option is kept in the order of the flags, with the typed fields of the mapper first.
	parsed.RuntimeOptions = options
	if device, ok := nestedMap(compose, "deploy", "resources", "reservations", "devices", 0).(*php.Array); ok && device != nil {
		if device.Has("device_ids") {
			ids := asAnyStrings(device.Get("device_ids"))
			parsed.GPU = apiwrite.M("device_ids", ids)
		} else {
			count := device.Get("count")
			if count == nil {
				count = "all"
			}
			parsed.GPU = apiwrite.M("count", count)
		}
	}
	return parsed, nil
}

func asAnyStrings(value any) []any {
	var values []any
	switch v := value.(type) {
	case *php.Array:
		values = v.Values()
	case []any:
		values = v
	case []string:
		for _, item := range v {
			values = append(values, item)
		}
	default:
		if v != nil {
			values = []any{v}
		}
	}
	out := make([]any, len(values))
	for i, item := range values {
		out[i] = php.String(item)
	}
	return out
}

func parseRuntimeV1(options *apiwrite.Map, compose *php.Array) error {
	const subject = "Custom Docker Options"
	checkSize := func(name string, size int64) error {
		if size < 1 || size > maxRuntimeBytes {
			return refuse("%s sets %s to more than 16 GiB or to 0.", subject, name)
		}
		return nil
	}
	if value := compose.Get("shm_size"); filled(value) {
		size, ok := bytesValue(value)
		if !ok {
			return refuse("%s sets shm_size: %s. Use a size, for example 256m or 1g.", subject, valueText(value))
		}
		if err := checkSize("shm_size", size); err != nil {
			return err
		}
		options.Set("shm_size_bytes", size)
	}

	if value := compose.Get("ulimits"); filled(value) {
		ulimits, ok := value.(*php.Array)
		if !ok || ulimits.IsList() {
			return refuse("%s sets ulimits: to a value that is not a map of names.", subject)
		}
		if ulimits.Len() > maxUlimits {
			return refuse("%s sets more than %d ulimits.", subject, maxUlimits)
		}
		var list []any
		for _, key := range ulimits.Keys() {
			name := php.String(key)
			if !slices.Contains(ulimitNames, name) {
				return refuse("%s sets the ulimit %s, which Nodes do not support. Use %s.", subject, name, strings.Join(ulimitNames, ", "))
			}
			setting := ulimits.Get(key)
			softValue, hardValue := setting, setting
			if both, ok := setting.(*php.Array); ok {
				softValue, hardValue = both.Get("soft"), both.Get("hard")
			}
			soft, softOK := limitValue(softValue)
			hard, hardOK := limitValue(hardValue)
			valid := softOK && hardOK && (soft == -1 && hard == -1 || hard == -1 && soft >= 0 || soft >= 0 && hard >= 0 && soft <= hard)
			if !valid {
				return refuse("%s sets the ulimit %s to an invalid value. Use a number, or soft and hard with soft not above hard; -1 is unlimited.", subject, name)
			}
			list = append(list, apiwrite.M("name", name, "soft", soft, "hard", hard))
		}
		options.Set("ulimits", list)
	}

	if value := compose.Get("tmpfs"); filled(value) {
		var entries []any
		if array, ok := value.(*php.Array); ok {
			entries = array.Values()
		} else {
			entries = []any{value}
		}
		if len(entries) > maxTmpfs {
			return refuse("%s sets more than %d tmpfs mounts.", subject, maxTmpfs)
		}
		var paths []string
		var list []any
		for _, raw := range entries {
			entry, ok := raw.(string)
			if !ok {
				return refuse("%s sets tmpfs: to a value that is not a path.", subject)
			}
			entry = phpTrim(entry)
			path, mountOptions, _ := strings.Cut(entry, ":")
			var size int64
			for _, option := range strings.Split(mountOptions, ",") {
				if option == "" {
					continue
				}
				rawSize, isSize := strings.CutPrefix(option, "size=")
				bytes, ok := bytesValue(rawSize)
				if !isSize || !ok {
					return refuse("%s sets the tmpfs option %s at %s. Nodes support only size=, for example /tmp:size=64m.", subject, option, path)
				}
				if err := checkSize("the size of the tmpfs at "+path, bytes); err != nil {
					return err
				}
				size = bytes
			}
			if !validMountPath(path) {
				return refuse("%s mounts a tmpfs at %s, which cannot be a mount target on Nodes.", subject, path)
			}
			if slices.Contains(paths, path) {
				return refuse("%s mounts a tmpfs and another mount at %s.", subject, path)
			}
			paths = append(paths, path)
			list = append(list, apiwrite.M("path", path, "size_bytes", size))
		}
		options.Set("tmpfs", list)
	}

	for _, key := range []string{"tty", "stdin_open"} {
		flag := compose.Get(key)
		if text, ok := flag.(string); ok {
			flag = phpTrim(text)
		}
		switch flag {
		case true, "true":
			options.Set(key, true)
		case nil, false, "false", "":
		default:
			return refuse("%s sets %s: to a value that is not true or false.", subject, key)
		}
	}
	return nil
}

func valueText(value any) string {
	switch v := value.(type) {
	case string:
		return phpTrim(v)
	case int:
		return strconv.Itoa(v)
	}
	return php.String(value)
}

func limitValue(value any) (int64, bool) {
	switch v := value.(type) {
	case int:
		return int64(v), true
	case int64:
		return v, true
	case string:
		v = phpTrim(v)
		if !limitPattern.MatchString(v) {
			return 0, false
		}
		n, err := strconv.ParseInt(v, 10, 64)
		return n, err == nil
	}
	return 0, false
}

func bytesValue(value any) (int64, bool) {
	switch v := value.(type) {
	case int:
		return int64(v), v >= 0
	case int64:
		return v, v >= 0
	case string:
		match := byteSize.FindStringSubmatch(v)
		if match == nil {
			return 0, false
		}
		number, err := strconv.ParseFloat(match[1], 64)
		if err != nil {
			return 0, false
		}
		unit := strings.ToLower(match[2])
		if unit != "" {
			exponent := strings.Index("kmgt", unit) + 1
			for range exponent {
				number *= 1024
			}
		}
		if number > float64(^uint64(0)>>1) {
			return 0, false
		}
		return int64(number), true
	}
	return 0, false
}

func validMountPath(path string) bool {
	if len(path) > 4096 || !strings.HasPrefix(path, "/") || path == "/" || strings.HasSuffix(path, "/") {
		return false
	}
	if mountPathForbid.MatchString(path) {
		return false
	}
	for _, prefix := range forbiddenPaths {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return false
		}
	}
	return true
}

func splitCommand(text string) []string {
	text = phpTrim(text)
	var arguments []string
	for text != "" {
		var argument strings.Builder
		if strings.HasPrefix(text, `"`) {
			text = text[1:]
			for {
				part, rest, closed := strings.Cut(text, `"`)
				argument.WriteString(part)
				text = rest
				if !closed || !strings.HasPrefix(text, `"`) {
					break
				}
				argument.WriteByte('"')
				text = text[1:]
			}
		}
		part, rest, _ := strings.Cut(text, " ")
		argument.WriteString(part)
		text = rest
		if argument.Len() > 0 {
			arguments = append(arguments, argument.String())
		}
	}
	return arguments
}

func parseExtraHost(value string) (*apiwrite.Map, error) {
	eq, colon := strings.Index(value, "="), strings.Index(value, ":")
	separator := ":"
	if eq >= 0 && (colon < 0 || eq < colon) {
		separator = "="
	}
	parts := strings.SplitN(value, separator, 2)
	name := phpTrim(parts[0])
	ip := ""
	if len(parts) > 1 {
		ip = parts[1]
	}
	ip = strings.Trim(phpTrim(ip), "[]")
	if ip == "host-gateway" {
		return nil, fmt.Errorf("--add-host %s is not supported. host-gateway would reach the server itself, and the cluster firewall controls that access.", value)
	}
	if !validHostname(name) || net.ParseIP(ip) == nil {
		return nil, fmt.Errorf("--add-host %s needs a host name and an IP address, like db.internal:10.0.0.5.", value)
	}
	return apiwrite.M("name", name, "ip", ip), nil
}

func validHostname(name string) bool {
	if name == "" || len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) > 63 || !hostLabelRule.MatchString(label) || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
	}
	return true
}
