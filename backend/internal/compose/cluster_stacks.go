package compose

import "strings"

// SplitVolume is parseDockerVolumeString(): it checks and splits "source:target:mode". Without a source, source is the target.
func SplitVolume(volume string) (source, target, mode string, err error) {
	defer recoverError(&err)
	parsed := parseVolume(volume)
	return parsed.source, parsed.target, parsed.mode, nil
}

// VolumeSource resolves the defaults in a volume source, as in "${DATA:-./data}". A variable without a default stays.
func VolumeSource(source string) string { return resolveVariables(source, nil, false) }

// ServiceURLKey splits a SERVICE_URL_<NAME>[_<PORT>] or SERVICE_FQDN_<NAME>[_<PORT>] key. The name keeps its case.
func ServiceURLKey(key string) (name, port string, ok bool) {
	if !isServiceURLKey(key) {
		return "", "", false
	}
	return serviceNameInKey(key), parseServiceVariable(key).port, true
}

// MagicCommand is parseCommandFromMagicEnvVariable(): "PASSWORD_64" for SERVICE_PASSWORD_64_NAME.
func MagicCommand(key string) string { return magicCommand(key) }

// NameVariable is the SERVICE_NAME_ variable of a service.
func NameVariable(service string) string {
	return "SERVICE_NAME_" + strings.ToUpper(normalizeServiceName(service))
}

// GenerateSecret gives a random value for a command such as PASSWORD_64. It is empty for an unknown command.
func GenerateSecret(command string) string {
	if secretSizes[command] == 0 {
		return ""
	}
	return RandomGenerator{}.Secret("", command)
}
