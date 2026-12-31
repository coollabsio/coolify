package nodestack

import (
	"encoding/base64"
	"fmt"
	"path"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose/php"
	"app/internal/workload"
)

const (
	maxFiles       = 64
	maxFileSize    = 1 << 20
	maxFilesSize   = 4 << 20
	maxSocketPaths = 4
	maxVolumes     = 32
)

// forbiddenPaths are the directories where Sentinel mounts no file, socket or tmpfs.
var forbiddenPaths = []string{"/proc", "/sys", "/dev", "/run/secrets"}

// Volume is a volume of a service. Key identifies the data: services with the same key share it.
type Volume struct {
	Key, Name, Path string
	ReadOnly        bool
}

// Mounted is a file with its content in the Compose file.
type Mounted struct{ Path, Content string }

func (m Mounted) setting() *apiwrite.Map {
	return apiwrite.M("path", m.Path, "content_base64", base64.StdEncoding.EncodeToString([]byte(m.Content)), "mode", "0644", "directory", false)
}

type socket struct {
	path     string
	readOnly bool
}

type storage struct {
	volumes []Volume
	files   []Mounted
	sockets []socket
	notes   []string

	own, shared []Volume // The volumes, after all services are known.
}

func (s *storage) socketPaths() []string {
	var paths []string
	for _, socket := range s.sockets {
		if !slices.Contains(paths, socket.path) {
			paths = append(paths, socket.path)
		}
	}
	return paths
}

// uses tells whether a volume or a file is mounted at the path.
func (s *storage) uses(path string) bool {
	return slices.ContainsFunc(s.volumes, func(v Volume) bool { return v.Path == path }) ||
		slices.ContainsFunc(s.files, func(m Mounted) bool { return m.Path == path })
}

func validMountPath(text string) bool {
	return len(text) <= 4096 && strings.HasPrefix(text, "/") && text != "/" && path.Clean(text) == text && !under(text, forbiddenPaths) &&
		!strings.ContainsFunc(text, func(r rune) bool { return r == ',' || r == ':' || r < ' ' || r == 0x7f })
}

// volumeName makes a name from the parts of a path.
func volumeName(source, fallback string) string {
	if name := strings.Trim(php.Slug(strings.ReplaceAll(source, "/", "-")), "-"); name != "" {
		return name
	}
	return fallback
}

// ownStorage has the mounts of the service itself.
func (d definition) ownStorage() (*storage, error) {
	mounts, err := d.mounts()
	if err != nil {
		return nil, fmt.Errorf("has a wrong volume: %w", err)
	}
	s := &storage{}
	for _, mount := range mounts {
		target, ok := workload.NormalizeMountPath(mount.target)
		if !ok {
			return nil, fmt.Errorf("mounts the path %s, which cannot be a mount target", mount.target)
		}
		volume := Volume{Path: target, ReadOnly: mount.readOnly}
		switch mount.kind {
		case namedMount, relativeMount:
			source := mount.source
			if mount.kind == relativeMount {
				for strings.HasPrefix(source, "./") {
					source = source[2:]
				}
				source = strings.Trim(source, "/")
			}
			if mount.source == "" {
				volume.Key, volume.Name = "anonymous:"+d.name+":"+target, d.name+"-"+php.Slug(path.Base(target))
			} else {
				volume.Key, volume.Name = mount.kind+":"+source, volumeName(strings.TrimLeft(source, "./"), d.name+"-data")
			}
			s.volumes = append(s.volumes, volume)
		case contentMount:
			if len(mount.content) > maxFileSize {
				return nil, fmt.Errorf("has the file %s, which is larger than 1 MiB", target)
			}
			s.files = append(s.files, Mounted{target, mount.content})
		case tmpfsMount:
			s.notes = append(s.notes, "The tmpfs mount at "+target+" is not supported on Nodes yet and is ignored.")
		case socketMount:
			s.sockets = append(s.sockets, socket{target, mount.readOnly})
		case hostMount:
			if note := ignoredHostPath(mount.source); note != "" {
				s.notes = append(s.notes, note)
				continue
			}
			if refusal := hostPathRefusal(mount.source, mounts); refusal != "" {
				return nil, fmt.Errorf("%s", refusal)
			}
			clean, _ := cleanPath(mount.source)
			volume.Key, volume.Name = "host:/"+clean, "host-"+volumeName(clean, d.name+"-data")
			s.volumes = append(s.volumes, volume)
			s.notes = append(s.notes, "The host path "+mount.source+" is a stack volume on Nodes, not a directory of the server. Copy its data into the volume when you move from v4.")
		}
	}
	return s, nil
}

// storage has the mounts of each service that runs. "volumes_from" adds the mounts of the other service at the same paths. A volume of
// two or more services belongs to the stack.
func (f *File) storage(sharedKeys map[string]bool) (map[string]*storage, error) {
	resolved := map[string]*storage{}
	var load func(d definition, from []string) (*storage, error)
	load = func(d definition, from []string) (*storage, error) {
		if s := resolved[d.name]; s != nil {
			return s, nil
		}
		if slices.Contains(from, d.name) {
			return nil, refuse("The services %s mount the volumes of each other in a cycle (volumes_from).", strings.Join(append(from, d.name), " -> "))
		}
		s, err := d.ownStorage()
		if err != nil {
			return nil, refuse("The service %s %s.", d.name, strings.TrimSuffix(err.Error(), "."))
		}
		for _, entry := range d.volumesFrom() {
			other, ok := f.service(entry.service)
			if !ok {
				return nil, refuse("The service %s mounts the volumes of %s (volumes_from), which is not a service of this stack.", d.name, entry.service)
			}
			source, err := load(other, append(slices.Clone(from), d.name))
			if err != nil {
				return nil, err
			}
			for _, volume := range source.volumes {
				if !slices.ContainsFunc(s.volumes, func(v Volume) bool { return v.Path == volume.Path }) {
					volume.ReadOnly = volume.ReadOnly || entry.readOnly
					s.volumes = append(s.volumes, volume)
				}
			}
			for _, file := range source.files {
				if !slices.ContainsFunc(s.files, func(m Mounted) bool { return m.Path == file.Path }) {
					s.files = append(s.files, file)
				}
			}
			for _, socket := range source.sockets {
				if !slices.Contains(s.socketPaths(), socket.path) {
					s.sockets = append(s.sockets, socket)
				}
			}
		}
		resolved[d.name] = s
		return s, nil
	}

	users := map[string]map[string]bool{}
	running := f.running()
	for _, service := range running {
		s, err := load(service, nil)
		if err != nil {
			return nil, err
		}
		for _, volume := range s.volumes {
			if users[volume.Key] == nil {
				users[volume.Key] = map[string]bool{}
			}
			users[volume.Key][service.name] = true
		}
	}
	for _, service := range running {
		s := resolved[service.name]
		if len(s.volumes) > maxVolumes {
			return nil, refuse("The service %s mounts more than %d volumes.", service.name, maxVolumes)
		}
		paths := map[string]bool{}
		for _, volume := range s.volumes {
			if len(users[volume.Key]) > 1 || sharedKeys[volume.Key] {
				if !paths[volume.Path] { // The first mount at a path wins.
					s.shared = append(s.shared, volume)
				}
				paths[volume.Path] = true
				continue
			}
			s.own = append(s.own, volume)
			if volume.ReadOnly {
				s.notes = append(s.notes, "The volume at "+volume.Path+" is mounted read-write: only a volume that services share can be read-only on Nodes.")
			}
		}
		if err := s.checkSockets(service.name); err != nil {
			return nil, err
		}
		unique := []string{}
		for _, note := range s.notes {
			if !slices.Contains(unique, note) {
				unique = append(unique, note)
			}
		}
		s.notes = unique
	}
	return resolved, nil
}

func (s *storage) checkSockets(service string) error {
	paths := s.socketPaths()
	if len(paths) > maxSocketPaths {
		return refuse("The service %s mounts the Docker socket more than %d times.", service, maxSocketPaths)
	}
	for _, path := range paths {
		if under(path, forbiddenPaths) || strings.Contains(path, ":") {
			return refuse("The service %s mounts the Docker socket at %s, which cannot be a mount target on Nodes.", service, path)
		}
		if s.uses(path) {
			return refuse("The service %s mounts the Docker socket and another volume or file at %s.", service, path)
		}
	}
	for _, socket := range s.sockets {
		if socket.readOnly {
			s.notes = append(s.notes, "The Docker socket at "+socket.path+" is mounted read-write: Nodes mount the socket only read-write.")
		}
	}
	return nil
}
