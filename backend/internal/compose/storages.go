package compose

import (
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// MountsBind is LocalFileVolume::usesComposeBindSource(): the Compose file mounts a bind source at the path.
// service is the name of the part that owns the storage. It is empty for an application.
func MountsBind(source, service, mountPath string) (found bool) {
	if source == "" {
		return false
	}
	failure := try(func() {
		found = (&parser{Resource: &Resource{ComposeRaw: source}}).hasBindFor(mountOwner{service: service}, mountPath)
	})
	return found && failure == nil
}

// IsReadOnlyFile is LocalFileVolume::isReadOnlyVolume() of a storage of the application.
func (a *Application) IsReadOnlyFile(file *File) bool {
	return newApplicationParser(a, ApplicationParse{}).isReadOnly(mountOwner{Storages: &a.Storages}, file)
}

// IsReadOnlyFile is LocalFileVolume::isReadOnlyVolume() of a storage of the part. Parsers before version 4 kept the
// files of a service in the directory of the applications.
func (s *Service) IsReadOnlyFile(part *Part, file *File, ownDirectory bool) bool {
	s.isApplication = !ownDirectory
	defer func() { s.isApplication = false }()
	return newServiceParser(s).isReadOnly(mountOwner{Storages: &part.Storages, service: part.Name}, file)
}

func (p *parser) isReadOnly(owner mountOwner, file *File) bool {
	switch volume := p.mountedVolume(owner, file).(type) {
	case *php.Array:
		return php.Truthy(volume.Get("read_only"))
	case string:
		return slices.ContainsFunc(strings.Split(parseVolume(volume).mode, ","), func(option string) bool { return phpvalue.Trim(option) == "ro" })
	}
	return false
}

// CheckBindSource is validateComposeBindSource().
func CheckBindSource(source string) error {
	if failure := try(func() { checkBindSource(source) }); failure != nil {
		return failure
	}
	return nil
}

// FileServices are the names of the services that mount one of the sources at the target. The file must be valid.
func FileServices(source, target string, sources []string) []string {
	document, err := ParseDocument(source)
	if err != nil {
		return nil
	}
	services, ok := get(document, "services").(*php.Array)
	if !ok {
		return nil
	}
	var names []string
	for _, name := range services.Keys() {
		volumes, _ := get(services.Get(name), "volumes").(*php.Array)
		if volumes == nil {
			continue
		}
		for _, volume := range volumes.Values() {
			var from, to any
			switch volume := volume.(type) {
			case string:
				failure := try(func() {
					parsed := parseVolume(volume)
					from, to = parsed.source, parsed.target
				})
				if failure != nil {
					return nil
				}
			case *php.Array:
				from, to = volume.Get("source"), volume.Get("target")
			}
			if text, ok := from.(string); ok && to == target && slices.Contains(sources, text) && !slices.Contains(names, php.String(name)) {
				names = append(names, php.String(name))
			}
		}
	}
	return names
}
