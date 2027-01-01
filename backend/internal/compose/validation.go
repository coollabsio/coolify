package compose

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

const (
	volumeStringPrefix = "Invalid Docker volume definition"
	volumeArrayPrefix  = "Invalid Docker volume definition (array syntax)"
)

var (
	serviceNamePattern   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*\n?$`)
	dockerName           = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
	volumeModePattern    = regexp.MustCompile(`^[A-Za-z]+(?:,[A-Za-z]+)*$`)
	volumeNameVariables  = regexp.MustCompile(`^(?:[A-Za-z0-9._-]|\$` + namePattern + `|\$\{` + namePattern + `(?::?-[A-Za-z0-9._-]*)?\})+\n?$`)
	forbiddenSourceBytes = regexp.MustCompile("[\\x00-\\x1F\\x7F`;|&<>]")
	sourceExpression     = regexp.MustCompile(`(?s)^` + namePattern + `(?:(?::-|-|:\+|\+|:\?|\?)(.*))?$`)
	bareVariables        = regexp.MustCompile(`\$\{` + namePattern + `\}`)
	bindVariables        = regexp.MustCompile(`\$\{(` + namePattern + `)(\}|:?[-?+])`)

	networkVariable     = regexp.MustCompile(`\$\{(` + namePattern + `)(?::?([-?+])([^}]*))?\}`)
	onlyNetworkVariable = regexp.MustCompile(`^` + networkVariable.String() + `$`)
	networkVariables    = regexp.MustCompile(networkVariable.String() + `|\$` + namePattern)
	networkErrorText    = regexp.MustCompile(`^[A-Za-z0-9 _.,:!-]*$`)
	networkOperand      = regexp.MustCompile(`^[A-Za-z0-9_.-]*$`)
)

// checkShellSafe is validateShellSafePath().
func checkShellSafe(input, context string) {
	for _, forbidden := range [][2]string{
		{"`", "backtick (command substitution)"},
		{"$(", "command substitution"},
		{"${", "variable substitution with potential command injection"},
		{"|", "pipe operator"},
		{"&", "background/AND operator"},
		{";", "command separator"},
		{"\n", "newline (command separator)"},
		{"\r", "carriage return"},
		{"\t", "tab (token separator)"},
		{">", "output redirection"},
		{"<", "input redirection"},
	} {
		if strings.Contains(input, forbidden[0]) {
			fail("Invalid %s: contains forbidden character '%s' (%s). Shell metacharacters are not allowed for security reasons.", context, forbidden[0], forbidden[1])
		}
	}
}

func checkServiceName(name string) {
	if err := try(func() { checkShellSafe(name, "service name") }); err != nil {
		fail("Invalid Docker Compose service name: %s Service names must not contain shell metacharacters.", err.Message)
	}
	if !serviceNamePattern.MatchString(name) {
		fail(`Service name "%s" must start with a letter or a digit and contain only letters, digits, ".", "-", and "_". `+
			"Docker uses the same rule for container names, and Coolify uses the service name at the start of the container name.", name)
	}
}

func checkServiceScale(name string, service any) {
	for _, key := range [][]string{{"scale"}, {"deploy", "replicas"}} {
		value := get(service, key...)
		if php.IsNumeric(value) && php.Int(value) > 1 {
			setting := strings.Join(key, ".")
			fail(`Service "%s" sets %s to %s. Coolify sets a container_name for each service, `+
				"and Docker Compose cannot run more than one container with the same container_name. "+
				"Remove %s, or define each instance as a separate service.", name, setting, php.String(value), setting)
		}
	}
}

// checkBindSource is validateComposeBindSource().
func checkBindSource(source string) {
	switch {
	case strings.Contains(source, "`"):
		fail("Invalid Docker volume definition: volume source contains backtick.")
	case strings.Contains(source, "$("):
		fail("Invalid Docker volume definition: volume source contains command substitution.")
	case source == "":
		fail("Invalid Docker volume definition: volume source is empty.")
	}
	if found := forbiddenSourceBytes.FindString(source); found != "" {
		character := "'" + found + "'"
		if found[0] < ' ' || found[0] > '~' {
			character = fmt.Sprintf("0x%02X", found[0])
		}
		fail("Invalid Docker volume definition: volume source contains the forbidden character %s.", character)
	}
	for i := 0; i < len(source); i++ {
		if source[i] != '$' {
			continue
		}
		rest := source[i+1:]
		switch {
		case strings.HasPrefix(rest, "$"):
			i++
		case strings.HasPrefix(rest, "{"):
			end := interpolationEnd(source, i+2)
			var match []string
			if end > 0 {
				match = sourceExpression.FindStringSubmatch(source[i+2 : end-1])
			}
			if match == nil {
				fail("Invalid Docker volume source: malformed interpolation.")
			}
			if match[1] != "" {
				checkBindSource(match[1])
			}
			i = end - 1
		case nameLength(rest) > 0:
			i += nameLength(rest)
		default:
			fail("Invalid Docker volume source: malformed interpolation.")
		}
	}
}

// interpolationEnd returns the position after the brace that closes "${", or 0. Only "${" opens a level.
func interpolationEnd(source string, start int) int {
	depth := 1
	for i := start; i < len(source); i++ {
		if strings.HasPrefix(source[i:], "${") {
			depth++
			i++
		} else if source[i] == '}' {
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return 0
}

func checkVolumeTarget(target, prefix string) {
	resolved := bareVariables.ReplaceAllString(resolveVariables(target, nil, false), "")
	if err := try(func() { checkShellSafe(resolved, "volume target") }); err != nil {
		fail("%s: %s Please use safe path names without shell metacharacters.", prefix, err.Message)
	}
}

// checkContentSource is validateComposeContentVolumeSource().
func checkContentSource(volume *php.Array) {
	if !volume.Has("content") || volume.Get("type") != "bind" {
		return
	}
	source, ok := volume.Get("source").(string)
	if !ok || phpvalue.Trim(source) == "" {
		fail("Invalid Docker volume definition (array syntax): A bind volume with content needs a source path.")
	}
	checkBindSource(source)
}

func checkExternalVolume(key string, declaration *php.Array) {
	if !dockerName.MatchString(key) {
		fail("Invalid external Docker Compose volume. Volume names must start with an alphanumeric character and contain only alphanumeric characters, dots, hyphens, and underscores.")
	}
	var names []any
	if declaration.Has("name") {
		names = append(names, declaration.Get("name"))
	}
	if external := declaration.Array("external"); external != nil && external.Has("name") {
		names = append(names, external.Get("name"))
	}
	for _, name := range names {
		if text, ok := name.(string); !ok || !ValidExternalVolumeName(text) {
			fail("Invalid external Docker Compose volume %s. The name must be a Docker volume name (alphanumeric characters, dots, hyphens, and underscores) and can contain variables such as ${NAME} or ${NAME:-default}.", key)
		}
	}
}

// ValidExternalVolumeName tells whether a volume that Coolify does not create can have the name.
func ValidExternalVolumeName(name string) bool {
	return dockerName.MatchString(name) || hasNameVariables(name)
}

// hasNameVariables is isComposeVolumeNameWithVariables().
func hasNameVariables(name string) bool {
	return strings.Contains(name, "$") && volumeNameVariables.MatchString(name)
}

func checkNetworkName(name, context, service string) {
	if !dockerName.MatchString(name) {
		failNetworkName(name, context, service, ".")
	}
}

func checkNetworkNameWithVariables(name, context, service string) {
	valid := false
	if match := onlyNetworkVariable.FindStringSubmatch(name); match != nil && match[2] == "-" {
		valid = dockerName.MatchString(match[3])
	} else {
		valid = true
		replaced := networkVariables.ReplaceAllStringFunc(name, func(reference string) string {
			match := networkVariables.FindStringSubmatch(reference)
			operand := networkOperand
			if match[2] == "?" {
				operand = networkErrorText
			}
			valid = valid && operand.MatchString(match[3])
			return "x"
		})
		valid = valid && dockerName.MatchString(replaced)
	}
	if !valid {
		failNetworkName(name, context, service, ", and can use variables such as ${NETWORK:-default}.")
	}
}

func failNetworkName(name, context, service, end string) {
	location := ""
	if service != "" {
		location = " in service " + service
	}
	fail(`Invalid Docker Compose %s "%s"%s. Network names must start with an alphanumeric character and contain only alphanumeric characters, dots, hyphens, and underscores%s`, context, name, location, end)
}

// Validate is validateDockerComposeForInjection(). It checks a Compose file
// before Coolify saves it.
func Validate(source string) (err error) {
	defer recoverError(&err)
	document, parseError := ParseDocument(source)
	var failure *Error
	if errors.As(parseError, &failure) {
		fail("Invalid YAML format: %s", failure.Message)
	}
	services, ok := get(document, "services").(*php.Array)
	if !ok {
		fail(`Docker Compose file must contain a "services" section`)
	}
	for _, key := range services.Keys() {
		name, service := php.String(key), services.Get(key)
		checkServiceName(name)
		if volumes, ok := get(service, "volumes").(*php.Array); ok {
			if err := try(func() { checkVolumes(volumes) }); err != nil {
				fail("Service %s: %s", name, err.Message)
			}
		}
		checkServiceNetworks(name, get(service, "networks"))
	}
	if networks, ok := get(document, "networks").(*php.Array); ok {
		for _, name := range networks.StringKeys() {
			checkNetworkName(name, "network name", "")
			if custom, ok := get(networks.Get(name), "name").(string); ok {
				checkNetworkNameWithVariables(custom, "network name field", "")
			}
		}
	}
	if volumes, ok := get(document, "volumes").(*php.Array); ok {
		for _, name := range volumes.StringKeys() {
			if declaration := volumes.Get(name); isExternalVolume(declaration) {
				checkExternalVolume(name, declaration.(*php.Array))
			}
		}
	}
	return nil
}

func checkVolumes(volumes *php.Array) {
	for _, volume := range volumes.Values() {
		switch volume := volume.(type) {
		case string:
			parseVolume(volume)
		case *php.Array:
			if source, ok := volume.Get("source").(string); ok {
				checkBindSource(source)
			}
			if target, ok := volume.Get("target").(string); ok {
				checkVolumeTarget(target, volumeArrayPrefix)
			}
			checkContentSource(volume)
		}
	}
}

func checkServiceNetworks(service string, networks any) {
	section, ok := networks.(*php.Array)
	if !ok {
		return
	}
	for _, key := range section.Keys() {
		value := section.Get(key)
		if php.IsInt(key) && (php.IsString(value) || php.IsInt(value)) {
			checkNetworkNameWithVariables(php.String(value), "service network", service)
		} else {
			checkNetworkName(php.String(key), "service network", service)
		}
	}
}
