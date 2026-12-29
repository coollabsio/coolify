// Package dockerconf builds the parts of a Docker Compose file and the files on the server that applications and
// standalone databases share.
package dockerconf

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// Go has no \v in \s, and no lookahead: longOption, separator and optionValue are the parts of one PHP pattern.
var (
	longOption     = regexp.MustCompile(`--\w+(?:-\w+)*`)
	separator      = regexp.MustCompile(`^(?:[\s\v]+|=)`)
	optionValue    = regexp.MustCompile(`^(?:"(?:\\.|[^"])*"|'[^']*'|[^\s\v"']|["'])+`)
	flagAsValue    = regexp.MustCompile(`^-(?:[^0-9]|$)`)
	quotedPart     = regexp.MustCompile(`"((?:\\.|[^"])*)"|'([^']*)'`)
	escapedPart    = regexp.MustCompile("\\\\([\"$`\\\\])")
	entrypoint     = regexp.MustCompile(`--entrypoint(?:=|[\s\v]+)("(?:\\.|[^"])*"|'(?:\\.|[^'])*'|[^\s\v]+)`)
	gpuDevices     = regexp.MustCompile(`^device=([0-9A-Za-z\-,]+)$`)
	digits         = regexp.MustCompile(`^[0-9]+$`)
	shellToken     = regexp.MustCompile(`(?:[^\s\v'"\\]+|\\.|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*')+`)
	terminalFlags  = regexp.MustCompile(`^-[dit]+$`)
	shellWord      = regexp.MustCompile(`(?:"(?:\\.|[^"])*"|'[^']*'|[^\s\v"']|["'])+`)
	negativeNumber = regexp.MustCompile(`^-\d`)
	optionMappings = map[string]string{
		"--add-host": "extra_hosts", "--cap-add": "cap_add", "--cap-drop": "cap_drop", "--security-opt": "security_opt",
		"--sysctl": "sysctls", "--device": "devices", "--init": "init", "--ulimit": "ulimits", "--privileged": "privileged",
		"--ip": "ip", "--ip6": "ip6", "--shm-size": "shm_size", "--dns": "dns", "--gpus": "gpus", "--hostname": "hostname",
		"--entrypoint": "entrypoint", "--pids-limit": "pids_limit", "--read-only": "read_only", "--runtime": "runtime", "--tmpfs": "tmpfs",
	}
)

// RunOptions is convertDockerRunToCompose(): the Compose keys of custom docker run options.
func RunOptions(custom string) *php.Array {
	parsed := parseRunOptions(custom)
	out := php.NewArray()
	for _, option := range parsed.StringKeys() {
		key, known := optionMappings[option]
		if !known {
			continue
		}
		value := parsed.Get(option)
		list, _ := value.(*php.Array)
		switch option {
		case "--ulimit":
			if limits := ulimits(list); limits.Len() > 0 {
				out.Set(key, limits)
			}
		case "--shm-size", "--hostname", "--runtime", "--entrypoint":
			if first := php.String(list.Get(0)); php.Truthy(phpvalue.Trim(first)) {
				out.Set(key, first)
			}
		case "--pids-limit":
			if first := list.Get(0); php.IsNumeric(first) {
				out.Set(key, php.Int(first))
			}
		case "--gpus":
			out.Set("deploy", php.Map("resources", php.Map("reservations", php.Map("devices", php.List(value)))))
		default:
			out.Set(key, value)
		}
	}
	for _, token := range shellToken.FindAllString(custom, -1) {
		short := terminalFlags.MatchString(token)
		if token == "--interactive" || short && strings.Contains(token, "i") {
			out.Set("stdin_open", true)
		}
		if token == "--tty" || short && strings.Contains(token, "t") {
			out.Set("tty", true)
		}
	}
	return out
}

// UnsupportedRunOptions is unsupportedDockerRunOptions(): the options that RunOptions ignores.
func UnsupportedRunOptions(custom string) []string {
	var unsupported []string
	for _, word := range shellWord.FindAllString(custom, -1) {
		if !strings.HasPrefix(word, "-") || negativeNumber.MatchString(word) || terminalFlags.MatchString(word) || word == "--interactive" || word == "--tty" {
			continue
		}
		option, _, _ := strings.Cut(word, "=")
		if strings.HasPrefix(word, "--") {
			option = "--" + strings.TrimLeft(option, "-")
		}
		if optionMappings[option] == "" && !slices.Contains(unsupported, option) {
			unsupported = append(unsupported, option)
		}
	}
	return unsupported
}

func parseRunOptions(custom string) *php.Array {
	options := php.NewArray()
	add := func(option, value string) {
		list := options.Array(option)
		if list == nil {
			list = php.NewArray()
			options.Set(option, list)
		}
		if !slices.Contains(list.Values(), any(value)) {
			list.Append(value)
		}
	}
	for rest := custom; ; {
		at := longOption.FindStringIndex(rest)
		if at == nil {
			return options
		}
		option := rest[at[0]:at[1]]
		rest = rest[at[1]:]
		gap := separator.FindString(rest)
		rest = rest[len(gap):]
		raw := ""
		// A value cannot start with "-", except a negative number, so the next flag is not a value.
		if !flagAsValue.MatchString(rest) {
			raw = optionValue.FindString(rest)
			rest = rest[len(raw):]
		}
		value := unquote(raw)
		switch option {
		case "--gpus":
			options.Set(option, gpus(value))
		case "--entrypoint":
			if match := entrypoint.FindStringSubmatch(custom); match != nil {
				if value := entrypointValue(match[1]); value != "0" && phpvalue.Trim(value) != "" {
					add(option, value)
				}
			}
		case "--init", "--privileged", "--read-only":
			// A boolean flag takes a value only with "=".
			options.Set(option, gap != "=" || strings.ToLower(value) != "false")
		default:
			if phpvalue.Trim(value) != "" {
				add(option, value)
			}
		}
	}
}

func unescape(text string) string { return escapedPart.ReplaceAllString(text, "$1") }

// unquote removes the quotes as a shell does.
func unquote(text string) string {
	return quotedPart.ReplaceAllStringFunc(text, func(part string) string {
		if part[0] == '\'' {
			return part[1 : len(part)-1]
		}
		return unescape(part[1 : len(part)-1])
	})
}

func entrypointValue(raw string) string {
	switch last := raw[len(raw)-1]; {
	case raw[0] == '"' && last == '"':
		return unescape(inner(raw))
	case raw[0] == '\'' && last == '\'':
		return inner(raw)
	}
	return raw
}

// inner is substr($raw, 1, -1), also for a single quote character.
func inner(raw string) string {
	if len(raw) < 2 {
		return ""
	}
	return raw[1 : len(raw)-1]
}

func gpus(value string) *php.Array {
	value = strings.Trim(value, `"`)
	payload := php.Map("driver", "nvidia", "capabilities", php.Strings("gpu"))
	if match := gpuDevices.FindStringSubmatch(value); match != nil {
		payload.Set("device_ids", php.Strings(strings.Split(match[1], ",")...))
	} else if digits.MatchString(value) {
		payload.Set("count", php.Int(value))
	}
	return payload
}

func ulimits(list *php.Array) *php.Array {
	limits := php.NewArray()
	for _, item := range list.Values() {
		kind, limit, ok := strings.Cut(item.(string), "=")
		if !ok {
			continue
		}
		if parts := strings.Split(limit, ":"); len(parts) == 2 {
			limits.Set(kind, php.Map("soft", parts[0], "hard", parts[1]))
		} else {
			// Compose needs both limits in the mapping form, so a single limit is set directly.
			limits.Set(kind, limit)
		}
	}
	return limits
}

// WithRunOptions is generateCustomDockerRunOptionsForDatabases() for the service of the container.
func WithRunOptions(service, options *php.Array, network string) *php.Array {
	service, options = service.Clone(), options.Clone()
	addresses := php.NewArray()
	for _, pair := range [][2]string{{"ip", "ipv4_address"}, {"ip6", "ipv6_address"}} {
		if address := options.Array(pair[0]).Get(0); php.Truthy(address) {
			addresses.Set(pair[1], address)
		}
		options.Delete(pair[0])
	}
	if addresses.Len() > 0 {
		service.Delete("networks")
		service.Set("networks", php.Map(network, addresses))
	}
	// A custom ulimit replaces the default of the same type. A merge would combine both into an invalid value.
	if defaults := service.Array("ulimits"); defaults != nil {
		for _, kind := range options.Array("ulimits").Keys() {
			defaults.Delete(kind)
		}
	}
	return MergeRecursive(service, options)
}

// MergeRecursive is array_merge_recursive().
func MergeRecursive(a, b *php.Array) *php.Array {
	out := a.Clone()
	for _, key := range b.Keys() {
		value := b.Get(key)
		if _, number := key.(int); number {
			out.Append(value)
			continue
		}
		if !out.Has(key) {
			out.Set(key, value)
			continue
		}
		current, ok := out.Get(key).(*php.Array)
		if !ok {
			current = php.List(out.Get(key))
		}
		if more, ok := value.(*php.Array); ok {
			out.Set(key, MergeRecursive(current, more))
		} else {
			current.Append(value)
			out.Set(key, current)
		}
	}
	return out
}
