// Package proxy ports the Traefik and Caddy proxy of a server: the Compose file,
// the commands that start it, and the files for requests that no resource handles.
package proxy

import (
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/compose/php"
	"app/internal/compose/yaml"
)

// ConfigurationError is an InvalidArgumentException of ProxyPortParser.
type ConfigurationError struct{ Message string }

func (e *ConfigurationError) Error() string { return e.Message }

var errPorts = &ConfigurationError{"Proxy ports must use Docker Compose port syntax with ports from 1 through 65535."}

var (
	portVariable    = regexp.MustCompile(`\$(?:\{[A-Za-z_][A-Za-z0-9_]*(?::?[-?+][^${}]*)?\}|[A-Za-z_][A-Za-z0-9_]*)`)
	variableDefault = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*:?-([^${}]*)\}`)
	portRemainder   = regexp.MustCompile(`^[0-9A-Za-z.:\[\]/-]*$`)
	bracketPort     = regexp.MustCompile(`^\[([^]]+)]:([^:]*):([^:]+)$`)
	portRange       = regexp.MustCompile(`^(\d+)-(\d+)$`)
	digits          = regexp.MustCompile(`^\d+$`)
)

// CheckPorts is ProxyPortParser::fromConfiguration() without the list of ports, which only
// the port check before a start needs.
func CheckPorts(configuration string) error {
	parsed, err := yaml.ParseWith(configuration, yaml.ParseOptions{Tags: true})
	if err != nil {
		return &ConfigurationError{"The proxy configuration must contain valid YAML."}
	}
	parsed = withoutTags(parsed)
	var ports []any
	for _, service := range []string{"traefik", "caddy"} {
		configured := get(parsed, "services", service, "ports")
		if configured == nil {
			continue
		}
		list, _ := configured.(*php.Array)
		if list == nil || !list.IsList() {
			return errPorts
		}
		ports = append(ports, list.Values()...)
	}
	for _, port := range ports {
		if err := checkPort(port); err != nil {
			return err
		}
	}
	return nil
}

// get is data_get() without wildcards.
func get(value any, path ...string) any {
	for _, key := range path {
		array, _ := value.(*php.Array)
		if array == nil {
			return nil
		}
		value = array.Get(key)
	}
	return value
}

func withoutTags(value any) any {
	switch v := value.(type) {
	case yaml.Tagged:
		return withoutTags(v.Value)
	case *php.Array:
		out := php.NewArray()
		for _, key := range v.Keys() {
			out.Set(key, withoutTags(v.Get(key)))
		}
		return out
	}
	return value
}

func checkPort(port any) error {
	switch v := port.(type) {
	case int:
		return checkNumber(v)
	case string:
		if portVariable.MatchString(v) {
			return checkVariables(v)
		}
		return checkShortPort(v)
	case *php.Array:
		return checkLongPort(v)
	}
	return errPorts
}

func checkShortPort(port string) error {
	if i := strings.LastIndexByte(port, '/'); i >= 0 {
		if err := checkProtocol(port[i+1:]); err != nil {
			return err
		}
		port = port[:i]
	}
	if strings.HasPrefix(port, "[") {
		match := bracketPort.FindStringSubmatch(port)
		if match == nil {
			return errPorts
		}
		if err := checkHostIP(match[1]); err != nil {
			return err
		}
		return checkHostPort(match[2], match[3])
	}
	parts := strings.Split(port, ":")
	if len(parts) > 3 || len(parts) > 1 && parts[0] == "" {
		return errPorts
	}
	if len(parts) == 3 {
		if err := checkHostIP(parts[0]); err != nil {
			return err
		}
		parts = parts[1:]
	}
	if len(parts) == 1 {
		return checkNumberOrRange(parts[0])
	}
	return checkHostPort(parts[0], parts[1])
}

func checkLongPort(port *php.Array) error {
	if port.IsList() || !port.Has("target") {
		return errPorts
	}
	port = port.Clone()
	for _, field := range []string{"target", "published", "host_ip", "protocol"} {
		text, _ := port.Get(field).(string)
		if !portVariable.MatchString(text) {
			continue
		}
		if err := checkVariables(text); err != nil {
			return err
		}
		if value := variableDefault.ReplaceAllString(text, "$1"); field == "target" && portRange.MatchString(value) && checkNumberOrRange(value) == nil {
			return errPorts
		}
		if field == "target" || field == "published" {
			port.Set(field, 1)
		} else {
			port.Delete(field)
		}
	}
	if protocol := port.Get("protocol"); protocol != nil {
		if err := checkProtocol(protocol); err != nil {
			return err
		}
	}
	if port.Has("host_ip") {
		if err := checkHostIP(port.Get("host_ip")); err != nil {
			return err
		}
	}
	if err := checkNumber(port.Get("target")); err != nil {
		return err
	}
	if port.Has("published") {
		return checkNumberOrRange(port.Get("published"))
	}
	return nil
}

// checkVariables refuses anything but variables and port syntax. The value of a variable can change until Docker
// Compose starts the proxy, so a default that is no valid port is accepted.
func checkVariables(value string) error {
	if !portRemainder.MatchString(portVariable.ReplaceAllString(value, "")) {
		return errPorts
	}
	return nil
}

func checkHostPort(host, container string) error {
	if err := checkNumberOrRange(container); err != nil || host == "" {
		return err
	}
	return checkNumberOrRange(host)
}

func checkNumberOrRange(value any) error {
	text, _ := value.(string)
	if match := portRange.FindStringSubmatch(text); match != nil {
		if checkNumber(match[1]) != nil || checkNumber(match[2]) != nil || php.Int(match[1]) > php.Int(match[2]) {
			return errPorts
		}
		return nil
	}
	return checkNumber(value)
}

func checkNumber(value any) error {
	number, ok := value.(int)
	if text, isText := value.(string); isText && digits.MatchString(text) {
		parsed, err := strconv.Atoi(text)
		number, ok = parsed, err == nil
	}
	if !ok || number < 1 || number > 65535 {
		return errPorts
	}
	return nil
}

func checkProtocol(value any) error {
	text, _ := value.(string)
	if !slices.Contains([]string{"tcp", "udp", "sctp"}, php.Lower(text)) {
		return errPorts
	}
	return nil
}

func checkHostIP(value any) error {
	text, _ := value.(string)
	address, err := netip.ParseAddr(text)
	if err != nil || address.Zone() != "" {
		return errPorts
	}
	return nil
}
