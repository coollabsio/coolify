// Package golden runs the PHP fixture contracts offline. Commands are data:
// the transport has no executor, network client or filesystem writes.
package golden

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

type Case struct {
	Name     string
	Fixture  map[string]any
	Expected Transcript
}

type Call struct {
	Via, Host, Script, Command, Input, Upload string
}

type Request struct {
	Method, URL, Body string
}

type Transcript struct {
	Operation string
	Calls     []Call
	Files     map[string]string
	HTTP      []Request
	Error     *string
}

// Load reads each base case and variant alongside its expected transcript.
// Neither a missing transcript nor an empty directory counts as a passing case.
func Load(dir string) ([]Case, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var cases []Case
	seen := map[string]bool{}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".yaml")
		if !ok {
			continue
		}
		var base map[string]any
		if err := read(root, entry.Name(), &base); err != nil {
			return nil, err
		}
		variants, ok := base["variants"].(map[string]any)
		if !ok && base["variants"] != nil {
			return nil, fmt.Errorf("%s: invalid variants", name)
		}
		delete(base, "variants")
		for _, variant := range append([]string{""}, slices.Sorted(maps.Keys(variants))...) {
			key := name
			var overrides map[string]any
			if variant != "" {
				key += "-" + variant
				overrides, ok = variants[variant].(map[string]any)
				if !ok {
					return nil, fmt.Errorf("%s: invalid override", key)
				}
			}
			if seen[key] || !filepath.IsLocal(key) || filepath.Base(key) != key {
				return nil, fmt.Errorf("invalid or duplicate case %q", key)
			}
			seen[key] = true
			fixture := merge(base, overrides)
			if err := validate(fixture); err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			transcript, err := loadTranscript(root, key, fixture["operation"].(string))
			if err != nil {
				return nil, err
			}
			cases = append(cases, Case{key, fixture, transcript})
		}
	}
	if len(cases) == 0 {
		return nil, errors.New("no golden fixtures found")
	}
	return cases, nil
}

func loadTranscript(root *os.Root, key, operation string) (Transcript, error) {
	var doc struct {
		Operation string
		Calls     []Call
		Files     yaml.Node
		HTTP      []Request
		Error     yaml.Node
	}
	if err := read(root, "expected/"+key+".yaml", &doc); err != nil {
		return Transcript{}, err
	}
	if doc.Operation != operation || doc.Calls == nil || doc.HTTP == nil {
		return Transcript{}, fmt.Errorf("%s: invalid transcript", key)
	}
	files := map[string]string{}
	// Symfony YAML emits an empty PHP array as [] even for a file map.
	if doc.Files.Kind != yaml.SequenceNode || len(doc.Files.Content) != 0 {
		if doc.Files.Kind != yaml.MappingNode || doc.Files.Decode(&files) != nil {
			return Transcript{}, fmt.Errorf("%s: invalid files", key)
		}
	}
	var failure *string
	switch doc.Error.Tag {
	case "!!null":
	case "!!str":
		failure = &doc.Error.Value
	default:
		return Transcript{}, fmt.Errorf("%s: invalid or missing error", key)
	}
	return Transcript{doc.Operation, doc.Calls, files, doc.HTTP, failure}, nil
}

func read(root *os.Root, path string, out any) error {
	data, err := root.ReadFile(path)
	if err != nil {
		return err
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(out); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if d.Decode(new(any)) != io.EOF {
		return fmt.Errorf("%s: unexpected trailing YAML", path)
	}
	return nil
}

// Maps merge by field. Sequences and scalars replace the prior value.
func merge(base, overrides map[string]any) map[string]any {
	result := make(map[string]any, len(base))
	for k, v := range base {
		if override, ok := overrides[k]; ok {
			a, isMap := v.(map[string]any)
			b, overrideMap := override.(map[string]any)
			if isMap && overrideMap {
				result[k] = merge(a, b)
				continue
			}
			v = override
		}
		result[k] = clone(v)
	}
	for k, v := range overrides {
		if _, ok := base[k]; !ok {
			result[k] = clone(v)
		}
	}
	return result
}

func clone(value any) any {
	switch v := value.(type) {
	case map[string]any:
		return merge(v, nil)
	case []any:
		items := make([]any, len(v))
		for i, item := range v {
			items[i] = clone(item)
		}
		return items
	default:
		return v
	}
}

func validate(f map[string]any) error {
	switch f["operation"] {
	case "application.deploy", "database.start":
	default:
		return errors.New("unknown operation")
	}
	now, _ := f["now"].(string)
	if _, err := time.Parse(time.RFC3339, now); err != nil {
		return err
	}
	for _, key := range []string{"server_replies", "http_replies"} {
		if f[key] == nil {
			continue
		}
		replies, ok := f[key].([]any)
		if !ok {
			return fmt.Errorf("%s must be a sequence", key)
		}
		for i, v := range replies {
			fields, _ := v.(map[string]any)
			match, ok := fields["match"].(string)
			if !ok || match == "" {
				return fmt.Errorf("invalid %s[%d].match", key, i)
			}
		}
	}
	return nil
}

// Compare checks ordered calls and HTTP requests, final file bytes and the
// exact failure. Diagnostics identify the first mismatch without logging data.
func Compare(want, got Transcript) error {
	if want.Operation != got.Operation {
		return errors.New("operation differs")
	}
	if err := compareList("calls", want.Calls, got.Calls); err != nil {
		return err
	}
	if len(want.Files) != len(got.Files) {
		return fmt.Errorf("files: expected %d, got %d", len(want.Files), len(got.Files))
	}
	for _, key := range slices.Sorted(maps.Keys(want.Files)) {
		if gotFile, ok := got.Files[key]; !ok || gotFile != want.Files[key] {
			return fmt.Errorf("file %q differs", key)
		}
	}
	if err := compareList("http", want.HTTP, got.HTTP); err != nil {
		return err
	}
	if (want.Error == nil) != (got.Error == nil) || want.Error != nil && *want.Error != *got.Error {
		return errors.New("failure differs")
	}
	return nil
}

func compareList[T comparable](label string, want, got []T) error {
	for i := range min(len(want), len(got)) {
		if want[i] != got[i] {
			return fmt.Errorf("%s[%d] differs", label, i)
		}
	}
	if len(want) != len(got) {
		return fmt.Errorf("%s: expected %d, got %d", label, len(want), len(got))
	}
	return nil
}
