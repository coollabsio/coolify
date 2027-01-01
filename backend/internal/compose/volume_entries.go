package compose

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// VolumeEntry tells how the current Compose file uses the storage entry of a volume.
type VolumeEntry struct {
	// Declared is isDeclaredInCompose(). It is also true when the Compose file cannot tell.
	Declared bool
	// ReplacedExternal is replacedExternalComposeVolume().
	ReplacedExternal *string
	// ReplacedHostPath is replacedComposeHostPath().
	ReplacedHostPath *string
	// IgnoresDriverOptions is ignoresComposeDriverOptionsOfDeclaration().
	IgnoresDriverOptions bool
}

// ExternalMount is a volume that Coolify does not own and that a service of the Compose file mounts.
type ExternalMount struct {
	Key, DockerName, Service string
	MountPaths               []string
}

// VolumeEntry describes a volume of the application. version is its compose_parsing_version.
func (a *Application) VolumeEntry(volume *Volume, version string) VolumeEntry {
	return newApplicationParser(a, ApplicationParse{}).volumeEntry("", volume, version)
}

// VolumeEntry describes a volume of a part of the service.
func (s *Service) VolumeEntry(part *Part, volume *Volume) VolumeEntry {
	return newServiceParser(s).volumeEntry(part.Name, volume, "")
}

// ExternalMounts is ResourceStorageMounts::externalVolumes() of an application that uses the current parser.
func (a *Application) ExternalMounts() ([]ExternalMount, error) {
	return newApplicationParser(a, ApplicationParse{}).newExternalMounts("", &a.Storages)
}

// ExternalMounts is ResourceStorageMounts::externalVolumes() of a part of the service.
func (s *Service) ExternalMounts(part *Part) ([]ExternalMount, error) {
	return newServiceParser(s).newExternalMounts(part.Name, &part.Storages)
}

// VariablePath is LocalFileVolume::variableHostPath() of a file of the application.
func (a *Application) VariablePath(source string) *string {
	return newApplicationParser(a, ApplicationParse{}).fileVariablePath(source)
}

// VariablePath is LocalFileVolume::variableHostPath() of a file of the service.
func (s *Service) VariablePath(source string) *string {
	return newServiceParser(s).fileVariablePath(source)
}

func (p *parser) fileVariablePath(source string) *string {
	if blank(&source) {
		return nil
	}
	if !strings.Contains(source, "$") {
		return &source
	}
	if path, ok := variablePath(source, p.volumeValues(false)); ok {
		return &path
	}
	return nil
}

// volumeEntry reads the Compose file once. service is the name of the part, "" for an application.
func (p *parser) volumeEntry(service string, volume *Volume, version string) (entry VolumeEntry) {
	entry.Declared = true
	if blank(&p.ComposeRaw) {
		return entry
	}
	document, err := ParseDocument(p.ComposeRaw)
	if err != nil {
		return entry
	}
	values := p.volumeValues(false)
	if failure := try(func() { entry.Declared = p.declares(document, service, volume, values) }); failure != nil {
		entry.Declared = true
	}
	if failure := try(func() { entry.ReplacedHostPath = p.replacedHostPath(document, service, volume, values) }); failure != nil {
		entry.ReplacedHostPath = nil
	}
	volumes, _ := get(document, "volumes").(*php.Array)
	if volumes == nil {
		return entry
	}
	for _, key := range volumes.StringKeys() {
		if !isExternalVolume(volumes.Get(key)) {
			continue
		}
		name := p.ownVolumeName(key)
		if number, err := strconv.Atoi(version); p.application != nil && (err != nil || number < 3) {
			if name = key; version == "2" {
				name = p.UUID + "-" + key
			}
		}
		if name != key && name == volume.Name {
			entry.ReplacedExternal = &key
			break
		}
	}
	entry.IgnoresDriverOptions = volume.IgnoreDriverOptions && p.hasDriverOptions(volumes, volume)
	return entry
}

func (p *parser) ownVolumeName(source string) string { return p.UUID + "_" + php.Slug(source) }

// composeServices are the services that can mount a storage of the part, or all services for an application.
func composeServices(document any, service string) *php.Array {
	section, found := lookup(document, "services")
	if !found {
		return php.NewArray()
	}
	services, ok := section.(*php.Array)
	if !ok {
		failAs("TypeError", "the services are not a list")
	}
	if service == "" {
		return services
	}
	return services.Filter(func(key, _ any) bool { return php.String(key) == service })
}

// serviceVolumes is data_get($service, 'volumes', []) in a foreach.
func serviceVolumes(section any) *php.Array {
	value, found := lookup(section, "volumes")
	if !found {
		return php.NewArray()
	}
	volumes, ok := value.(*php.Array)
	if !ok {
		failAs("ErrorException", "foreach() argument must be of type array|object")
	}
	return volumes
}

func (p *parser) declares(document any, service string, volume *Volume, values map[string]string) bool {
	topLevel := collect(get(document, "volumes"))
	for _, section := range composeServices(document, service).Values() {
		for _, mounted := range serviceVolumes(section).Values() {
			if p.mountsEntry(mounted, topLevel, volume, values) {
				return true
			}
		}
	}
	return false
}

func (p *parser) mountsEntry(mounted any, topLevel *php.Array, volume *Volume, values map[string]string) bool {
	var source, target string
	var named bool
	switch mounted := mounted.(type) {
	case string:
		parsed := parseVolume(mounted)
		if p.replacingPath(parsed.source, volume, values) != nil {
			return false
		}
		source, target, named = namedSource(parsed.source), parsed.target, true
	case *php.Array:
		named = php.Truthy(mounted.Get("source"))
		if mounted.Get("target") == nil {
			return false
		}
		source, target = text(mounted.Get("source")), text(mounted.Get("target"))
	}
	if strings.Contains(target, "${") {
		target = resolveVariables(target, values, false)
	}
	if !named || !php.Truthy(target) || "/"+strings.TrimLeft(target, "/") != volume.MountPath {
		return false
	}
	if declaration := topLevel.Get(source); isExternalVolume(declaration) {
		name := externalVolumeName(source, declaration.(*php.Array))
		return volume.IsExternal && (name == volume.Name || hasNameVariables(name))
	}
	name := p.ownVolumeName(source)
	return name == volume.Name || p.isOfOpenPreview(volume, name)
}

// isOfOpenPreview is isVolumeOfOpenPreview().
func (p *parser) isOfOpenPreview(volume *Volume, name string) bool {
	if p.application == nil {
		return false
	}
	number, ok := strings.CutPrefix(volume.Name, name+"-pr-")
	id, err := strconv.Atoi(number)
	return ok && err == nil && phpvalue.IsDigits(number) && slices.ContainsFunc(p.application.Previews, func(preview *Preview) bool { return preview.PullRequestID == id })
}

// replacingPath is replacesComposeHostPath().
func (p *parser) replacingPath(source string, volume *Volume, values map[string]string) *string {
	if name, ok := p.savedVolumeName(source); !ok || name != volume.Name {
		return nil
	}
	if path, ok := variablePath(source, values); ok {
		return &path
	}
	return nil
}

func (p *parser) replacedHostPath(document any, service string, volume *Volume, values map[string]string) *string {
	for _, section := range composeServices(document, service).Values() {
		for _, mounted := range serviceVolumes(section).Values() {
			if mounted, ok := mounted.(string); ok {
				if path := p.replacingPath(parseVolume(mounted).source, volume, values); path != nil {
					return path
				}
			}
		}
	}
	return nil
}

var previewVolume = regexp.MustCompile(`^-pr-\d+$`)

func (p *parser) hasDriverOptions(volumes *php.Array, volume *Volume) bool {
	for _, key := range volumes.StringKeys() {
		declaration, ok := volumes.Get(key).(*php.Array)
		if !ok || isExternalVolume(declaration) {
			continue
		}
		if rest, ok := strings.CutPrefix(volume.Name, p.ownVolumeName(key)); !ok || rest != "" && !previewVolume.MatchString(rest) {
			continue
		}
		return !php.Blank(declaration.Get("driver")) || !php.Blank(declaration.Get("driver_opts")) || !php.Blank(declaration.Get("labels"))
	}
	return false
}

// newExternalMounts are the external volumes without a storage entry. A volume that still has the entry with the name
// of Coolify, or an external entry at each of its paths, is not one of them.
func (p *parser) newExternalMounts(service string, storages *Storages) (mounts []ExternalMount, err error) {
	defer recoverError(&err)
	if blank(&p.ComposeRaw) {
		return nil, nil
	}
	document, failure := ParseDocument(p.ComposeRaw)
	if failure != nil {
		return nil, nil
	}
	var external []string
	for _, volume := range storages.Volumes {
		if volume.IsExternal {
			external = append(external, volume.MountPath)
		}
	}
	for _, mount := range p.externalMounts(document) {
		saved := !slices.ContainsFunc(mount.MountPaths, func(path string) bool { return !slices.Contains(external, "/"+strings.TrimLeft(path, "/")) })
		if (service == "" || mount.Service == service) && storages.volume(p.ownVolumeName(mount.Key)) == nil && !saved {
			mounts = append(mounts, *mount)
		}
	}
	return mounts, nil
}

// externalMounts is composeExternalVolumeMounts().
func (p *parser) externalMounts(document any) (mounts []*ExternalMount) {
	topLevel, isMap := get(document, "volumes").(*php.Array)
	services, ok := get(document, "services").(*php.Array)
	if !isMap || !ok {
		return nil
	}
	values := p.volumeValues(false)
	for _, name := range services.StringKeys() {
		volumes, _ := get(services.Get(name), "volumes").(*php.Array)
		if volumes == nil {
			continue
		}
		for _, volume := range volumes.Values() {
			var from, to any
			switch volume := volume.(type) {
			case string:
				parsed := parseVolume(volume)
				from, to = parsed.source, parsed.target
			case *php.Array:
				from, to = volume.Get("source"), volume.Get("target")
			}
			if from == nil || to == nil || php.IsArray(from) || php.IsArray(to) {
				continue
			}
			key, target := php.String(from), resolveVariables(php.String(to), values, true)
			declaration, _ := topLevel.Get(key).(*php.Array)
			if !isExternalVolume(topLevel.Get(key)) {
				continue
			}
			i := slices.IndexFunc(mounts, func(mount *ExternalMount) bool { return mount.Key == key && mount.Service == name })
			if i < 0 {
				dockerName := declaration.Get("name")
				if dockerName == nil {
					dockerName = get(declaration, "external", "name")
				}
				if dockerName == nil || php.IsArray(dockerName) {
					dockerName = key
				}
				i, mounts = len(mounts), append(mounts, &ExternalMount{Key: key, DockerName: php.String(dockerName), Service: name})
			}
			if !slices.Contains(mounts[i].MountPaths, target) {
				mounts[i].MountPaths = append(mounts[i].MountPaths, target)
			}
		}
	}
	return mounts
}
