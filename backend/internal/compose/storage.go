// Package compose plans storage for a fresh Compose deployment in memory.
// It never reads host paths, executes a Compose file, or writes storage records.
package compose

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

type Options struct {
	UUID                   string
	Application            bool
	ConnectToDockerNetwork bool
	Preview                int
	Values                 map[string]string // Stored resource variables for this deployment.
}

type Plan struct {
	Declarations map[string]any
	Services     map[string]Storage
}

type Storage struct {
	Mounts  []any
	Files   []File
	Volumes map[string]string // Persistent Docker volume name to container path.
}

type File struct {
	FSPath    string  `yaml:"fs_path"`
	MountPath string  `yaml:"mount_path"`
	Directory bool    `yaml:"is_directory"`
	Content   *string `yaml:"content"`
}

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// PlanStorage returns no partial plan on error. Stored overrides, existing
// storage migrations and Compose includes still require the PHP parser.
func PlanStorage(input []byte, o Options) (Plan, error) {
	if !identifier.MatchString(o.UUID) || o.Preview < 0 || o.Preview != 0 && !o.Application {
		return Plan{}, errors.New("invalid Compose resource")
	}
	var doc struct {
		Include  any
		Networks map[string]map[string]any
		Services map[string]struct{ Volumes []yaml.Node }
		Volumes  map[string]map[string]any
	}
	var node yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(input))
	if decoder.Decode(&node) != nil || decoder.Decode(new(yaml.Node)) != io.EOF ||
		node.Decode(&doc) != nil || len(doc.Services) == 0 || doc.Include != nil {
		return Plan{}, errors.New("invalid or unsupported Compose document")
	}
	lines := bytes.Split(input, []byte("\n"))
	lastLine := len(lines) - (node.Content[0].Line - 1)
	result := Plan{Services: map[string]Storage{}, Declarations: map[string]any{}}
	for key, decl := range doc.Volumes {
		if !identifier.MatchString(key) {
			return Plan{}, errors.New("invalid volume name")
		}
		if decl != nil {
			result.Declarations[key] = decl
		} else if o.Application {
			result.Declarations[key] = map[string]any{}
		}
	}
	suffix := ""
	if o.Preview > 0 {
		suffix = "-pr-" + strconv.Itoa(o.Preview)
	}
	// Shared Docker networks need distinct service names on previews.
	rename := o.ConnectToDockerNetwork
	for _, network := range doc.Networks {
		if network["external"] == true || network["name"] != nil {
			rename = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(doc.Services)) {
		if !identifier.MatchString(name) {
			return Plan{}, invalidServiceName(name)
		}
		storage := Storage{Volumes: map[string]string{}}
		for _, volume := range doc.Services[name].Volumes {
			var raw any
			if volume.Decode(&raw) != nil {
				return Plan{}, errors.New("invalid Compose volume")
			}
			applyContentChomping(volume, raw, lines, lastLine)
			m, err := parseMount(raw, o.Values)
			if err != nil {
				return Plan{}, err
			}
			switch m.kind {
			case "bind":
				if err = storage.bind(&m, o, suffix); err != nil {
					return Plan{}, err
				}
			case "volume":
				if err = storage.volume(&m, doc.Volumes[m.source], result.Declarations, o.UUID, suffix); err != nil {
					return Plan{}, err
				}
			default:
				return Plan{}, errors.New("unsupported volume type")
			}
			storage.Mounts = append(storage.Mounts, m.render())
		}
		if rename {
			name += suffix
		}
		result.Services[name] = storage
	}
	return result, nil
}

// Symfony YAML counts document lines after removing leading comments, but
// counts scalar positions before removing them. Preserve its final newline
// behavior for a literal at the end of a nested volume mapping.
func applyContentChomping(volume yaml.Node, raw any, lines [][]byte, lastLine int) {
	if volume.Kind != yaml.MappingNode {
		return
	}
	n := len(volume.Content)
	if n < 2 || volume.Content[n-2].Value != "content" {
		return
	}
	value := volume.Content[n-1]
	if value.Style != yaml.LiteralStyle || !strings.HasSuffix(value.Value, "\n") {
		return
	}
	end := value.Line + strings.Count(value.Value, "\n")
	if end >= lastLine && end < len(lines) && len(bytes.TrimSpace(lines[end])) > 0 {
		if m, ok := raw.(map[string]any); ok {
			m["content"] = strings.TrimSuffix(value.Value, "\n")
		}
	}
}

func invalidServiceName(name string) error {
	// Keep the order and reasons from validateShellSafePath.
	for _, forbidden := range []struct{ text, reason string }{
		{"`", "backtick (command substitution)"}, {"$(", "command substitution"},
		{"${", "variable substitution with potential command injection"}, {"|", "pipe operator"},
		{"&", "background/AND operator"}, {";", "command separator"}, {"\n", "newline (command separator)"},
		{"\r", "carriage return"}, {"\t", "tab (token separator)"}, {">", "output redirection"}, {"<", "input redirection"},
	} {
		if strings.Contains(name, forbidden.text) {
			return fmt.Errorf("Invalid Docker Compose service name: Invalid service name: contains forbidden character '%s' (%s). Shell metacharacters are not allowed for security reasons. Service names must not contain shell metacharacters.", forbidden.text, forbidden.reason)
		}
	}
	return errors.New("invalid Compose service name")
}

func (s *Storage) bind(m *mount, o Options, suffix string) error {
	special := m.source == "/var/run/docker.sock" || m.source == "/tmp" || m.source == "/tmp/"
	if !special && m.source != "/" {
		m.source = strings.TrimSuffix(m.source, "/")
	}
	if !special && !strings.HasPrefix(m.source, "/") && !strings.HasPrefix(m.source, "$") {
		if slices.Contains(strings.Split(m.source, "/"), "..") {
			return errors.New("relative bind escapes resource directory")
		}
		dir := "services"
		if o.Application {
			dir = "applications"
		}
		m.source = path.Join("/data/coolify", dir, o.UUID, strings.TrimPrefix(m.source, "~/"))
	}
	content, hasContent := m.long["content"].(string)
	if !hasContent && m.long["content"] != nil {
		return errors.New("inline bind content must be text")
	}
	directory := !hasContent
	if m.long != nil {
		for _, key := range []string{"is_directory", "isDirectory"} {
			if flag, ok := m.long[key].(bool); ok {
				directory = flag
				break
			}
		}
		bind, _ := m.long["bind"].(map[string]any)
		if bind == nil {
			bind = map[string]any{}
		}
		if bind["create_host_path"] == nil {
			bind["create_host_path"] = true
		}
		maps.DeleteFunc(m.long, func(key string, _ any) bool {
			return key != "type" && key != "read_only" && key != "consistency" && !strings.HasPrefix(key, "x-")
		})
		m.long["bind"] = bind
		if !special && bind["create_host_path"] == false && !hasContent {
			m.source += suffix
			return nil
		}
	}
	if !special {
		file := File{FSPath: m.source, MountPath: m.target, Directory: directory}
		if hasContent {
			file.Content = &content
		}
		s.Files = append(s.Files, file)
		m.source += suffix
	}
	return nil
}

var namedVariable = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)(?::-([^{}]*))?\}$`)
var separators = regexp.MustCompile(`[-_]+`)

func (s *Storage) volume(m *mount, decl map[string]any, out map[string]any, uuid, suffix string) error {
	delete(m.long, "is_directory")
	delete(m.long, "isDirectory")
	delete(m.long, "content")
	source := m.source
	if parts := namedVariable.FindStringSubmatch(source); parts != nil {
		source = parts[1]
		if parts[2] != "" {
			source = parts[2]
		}
	}
	source = strings.ReplaceAll(source, "/", "")
	if !identifier.MatchString(source) {
		return errors.New("invalid named volume")
	}
	driver, _ := decl["driver_opts"].(map[string]any)
	network := driver["type"] == "nfs" || driver["type"] == "cifs"
	external := decl["external"] == true
	if network || external {
		if suffix == "" {
			if external {
				name := m.source
				if custom, ok := decl["name"].(string); ok {
					name = custom
				}
				if !identifier.MatchString(name) {
					return errors.New("invalid external volume name")
				}
				s.Volumes[name] = m.target
			}
			return nil
		}
		// Preview deployments may never reuse an external or network volume.
		delete(out, m.source)
		decl = nil
	}
	slug := separators.ReplaceAllString(strings.ReplaceAll(strings.ToLower(source), ".", ""), "-")
	name := uuid + "_" + strings.Trim(slug, "-") + suffix
	renamed := map[string]any{}
	maps.Copy(renamed, decl)
	delete(renamed, "external")
	if suffix != "" && driver["device"] != nil && driver["type"] != "tmpfs" {
		delete(renamed, "driver_opts")
	}
	renamed["name"] = name
	out[name] = renamed
	s.Volumes[name] = m.target
	m.source = name
	return nil
}

type mount struct {
	source, target, kind, mode string
	long                       map[string]any
}

func (m mount) render() any {
	if m.long != nil {
		m.long["source"] = m.source
		m.long["target"] = m.target
		return m.long
	}
	return m.source + ":" + m.target + m.mode
}

var modePattern = regexp.MustCompile(`^[a-zA-Z]+(,[a-zA-Z]+)*$`)
var expression = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)(:?-([\s\S]*))?$`)

func parseMount(raw any, values map[string]string) (mount, error) {
	var m mount
	prefix := "Invalid Docker volume definition"
	switch v := raw.(type) {
	case string:
		v = strings.TrimSpace(v)
		// Colons inside an interpolation are not mount separators.
		parts := []string{}
		start, depth := 0, 0
		for i, c := range v {
			switch {
			case c == '{' && i > 0 && v[i-1] == '$':
				depth++
			case c == '}' && depth > 0:
				depth--
			case c == ':' && depth == 0:
				parts = append(parts, v[start:i])
				start = i + 1
			}
		}
		parts = append(parts, v[start:])
		if depth != 0 || len(parts) > 3 || slices.Contains(parts, "") {
			return m, errors.New(prefix + ".")
		}
		m.source, m.target = parts[0], parts[0]
		if len(parts) > 1 {
			m.target = parts[1]
		}
		if len(parts) == 3 {
			if !modePattern.MatchString(parts[2]) {
				return m, errors.New("Invalid Docker volume mode.")
			}
			m.mode = ":" + parts[2]
		}
		m.kind = "volume"
		if strings.HasPrefix(m.source, "/") || strings.HasPrefix(m.source, "./") ||
			strings.HasPrefix(m.source, "..") || strings.HasPrefix(m.source, "~") ||
			strings.HasPrefix(m.source, "$") && strings.Contains(m.source, "/") {
			m.kind = "bind"
		}
	case map[string]any:
		prefix += " (array syntax)"
		m.long = v
		m.source, _ = v["source"].(string)
		m.target, _ = v["target"].(string)
		m.kind, _ = v["type"].(string)
	default:
		return m, errors.New(prefix + ".")
	}
	if strings.TrimSpace(m.source) == "" || strings.Contains(m.source, "$(") {
		return m, errors.New("invalid volume source")
	}
	for _, c := range m.source {
		if c < 32 || c == 127 || strings.ContainsRune("`;&|<>", c) {
			return m, fmt.Errorf("Invalid Docker volume definition: volume source contains the forbidden character %q.", c)
		}
	}
	resolved, missing, err := resolveTarget(m.target, values, 0)
	if err != nil {
		return m, err
	}
	if missing != "" {
		return m, fmt.Errorf("%s: the container path %s uses the variable %s, which has no value. Set %s in the environment variables of the resource, or add a default, for example ${%s:-/data}.", prefix, m.target, missing, missing, missing)
	}
	if !path.IsAbs(resolved) || strings.ContainsAny(resolved, "\x00\n\r\t`$;&|<>") {
		return m, errors.New("invalid volume target")
	}
	m.target = resolved
	return m, nil
}

// Only the container path is resolved. Docker Compose receives the source as written.
func resolveTarget(text string, values map[string]string, level int) (string, string, error) {
	if level > 32 {
		return "", "", errors.New("too many nested volume variables")
	}
	var result strings.Builder
	for {
		literal, tail, ok := strings.Cut(text, "${")
		result.WriteString(literal)
		if !ok {
			return result.String(), "", nil
		}
		depth, end := 1, 0
		for end < len(tail) && depth > 0 {
			if strings.HasPrefix(tail[end:], "${") {
				depth++
				end++
			} else if tail[end] == '}' {
				depth--
			}
			end++
		}
		if depth != 0 {
			return "", "", errors.New("malformed volume variable")
		}
		parts := expression.FindStringSubmatch(tail[:end-1])
		if parts == nil {
			return "", "", errors.New("unsupported volume variable")
		}
		name := parts[1]
		value := values[name]
		if value == "" {
			if parts[2] == "" {
				return "", name, nil
			}
			fallback, missing, err := resolveTarget(parts[3], values, level+1)
			if err != nil {
				return "", "", err
			}
			if missing != "" {
				return "", name, nil
			}
			value = fallback
		}
		result.WriteString(value)
		text = tail[end:]
	}
}
