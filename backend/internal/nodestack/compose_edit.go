package nodestack

import (
	"maps"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/workload"
	"app/models"
)

const composeEditMountPathError = "Enter an absolute path inside the container, for example /data. It cannot be /, contain .., a comma, or a null byte."

// HasGit tells whether the stack reads its Compose file from a Git repository.
func HasGit(stack *models.NodeStack) bool { return gitOf(stack) != nil }

// ComposeFile is the Compose file of one service of a stack. The file stays the only definition of the stack, so a new volume or file
// of a service goes into it.
type ComposeFile struct{ document, services, service *php.Array }

type composeEditMount struct {
	source, path, content string
	file                  bool // It has its content in the Compose file.
}

func composeEditInvalid(field, message string) error {
	errs := apiwrite.NewErrors()
	errs.Add(field, message)
	return &workload.Invalid{Errors: errs}
}

func composeEditMountOf(entry any) composeEditMount {
	m, target := composeEditMount{}, ""
	switch entry := entry.(type) {
	case string:
		target = entry
		if strings.Contains(entry, ":") {
			var err error
			if m.source, target, _, err = compose.SplitVolume(entry); err != nil {
				return m
			}
		}
	case *php.Array:
		m.source, target = php.String(entry.Get("source")), php.String(entry.Get("target"))
		m.file = entry.Get("content") != nil && !php.Truthy(entry.Get("isDirectory")) && !php.Truthy(entry.Get("is_directory"))
		m.content = php.String(entry.Get("content"))
	}
	m.source = compose.VolumeSource(m.source)
	m.path, _ = workload.NormalizeMountPath(target)
	return m
}

// ParseCompose reads the Compose file of one service of a stack.
func ParseCompose(source, service string) (*ComposeFile, error) {
	document, err := compose.ParseDocument(source)
	if err != nil {
		return nil, &workload.Refusal{Message: "The Compose file is not valid YAML: " + err.Error()}
	}
	f := &ComposeFile{}
	if f.document, _ = document.(*php.Array); f.document != nil {
		if f.services, _ = f.document.Get("services").(*php.Array); f.services != nil {
			f.service, _ = f.services.Get(service).(*php.Array)
		}
	}
	if f.service == nil {
		return nil, &workload.Refusal{Message: "The Compose file has no service " + service + "."}
	}
	return f, nil
}

func composeEditEntriesOf(service *php.Array) []any {
	list, _ := service.Get("volumes").(*php.Array)
	if list == nil {
		return nil
	}
	return list.Values()
}

func (f *ComposeFile) setEntries(entries []any) {
	if len(entries) == 0 {
		f.service.Delete("volumes")
		return
	}
	f.service.Set("volumes", php.List(entries...))
}

// uses tells whether a service mounts the volume with this key.
func (f *ComposeFile) uses(source string) bool {
	return composeEditServicesUse(f.services, source)
}

func composeEditServicesUse(services *php.Array, source string) bool {
	if services == nil {
		return false
	}
	for _, value := range services.Values() {
		service, ok := value.(*php.Array)
		if !ok {
			continue
		}
		for _, entry := range composeEditEntriesOf(service) {
			if m := composeEditMountOf(entry); !m.file && m.source == source {
				return true
			}
		}
	}
	return false
}

// AddVolume adds a named volume that the service mounts.
func (f *ComposeFile) AddVolume(name, mountPath string) error {
	path, ok := workload.NormalizeMountPath(mountPath)
	if !ok {
		return composeEditInvalid("mount_path", composeEditMountPathError)
	}
	source := php.Slug(name)
	if source == "" {
		return composeEditInvalid("name", "Use at least one letter or number.")
	}
	entries := composeEditEntriesOf(f.service)
	for _, entry := range entries {
		if composeEditMountOf(entry).path == path {
			return composeEditInvalid("mount_path", "The service already mounts "+path+".")
		}
	}
	volumes, _ := f.document.Get("volumes").(*php.Array)
	if volumes == nil {
		volumes = php.NewArray()
	}
	if volumes.Has(source) || f.uses(source) {
		return composeEditInvalid("name", "The Compose file has a volume "+source+" already. Choose another name.")
	}
	volumes.Set(source, nil)
	f.document.Set("volumes", volumes)
	f.setEntries(append(entries, source+":"+path))
	return nil
}

// RemoveVolume removes the mounts of the service at the path. It tells whether the service had one.
func (f *ComposeFile) RemoveVolume(path string) (removed bool) {
	kept, sources := []any{}, []string{}
	for _, entry := range composeEditEntriesOf(f.service) {
		if m := composeEditMountOf(entry); !m.file && m.path == path {
			sources = append(sources, m.source)
		} else {
			kept = append(kept, entry)
		}
	}
	f.setEntries(kept)
	if volumes, _ := f.document.Get("volumes").(*php.Array); volumes != nil {
		for _, source := range sources {
			if !f.uses(source) {
				volumes.Delete(source)
			}
		}
		if volumes.Len() == 0 {
			f.document.Delete("volumes")
		}
	}
	return len(sources) > 0
}

// MoveVolume changes the mount path of the service at oldPath to newPath.
func (f *ComposeFile) MoveVolume(oldPath, newPath string) error {
	path, ok := workload.NormalizeMountPath(newPath)
	if !ok {
		return composeEditInvalid("mount_path", composeEditMountPathError)
	}
	if path == oldPath {
		return nil
	}
	entries := composeEditEntriesOf(f.service)
	at := -1
	for i, entry := range entries {
		m := composeEditMountOf(entry)
		if m.path == path && m.path != oldPath {
			return composeEditInvalid("mount_path", "The service already mounts "+path+".")
		}
		if !m.file && m.path == oldPath && at < 0 {
			at = i
		}
	}
	if at < 0 {
		return &workload.Refusal{Message: "The Compose file has no volume at " + oldPath + " for this service anymore. Reload the page."}
	}
	switch entry := entries[at].(type) {
	case string:
		source, _, mode, err := compose.SplitVolume(entry)
		if err != nil {
			return &workload.Refusal{Message: "The Compose file has a volume that is not valid: " + err.Error()}
		}
		moved := source + ":" + path
		if mode != "" {
			moved += ":" + mode
		}
		entries[at] = moved
	case *php.Array:
		entry.Set("target", path)
	default:
		return &workload.Refusal{Message: "The Compose file has a volume at " + oldPath + " that is not valid."}
	}
	f.setEntries(entries)
	return nil
}

// SaveFile adds a file, or changes the one at previous.
func (f *ComposeFile) SaveFile(previous, path, content string) error {
	if path = strings.TrimSpace(path); !workload.ValidFilePath(path) {
		return composeEditInvalid("path", "The path "+path+" is invalid. Use an absolute path to a file without .., //, a comma, or a trailing /, and not below /proc, /sys, /dev, or /run/secrets.")
	}
	if len(content) > 1<<20 || strings.Contains(content, "\x00") {
		return composeEditInvalid("content", "The content can have at most 1 MiB and no null byte.")
	}
	entries, at := composeEditEntriesOf(f.service), -1
	for i, entry := range entries {
		m := composeEditMountOf(entry)
		if previous != "" && m.file && m.path == previous {
			at = i
		} else if m.path == path {
			return composeEditInvalid("path", "The service already mounts "+path+".")
		}
	}
	if previous == "" {
		name := php.Slug(strings.ReplaceAll(path, "/", "-"))
		if name == "" {
			name = "file"
		}
		f.setEntries(append(entries, php.Map("type", "bind", "source", "./"+name, "target", path, "content", content)))
		return nil
	}
	if at < 0 {
		return &workload.Refusal{Message: "The Compose file has no file " + previous + " for this service anymore. Reload the page."}
	}
	entry := entries[at].(*php.Array)
	entry.Set("target", path)
	entry.Set("content", content)
	f.setEntries(entries)
	return nil
}

// RemoveFile removes the file at the path from the service.
func (f *ComposeFile) RemoveFile(path string) {
	kept := []any{}
	for _, entry := range composeEditEntriesOf(f.service) {
		if m := composeEditMountOf(entry); !m.file || m.path != path {
			kept = append(kept, entry)
		}
	}
	f.setEntries(kept)
}

// Files are the files of the service in the Compose file.
func (f *ComposeFile) Files() []Mounted {
	var files []Mounted
	for _, entry := range composeEditEntriesOf(f.service) {
		if m := composeEditMountOf(entry); m.file {
			files = append(files, Mounted{Path: m.path, Content: m.content})
		}
	}
	return files
}

// Dump writes the Compose file.
func (f *ComposeFile) Dump() string {
	return composeEditDump(f.document)
}

func composeEditDump(document *php.Array) string {
	return yaml.Dump(document, yaml.Options{Inline: 10, Indent: 2, LiteralBlock: true})
}

func composeEditRemoveDependency(service *php.Array, name string) {
	value := service.Get("depends_on")
	depends, _ := value.(*php.Array)
	if depends == nil {
		if text, ok := value.(string); ok && text == name {
			service.Delete("depends_on")
		}
		return
	}
	if depends.IsList() {
		kept := []any{}
		for _, item := range depends.Values() {
			if php.String(item) != name {
				kept = append(kept, item)
			}
		}
		if len(kept) == 0 {
			service.Delete("depends_on")
		} else {
			service.Set("depends_on", php.List(kept...))
		}
		return
	}
	depends.Delete(name)
	if depends.Len() == 0 {
		service.Delete("depends_on")
	}
}

// composeRemoveService removes one service from a Compose file, with the entries of other services that depend on it and the
// top-level volumes that it used and no other service uses. It gives the new file and false when the file stays as it is.
func composeRemoveService(source, name string, values map[string]string) (string, bool) {
	document, err := compose.ParseDocument(source)
	if err != nil {
		return source, false
	}
	doc, _ := document.(*php.Array)
	if doc == nil {
		return source, false
	}
	services, _ := doc.Get("services").(*php.Array)
	if services == nil || !services.Has(name) || services.Len() <= 1 {
		return source, false
	}
	used := map[string]bool{}
	if service, _ := services.Get(name).(*php.Array); service != nil {
		for _, entry := range composeEditEntriesOf(service) {
			if m := composeEditMountOf(entry); !m.file && m.source != "" {
				used[m.source] = true
			}
		}
	}
	services.Delete(name)
	for _, value := range services.Values() {
		if service, ok := value.(*php.Array); ok {
			composeEditRemoveDependency(service, name)
		}
	}
	if volumes, _ := doc.Get("volumes").(*php.Array); volumes != nil {
		for _, key := range volumes.Keys() {
			sourceName := php.String(key)
			if used[sourceName] && !composeEditServicesUse(services, sourceName) {
				volumes.Delete(key)
			}
		}
		if volumes.Len() == 0 {
			doc.Delete("volumes")
		}
	}
	next := composeEditDump(doc)
	file, err := Parse(next)
	if err != nil {
		return source, false
	}
	if _, err := file.Services(maps.Clone(values), nil, nil); err != nil {
		return source, false
	}
	return next, true
}

// OnStackServiceDeleted removes a deleted service from the Compose file of its stack. Package nodestack sets it.
func init() { workload.OnStackServiceDeleted = composeServiceDeleted }

func composeServiceDeleted(u *apiwrite.Unit, id int64) error {
	service, err := models.First[models.NodeWorkload](u.Ctx, "", "id=$1", id)
	if err != nil || service == nil || service.NodeStackID == nil || service.StackService == nil {
		return err
	}
	stack, err := models.Lock[models.NodeStack](u.Ctx, *service.NodeStackID)
	if err != nil || stack == nil || gitOf(stack) != nil {
		return err
	}
	values, err := stored(u, stack)
	if err != nil {
		return err
	}
	source, changed := composeRemoveService(stack.ComposeRaw, *service.StackService, values)
	if !changed {
		return nil
	}
	file, err := Parse(source)
	if err != nil {
		return nil
	}
	columns := apiwrite.M("compose_raw", source)
	if err := file.store(columns); err != nil {
		return err
	}
	return models.Update(u.Ctx, stack, columns)
}
