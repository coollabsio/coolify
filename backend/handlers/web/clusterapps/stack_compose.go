package clusterapps

import (
	"context"
	"crypto/md5"
	"fmt"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/nodestack"
	"app/internal/webauth"
	"app/internal/workload"
)

// composeFile is the Compose file of the stack of a service. The file stays the only definition of the stack, so a new volume or file of
// a service goes into it.
type composeFile struct{ document, services, service *php.Array }

// composeMount is an entry in `volumes` of a service.
type composeMount struct {
	source, path, content string
	file                  bool // It has its content in the Compose file.
}

func mountOf(entry any) composeMount {
	m, target := composeMount{}, ""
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

func parseCompose(source, service string) (*composeFile, error) {
	document, err := compose.ParseDocument(source)
	if err != nil {
		return nil, &workload.Refusal{Message: "The Compose file is not valid YAML: " + err.Error()}
	}
	f := &composeFile{}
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

func entriesOf(service *php.Array) []any {
	list, _ := service.Get("volumes").(*php.Array)
	if list == nil {
		return nil
	}
	return list.Values()
}

func (f *composeFile) setEntries(entries []any) {
	if len(entries) == 0 {
		f.service.Delete("volumes")
		return
	}
	f.service.Set("volumes", php.List(entries...))
}

// uses tells whether a service mounts the volume with this key.
func (f *composeFile) uses(source string) bool {
	for _, service := range f.services.Values() {
		if service, ok := service.(*php.Array); ok {
			for _, entry := range entriesOf(service) {
				if m := mountOf(entry); !m.file && m.source == source {
					return true
				}
			}
		}
	}
	return false
}

func (f *composeFile) addVolume(name, mountPath string) error {
	path, ok := workload.NormalizeMountPath(mountPath)
	if !ok {
		return webauth.Fail("newVolumeMountPath", "Enter an absolute path inside the container, for example /data. It cannot be /, contain .., a comma, or a null byte.")
	}
	source := php.Slug(name)
	if source == "" {
		return webauth.Fail("newVolumeName", "Use at least one letter or number.")
	}
	entries := entriesOf(f.service)
	for _, entry := range entries {
		if mountOf(entry).path == path {
			return webauth.Fail("newVolumeMountPath", "The service already mounts "+path+".")
		}
	}
	volumes, _ := f.document.Get("volumes").(*php.Array)
	if volumes == nil {
		volumes = php.NewArray()
	}
	if volumes.Has(source) || f.uses(source) {
		return webauth.Fail("newVolumeName", "The Compose file has a volume "+source+" already. Choose another name.")
	}
	volumes.Set(source, nil)
	f.document.Set("volumes", volumes)
	f.setEntries(append(entries, source+":"+path))
	return nil
}

// removeVolume tells whether the service had a volume at the path.
func (f *composeFile) removeVolume(path string) (removed bool) {
	kept, sources := []any{}, []string{}
	for _, entry := range entriesOf(f.service) {
		if m := mountOf(entry); !m.file && m.path == path {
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

// saveFile adds a file, or changes the one at previous.
func (f *composeFile) saveFile(previous, path, content string) error {
	if path = strings.TrimSpace(path); !workload.ValidFilePath(path) {
		return webauth.Fail("path", "The path "+path+" is invalid. Use an absolute path to a file without .., //, a comma, or a trailing /, and not below /proc, /sys, /dev, or /run/secrets.")
	}
	if len(content) > 1<<20 || strings.Contains(content, "\x00") {
		return webauth.Fail("content", "The content can have at most 1 MiB and no null byte.")
	}
	entries, at := entriesOf(f.service), -1
	for i, entry := range entries {
		m := mountOf(entry)
		if previous != "" && m.file && m.path == previous {
			at = i
		} else if m.path == path {
			return webauth.Fail("path", "The service already mounts "+path+".")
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

func (f *composeFile) removeFile(path string) {
	kept := []any{}
	for _, entry := range entriesOf(f.service) {
		if m := mountOf(entry); !m.file || m.path != path {
			kept = append(kept, entry)
		}
	}
	f.setEntries(kept)
}

// writesCompose tells whether new volumes and files go into the Compose file: the service is of a stack without a repository.
func (p *page) writesCompose() bool { return p.stack != nil && !p.ownStack().hasGit() }

// editCompose changes the Compose file now, and saves it after the transaction, because that asks the registry for the images. then runs
// after the save and gives the text for the user.
func (p *page) editCompose(change func(*composeFile) error, then func(ctx context.Context, s *apiwrite.Service) (string, error)) error {
	if !p.writesCompose() {
		return &workload.Refusal{Message: "This stack reads its Compose file from Git at each deploy. Change the volumes in the file in the repository."}
	}
	file, err := parseCompose(p.stack.ComposeRaw, *p.workload.StackService)
	if err != nil {
		return err
	}
	if err := change(file); err != nil {
		return err
	}
	acting := p.ownStack().acting()
	p.after = func(ctx context.Context) (string, error) {
		source := yaml.Dump(file.document, yaml.Options{Inline: 10, Indent: 2, LiteralBlock: true})
		if _, err := nodestack.Edit(ctx, acting.Service, acting.id, source, acting.user); err != nil {
			return "", err
		}
		return then(ctx, acting.Service)
	}
	return nil
}

func saying(text string) func(context.Context, *apiwrite.Service) (string, error) {
	return func(context.Context, *apiwrite.Service) (string, error) { return text, nil }
}

// composeFiles are the files of the service in the Compose file, also of a stack with a repository.
func (p *page) composeFiles() []workload.FileMountRow {
	if p.stack == nil || p.workload.StackService == nil {
		return nil
	}
	file, err := parseCompose(p.stack.ComposeRaw, *p.workload.StackService)
	if err != nil {
		return nil // The page still shows the other files.
	}
	rows := []workload.FileMountRow{}
	for _, entry := range entriesOf(file.service) {
		if m := mountOf(entry); m.file {
			rows = append(rows, workload.FileMountRow{Key: fmt.Sprintf("%x", md5.Sum([]byte("compose:"+m.path))), Path: m.path, Content: m.content, Compose: true})
		}
	}
	return rows
}

// composeFilePath is the path of the file of a row, or empty when the file is not in the Compose file.
func (p *page) composeFilePath(key string) string {
	for _, row := range p.composeFiles() {
		if row.Key == key {
			return row.Path
		}
	}
	return ""
}
