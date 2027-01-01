package compose

import (
	"regexp"
	"slices"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"
)

// mountOwner is the row that owns the storages of a Compose service: the
// application, or a part of the service.
type mountOwner struct {
	*Storages
	service string // Compose service name of a part; "" for an application
}

// mountVolumes parses the volumes of one Compose service, updates the storage
// rows, and adds the named volumes to the top level of the document.
func (p *parser) mountVolumes(owner mountOwner, top *topLevel, volumes *php.Array) *php.Array {
	mounted := php.NewArray()
	for _, index := range volumes.Keys() {
		volume := p.mountVolume(owner, top, volumes.Get(index))
		forgetContentFields(volume)
		mounted.Set(index, volume)
	}
	return mounted
}

// mount is one volume of a Compose service in either syntax.
type mount struct {
	kind, source, target string
	mode                 string
	written              string // the source in the Compose file
	writtenTarget        string
	short                string     // the volume in the short syntax
	long                 *php.Array // the volume in the long syntax
	saved                *File
	content              *string
	isDirectory          bool
}

func (m *mount) volume() any {
	if m.long != nil {
		return m.long
	}
	return m.short
}

func (p *parser) mountVolume(owner mountOwner, top *topLevel, volume any) any {
	var m *mount
	switch volume := volume.(type) {
	case string:
		m = p.readShortVolume(owner, volume)
	case *php.Array:
		m = p.readLongVolume(owner, volume)
	default:
		failAs("Error", "Call to a member function value() on null")
	}
	if isAnonymousVolume(volume) && !p.keepsAnonymousMount(owner, m) {
		if m.long == nil && m.target != m.writtenTarget {
			return m.target
		}
		return m.volume() // Docker makes the volume, so it gets no row
	}
	switch m.kind {
	case "bind":
		return p.mountBind(owner, m)
	case "volume":
		return p.mountNamed(owner, top, m)
	}
	return m.volume()
}

// keepsAnonymousMount is the opposite of useComposeAnonymousVolumeAsWritten(). Older Coolify versions mounted the host
// directory with the same path for the short syntax, and the volume "{uuid}_" for the long syntax. While the storage
// entry of that mount exists, the resource keeps it, so its data does not move.
func (p *parser) keepsAnonymousMount(owner mountOwner, m *mount) bool {
	if m.long != nil {
		return owner.volume(p.UUID+"_") != nil
	}
	if m.saved == nil {
		return false
	}
	p.warn("The volume " + m.saved.MountPath + " has no host path in the Compose file, but it still mounts the directory " + m.saved.FsPath +
		" of the server, so its data does not move. To use an anonymous volume, copy the data that you need, delete the storage entry " +
		m.saved.FsPath + " in Persistent Storage, and redeploy.")
	return true
}

func (p *parser) readShortVolume(owner mountOwner, volume string) *mount {
	parsed := parseVolume(volume)
	m := &mount{kind: "volume", short: volume, mode: parsed.mode, written: parsed.source, writtenTarget: parsed.target}
	m.target = p.resolveTarget(parsed.target, volumeStringPrefix)
	m.source = p.variableSource(owner, parsed.source)
	m.saved = p.findFile(owner, m.source, m.target, &volume)
	if isLocalPath(m.source) {
		name, ok := p.savedVolumeName(m.source)
		if !ok || owner.volume(name) == nil {
			p.checkBindVariables(m.source)
			m.kind = "bind"
			m.isDirectory = true
			if m.saved != nil {
				m.content, m.isDirectory = m.saved.Content, m.saved.IsDirectory
			}
			return m
		}
	}
	p.keepNamedVolume(owner, m.source, m.target)
	return m
}

var simpleBind = regexp.MustCompile(`^\$(?:\{([a-zA-Z_]\w*)\}|([a-zA-Z_]\w*))(/[^$]*)?$`)

func (p *parser) longBindSource(source string, preview bool) string {
	match := simpleBind.FindStringSubmatch(source)
	if match == nil {
		p.checkBindVariables(source)
		return source
	}
	value := p.volumeValues(preview)[match[1]+match[2]]
	if !(hasAnyPrefix(value, "/", "./", "../") || value == "." || value == "..") || try(func() { checkShellSafe(value, "volume source") }) != nil {
		return source
	}
	if match[3] != "" {
		return strings.TrimRight(value, "/") + match[3]
	}
	return value
}

func (p *parser) readLongVolume(owner mountOwner, volume *php.Array) *mount {
	m := &mount{kind: getText(volume, "type"), source: getText(volume, "source"), long: volume}
	m.written = m.source
	target := getText(volume, "target")
	if php.Truthy(m.source) {
		checkBindSource(m.source)
		if m.kind == "bind" {
			m.source = p.longBindSource(m.source, p.pullRequest != 0)
		}
	}
	checkContentSource(volume)
	m.target = p.resolveTarget(target, volumeArrayPrefix)
	if m.target != target {
		volume.Set("target", m.target)
	}
	if err := try(func() { checkShellSafe(m.target, "volume target") }); err != nil {
		fail("%s: %s Please use safe path names without shell metacharacters.", volumeArrayPrefix, err.Message)
	}
	var written *string
	if m.kind != "bind" {
		written = ptr("")
	}
	if m.saved = p.findFile(owner, m.source, m.target, written); m.saved != nil {
		m.content, m.isDirectory = m.saved.Content, m.saved.IsDirectory
		return m
	}
	if content := volume.Get("content"); content != nil {
		m.content = ptr(text(content))
	}
	isDirectory := volume.Get("is_directory")
	if isDirectory == nil {
		isDirectory = volume.Get("isDirectory")
	}
	m.isDirectory = m.content == nil
	if isDirectory != nil {
		m.isDirectory = php.Truthy(isDirectory)
	}
	return m
}

// resolveTarget is resolveComposeVolumeTarget(). It needs a value for each variable.
func (p *parser) resolveTarget(target, prefix string) string {
	if !strings.Contains(target, "${") {
		return target
	}
	if p.targetValues == nil {
		p.targetValues = p.volumeValues(p.pullRequest != 0)
	}
	replaceReferences(target, func(reference variableReference) string {
		if strings.Contains(resolveVariables(reference.text, p.targetValues, true), "${") {
			fail("%s: the container path %s uses the variable %s, which has no value. "+
				"Set %s in the environment variables of the resource, or add a default, for example ${%s:-/data}.",
				prefix, target, reference.name, reference.name, reference.name)
		}
		return ""
	})
	resolved := resolveVariables(target, p.targetValues, true)
	checkVolumeTarget(resolved, prefix)
	return resolved
}

// savedVolumeName is composeShortVolumeSavedName(): the name of the volume
// that Coolify made from a source that starts with a variable.
func (p *parser) savedVolumeName(source string) (string, bool) {
	if !strings.HasPrefix(source, "$") {
		return "", false
	}
	return p.UUID + "_" + php.Slug(namedSource(source)), true
}

// variablePath is composeShortVolumeVariableHostPath().
func variablePath(source string, values map[string]string) (string, bool) {
	path := resolveVariables(source, values, false)
	return path, !strings.Contains(path, "${") && isLocalPath(path)
}

// variableSource is composeShortVolumeVariableSource(): "${DATA}" is a bind when its value is a path.
func (p *parser) variableSource(owner mountOwner, source string) string {
	if isLocalPath(source) || !strings.HasPrefix(source, "${") {
		return source
	}
	path, ok := variablePath(source, p.volumeValues(p.pullRequest != 0))
	if name, _ := p.savedVolumeName(source); !ok || owner.volume(name) != nil {
		return source
	}
	checkBindSource(path)
	checkShellSafe(path, "volume source")
	return path
}

// keepNamedVolume is keepSavedComposeNamedVolume().
func (p *parser) keepNamedVolume(owner mountOwner, source, target string) {
	name, ok := p.savedVolumeName(source)
	if !ok {
		return
	}
	path, ok := variablePath(source, p.volumeValues(p.pullRequest != 0))
	if !ok {
		return
	}
	if p.pullRequest == 0 {
		for _, candidate := range []string{source, path} {
			owner.forgetBind(legacyLocalPath(candidate, p.directory()), target)
			owner.forgetBind(localPath(candidate, p.directory()), target)
		}
	}
	p.warn("The volume " + name + " stays in use, so its data does not move. Its variable gives the host path " + path +
		". To use that path, copy the data, delete the storage entry " + name + " in Persistent Storage, and redeploy.")
}

func (p *parser) checkBindVariables(source string) {
	if !strings.Contains(source, "${") {
		return
	}
	values := make(map[string]string)
	for _, variable := range p.volumeVariables(p.pullRequest != 0) {
		values[variable.Key] = phpvalue.OrEmpty(p.realValue(variable))
	}
	for _, match := range bindVariables.FindAllStringSubmatch(source, -1) {
		name, value := match[1], values[match[1]]
		if blank(&value) {
			if match[2] == "}" && !hasAnyPrefix(name, "COOLIFY_", "SERVICE_") {
				fail("Invalid Docker volume definition: the host path %s uses the variable %s, which has no value. "+
					"Set %s in the environment variables of the resource, or add a default, for example ${%s:-/data}.", source, name, name, name)
			}
			continue
		}
		if strings.Contains(value, "$") || remoteReference.MatchString(value) {
			continue
		}
		if err := try(func() { checkShellSafe(value, "volume source") }); err != nil {
			fail("Invalid Docker volume definition: the value of %s is not a safe path. %s", name, err.Message)
		}
	}
}

func (p *parser) mountBind(owner mountOwner, m *mount) any {
	switch m.source {
	case "/var/run/docker.sock", "/tmp", "/tmp/":
		return m.withSource(m.source)
	}
	var renamed *File
	sameSource := true
	if p.pullRequest != 0 && strings.HasPrefix(m.written, "$") {
		if m.long != nil {
			sameSource = p.longBindSource(m.written, false) == m.source
		} else if path, ok := variablePath(m.written, p.volumeValues(false)); ok {
			sameSource = path == m.source
		} else {
			sameSource = m.source == m.written
		}
	}
	if m.saved == nil && !p.keepsRows && sameSource {
		if strings.HasPrefix(m.written, "$") && !strings.Contains(m.source, "$") {
			for _, file := range owner.Files {
				if file.FsPath == m.written && file.MountPath == m.target && !file.IsHostFile {
					renamed = file
					break
				}
			}
		}
		if renamed == nil {
			renamed = p.findRenamedFile(owner, m.target)
		}
		if renamed != nil {
			m.saved, m.content, m.isDirectory = renamed, renamed.Content, renamed.IsDirectory
		}
	}
	var savedPath *string
	if m.saved != nil {
		savedPath = &m.saved.FsPath
	}
	source, variableSource := p.keepBindSource(bindPath(m.source, p.directory(), savedPath), m)
	stored := source
	if p.pullRequest != 0 && m.long != nil && blank(m.content) && simpleBind.MatchString(m.written) {
		source = legacyLocalPath(m.written, p.directory())
	}
	if m.saved == nil || m.saved.PreviewSuffix {
		source = previewName(source, p.pullRequest)
	}
	if !p.keepsRows {
		if keepsMissingHostPath(m.volume()) {
			owner.forgetBind(stored, m.target)
		} else {
			if renamed != nil {
				renamed.FsPath = stored
			}
			p.saveFile(owner, stored, variableSource, m)
			if p.pullRequest == 0 && strings.HasPrefix(m.written, "$") && m.written != stored {
				owner.forgetBind(m.written, m.target)
			}
		}
	}
	return m.withSource(strings.ReplaceAll(source, p.directory(), p.Server.hostPath(p.directory())))
}

func (m *mount) withSource(source string) any {
	if m.long != nil {
		return longBind(m.long, source)
	}
	return parsedVolume{source, m.target, m.mode}.String()
}

// keepBindSource is keepSavedComposeBindSource(). A storage with a host path
// keeps it when the variable in the Compose file changes, so no data moves.
func (p *parser) keepBindSource(source string, m *mount) (kept string, variableSource *string) {
	if m.saved == nil || !strings.Contains(m.written, "${") {
		return source, nil
	}
	saved := m.saved.FsPath
	if !strings.HasPrefix(saved, "/") || strings.Contains(saved, "$") || saved == source {
		return source, nil
	}
	path, ok := source, true
	if strings.Contains(source, "$") {
		path, ok = variablePath(source, p.volumeValues(false))
	}
	if ok && path == saved {
		return saved, nil
	}
	warning := "The storage " + m.saved.MountPath + " keeps its host path " + saved + ", so its data does not move. "
	if ok {
		warning += "Its Compose source now gives " + path + ". To use that path, move the data, then open the storage and click Use the new path."
	} else {
		warning += "Its Compose source is now " + source + ", which Docker Compose resolves. To use it, open the storage and click Use the new path."
	}
	p.warn(warning)
	return saved, &source
}

func (p *parser) mountNamed(owner mountOwner, top *topLevel, m *mount) any {
	source := m.source
	written := m.volume()
	if m.long == nil {
		source = namedSource(source)
		if m.writtenTarget != m.target {
			written = parsedVolume{m.written, m.target, m.mode}.String()
		}
	}
	isPreview := p.pullRequest != 0
	name := p.UUID + "_" + php.Slug(source)
	declaration := top.volumes.Get(source)
	if !isPreview {
		if p.usesExternalVolume(owner.Storages, top.volumes, source, name) {
			p.saveExternalVolume(owner.Storages, source, declaration.(*php.Array), m.target)
			return written
		}
		if isNetworkVolume(declaration) {
			return written
		}
	}
	// A preview never mounts an external or a network volume of the application.
	isOwn := isPreview && (isNetworkVolume(declaration) || externalVolume(top.volumes, source) != nil)
	if isOwn {
		p.ownPreviewVolumes = append(p.ownPreviewVolumes, source)
	}
	shared := owner.volume(name)
	isShared := isPreview && !isOwn && shared != nil && !shared.PreviewSuffix
	if !isShared {
		name = previewName(name, p.pullRequest)
	}
	saved := p.saveVolume(owner.Storages, name, m.target)
	if isOwn {
		top.volumes.Set(name, php.Map("name", name))
	} else {
		top.volumes.Set(name, renamedVolume(declaration, name, saved.IgnoreDriverOptions, isPreview && !isShared))
	}
	if m.long != nil {
		m.long.Set("source", name)
		return m.long
	}
	return parsedVolume{name, m.target, m.mode}.String()
}

// findFile is findLocalFileVolumeConfig(). volume is nil for a bind in the long syntax.
func (p *parser) findFile(owner mountOwner, source, target string, volume *string) *File {
	sources := []string{source}
	if volume != nil && strings.Contains(*volume, "${") {
		_ = try(func() {
			if fallback := resolveVariables(parseVolume(*volume).source, nil, false); fallback != source {
				sources = append(sources, fallback)
			}
		})
	}
	if strings.Contains(source, "${") {
		sources = append(sources, resolveVariables(source, p.volumeValues(false), false), resolveVariables(source, nil, false))
	}
	for _, candidate := range sources {
		if volume != nil && !isLocalPath(candidate) {
			continue
		}
		for _, file := range owner.Files {
			if file.MountPath == target && isSameOrPreview(file.FsPath, bindPath(candidate, p.directory(), &file.FsPath)) {
				return file
			}
		}
	}
	return nil
}

// findRenamedFile finds the only storage of the target that the Compose file no longer uses.
func (p *parser) findRenamedFile(owner mountOwner, target string) *File {
	var found *File
	for _, file := range owner.Files {
		if file.MountPath != target || file.IsHostFile || p.isMounted(owner, file) {
			continue
		}
		if found != nil {
			return nil
		}
		found = file
	}
	return found
}

// composeServices returns the services of the Compose file that can mount a storage of the owner.
func (p *parser) composeServices(owner mountOwner) []any {
	services := get(mustParse(p.ComposeRaw), "services")
	if owner.service != "" {
		return []any{get(services, strings.Split(owner.service, ".")...)} // PHP reads a dot in the name as a path
	}
	return collect(services).Values()
}

// isMounted is LocalFileVolume::isUsedInCompose().
func (p *parser) isMounted(owner mountOwner, file *File) bool {
	return p.mountedVolume(owner, file) != nil
}

// mountedVolume is LocalFileVolume::composeVolume(): the volume of the Compose file that mounts the file, or nil.
func (p *parser) mountedVolume(owner mountOwner, file *File) (mounted any) {
	previews := []bool{false}
	if p.application != nil {
		previews = append(previews, true)
	}
	mountPath := func(target string) string {
		if !strings.Contains(target, "${") {
			return target
		}
		return resolveVariables(target, p.volumeValues(false), false)
	}
	failure := try(func() {
		for _, service := range p.composeServices(owner) {
			volumes, ok := lookup(service, "volumes")
			if ok && !php.IsArray(volumes) {
				return // PHP fails to loop over the value
			}
			for _, volume := range collect(volumes).Values() {
				var source, target string
				resolves := false
				switch volume := volume.(type) {
				case string:
					parsed := parseVolume(volume)
					source, target, resolves = parsed.source, mountPath(parsed.target), true
				case *php.Array:
					var hasSource, hasTarget bool
					source, hasSource = volume.Get("source").(string)
					target, hasTarget = volume.Get("target").(string)
					if !hasSource || !hasTarget {
						continue
					}
					target, resolves = mountPath(target), volume.Get("type") == "bind"
				default:
					continue
				}
				sources := []string{source}
				if resolves && strings.Contains(source, "${") {
					for _, preview := range previews {
						sources = append(sources, resolveVariables(source, p.volumeValues(preview), false))
					}
				}
				if slices.ContainsFunc(sources, func(source string) bool { return p.isMountOf(file, source, target) }) {
					mounted = volume
					return
				}
			}
		}
	})
	if failure != nil {
		return nil
	}
	return mounted
}

func (p *parser) isMountOf(file *File, source, target string) bool {
	if strings.TrimLeft(target, "/") != strings.TrimLeft(file.MountPath, "/") {
		return false
	}
	resolved := bindPath(source, p.directory(), &file.FsPath)
	return resolved == file.FsPath || resolved == localPath(file.FsPath, p.directory())
}

func (p *parser) saveFile(owner mountOwner, path string, variableSource *string, m *mount) {
	var file *File
	for _, candidate := range owner.Files {
		if candidate.FsPath == path && candidate.MountPath == m.target {
			file = candidate
			break
		}
	}
	if file == nil {
		file = &File{FsPath: path, MountPath: m.target, PreviewSuffix: true}
		owner.Files = append(owner.Files, file)
		file.Pending = p.hasBindFor(owner, m.target)
		p.record(Created, file)
	}
	file.VariableFsPath, file.Content, file.IsDirectory, file.Touched = variableSource, m.content, m.isDirectory, true
	p.mounted = append(p.mounted, file)
}

// hasBindFor is LocalFileVolume::usesComposeBindSource(): the next deployment creates the file from the Compose file.
func (p *parser) hasBindFor(owner mountOwner, mountPath string) bool {
	services := collect(get(mustParse(p.ComposeRaw), "services"))
	candidates := services.Values()
	if owner.service != "" {
		candidates = []any{services.Get(owner.service)}
	}
	mountPath = strings.TrimRight(mountPath, "/")
	for _, service := range candidates {
		volumes, _ := get(service, "volumes").(*php.Array)
		if volumes == nil {
			continue
		}
		for _, volume := range volumes.Values() {
			var source, target string
			isBind := false
			switch volume := volume.(type) {
			case string:
				parsed := parseVolume(volume)
				source, target = parsed.source, parsed.target
			case *php.Array:
				source, target = getText(volume, "source"), getText(volume, "target")
				isBind = volume.Get("type") == "bind"
			default:
				continue
			}
			if (isBind || isLocalPath(source)) && target != "" && strings.TrimRight(target, "/") == mountPath {
				return true
			}
		}
	}
	return false
}

// forgetBind is forgetComposeBindStorage().
func (s *Storages) forgetBind(path, mountPath string) {
	s.Files = slices.DeleteFunc(s.Files, func(file *File) bool {
		return file.FsPath == path && file.MountPath == mountPath && !file.IsHostFile && !file.HasBackups
	})
}

// syncFileStatuses is syncComposeFileStorageStatuses().
func (s *Storages) syncFileStatuses(mounted []*File) {
	for _, file := range s.Files {
		if slices.Contains(mounted, file) {
			file.ComposeStatus = ptr(composeStatusActive)
		} else if phpvalue.OrEmpty(file.ComposeStatus) == composeStatusActive {
			file.ComposeStatus = ptr(composeStatusDetached)
		}
	}
}
