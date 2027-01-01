package compose

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// UnsetVariable is dockerComposeEnvironmentVariableShouldBeUnset() for a variable without a value: Docker Compose
// then applies its own default.
func UnsetVariable(source, key string) bool {
	if slices.Contains(referencedVariables(source), key) {
		return true
	}
	document, err := ParseDocument(source)
	if err != nil {
		return false
	}
	for _, service := range collect(get(document, "services")).Values() {
		section := collect(get(service, "environment"))
		for _, name := range section.Keys() {
			value := section.Get(name)
			if php.IsNumeric(name) {
				if value == key {
					return true
				}
			} else if value == nil && php.String(name) == key {
				return true
			}
		}
	}
	return false
}

// HasNetworks tells if getTopLevelNetworks() of a service finds a network that Coolify creates before a start.
func HasNetworks(source string) bool {
	document, err := ParseDocument(source)
	if err != nil || collect(get(document, "networks")).Len() > 0 {
		return true
	}
	return slices.ContainsFunc(collect(get(document, "services")).Values(), func(service any) bool {
		mode, isText := get(service, "network_mode").(string)
		return !isText || mode != "host" && !hasAnyPrefix(mode, "service:", "container:")
	})
}

// Services are the sections of the Compose services. It is empty for a file that is not valid YAML.
func Services(source string) *php.Array {
	document, err := ParseDocument(source)
	if services := get(document, "services"); err == nil && php.IsArray(services) {
		return services.(*php.Array)
	}
	return php.NewArray()
}

// BindSource is ComposeBindPathResolver::pathFromConfig(): the source of the one bind mount of a service at target.
// config is the output of "docker compose config". An empty service name means every service.
func BindSource(config, service, target string) (string, error) {
	document := php.DecodeJSON(config)
	if !php.IsArray(document) {
		var err error
		if document, err = ParseDocument(config); err != nil {
			return "", err
		}
	}
	services, _ := get(document, "services").(*php.Array)
	if services == nil {
		return "", &Error{Class: "RuntimeException", Message: "Docker Compose did not return a valid configuration."}
	}
	var kinds, sources []any
	for _, name := range services.Keys() {
		mounts, _ := get(services.Get(name), "volumes").(*php.Array)
		if mounts == nil || service != "" && php.String(name) != service {
			continue
		}
		for _, mount := range mounts.Values() {
			if get(mount, "target") != any(target) {
				continue
			}
			kind, source := get(mount, "type"), get(mount, "source")
			if i := slices.Index(sources, source); i < 0 || kinds[i] != kind {
				kinds, sources = append(kinds, kind), append(sources, source)
			}
		}
	}
	if len(sources) != 1 || kinds[0] != "bind" {
		return "", &Error{Class: "RuntimeException", Message: "Storage target does not identify one Compose bind mount."}
	}
	source, _ := sources[0].(string)
	if !strings.HasPrefix(source, "/") {
		return "", &Error{Class: "RuntimeException", Message: "Docker Compose returned an invalid bind source."}
	}
	return source, nil
}

var volumeMode = regexp.MustCompile(`^[a-zA-Z,]+\n?$`)

// volumeTargets is composeServiceVolumeTargets(): the container paths of the volumes of a Compose service. ok is false
// when a path is not literal.
func volumeTargets(volumes any) (targets []string, ok bool) {
	list, _ := volumes.(*php.Array)
	if list == nil {
		return nil, true
	}
	for _, volume := range list.Values() {
		var target any
		if php.IsArray(volume) {
			target = get(volume, "target")
		} else {
			// source:target:mode, where the source can contain colons, for example ${DATA:-/data}.
			parts := strings.Split(php.String(volume), ":")
			if len(parts) > 1 && volumeMode.MatchString(parts[len(parts)-1]) {
				parts = parts[:len(parts)-1]
			}
			target = parts[len(parts)-1]
		}
		path, isText := target.(string)
		if !isText || !strings.HasPrefix(path, "/") {
			return nil, false
		}
		targets = append(targets, mountPoint(path))
	}
	return targets, true
}

func mountPoint(path string) string {
	if path = strings.TrimRight(path, "/"); path == "" || path == "0" {
		return "/"
	}
	return path
}

// RemovedVolume is a container that would keep a volume that the user deleted, or a host directory at the path of an
// anonymous volume.
type RemovedVolume struct{ Container, Volume string }

// ContainersWithRemovedVolumes is composeContainersWithRemovedVolumes(). mounts has one JSON object for each container,
// and storages are the names of the volumes that the resource still has. Docker Compose also gives an anonymous volume
// the mount of the old container, where older Coolify versions mounted the host directory with the same path.
func ContainersWithRemovedVolumes(mounts string, services *php.Array, uuid string, storages []string) []RemovedVolume {
	found := php.NewArray()
	for line := range strings.SplitSeq(phpvalue.StrTrim(strings.ReplaceAll(mounts, "\r\n", "\n")), "\n") {
		container := php.DecodeJSON(line)
		service, isText := get(container, "service").(string)
		if !isText {
			continue
		}
		// data_get() reads a dot in the name as a level.
		section := get(services, strings.Split(service, ".")...)
		if !php.IsArray(section) {
			continue
		}
		targets, ok := volumeTargets(get(section, "volumes"))
		if !ok {
			continue
		}
		anonymous, _ := volumeTargets(collect(get(section, "volumes")).Filter(func(_, volume any) bool { return isAnonymousVolume(volume) }))
		var images []string
		for _, path := range collect(get(container, "imageVolumes")).StringKeys() {
			images = append(images, mountPoint(path))
		}
		for _, mount := range collect(get(container, "mounts")).Values() {
			name, path := php.String(get(mount, "Name")), mountPoint(php.String(get(mount, "Destination")))
			if get(mount, "Type") == "bind" && slices.Contains(anonymous, path) && mountPoint(php.String(get(mount, "Source"))) == path {
				found.Set(strings.TrimLeft(php.String(get(container, "name")), "/"), path)
				continue
			}
			if get(mount, "Type") != "volume" || !strings.HasPrefix(name, uuid+"_") || slices.Contains(storages, name) ||
				!slices.Contains(images, path) || slices.Contains(targets, path) {
				continue
			}
			found.Set(strings.TrimLeft(php.String(get(container, "name")), "/"), name)
		}
	}
	var out []RemovedVolume
	for _, name := range found.Keys() {
		out = append(out, RemovedVolume{php.String(name), php.String(found.Get(name))})
	}
	return out
}

// HasRemoteSecret is RemoteSecretReferences::containsReference(): the value reads a secret manager.
func HasRemoteSecret(value string) bool { return remoteReference.MatchString(value) }

// DomainsOfServices is the change of Application::reconcileDockerComposeDomains(): the domains under the names of the
// Compose services, without the domains of services that are gone. It is nil without a domain.
func DomainsOfServices(domains string, services []string) *string {
	kept := rekeyDomains(decodeDomains(&domains), services).Filter(func(name, _ any) bool {
		_, found := findServiceName(php.String(name), services)
		return found
	})
	if kept.Len() == 0 {
		return nil
	}
	return new(php.EncodeJSON(kept))
}
