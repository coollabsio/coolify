// Command compose-parse loads one Compose file with compose-go and prints the
// normalized project as JSON (decision 0043, roadmap L24).
//
// Input on stdin:  {"compose": "<file>", "environment": {"KEY": "value"}}
// Output on stdout: {"project": {...}, "warnings": [...], "parse_us": 123}
// or {"errors": ["..."], "parse_us": 123}. The exit code is 0 in both cases;
// it is 2 only when the input is not valid JSON.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/sirupsen/logrus"
	"go.yaml.in/yaml/v4"
)

type input struct {
	Compose     string            `json:"compose"`
	Environment map[string]string `json:"environment"`
}

type output struct {
	Project  json.RawMessage `json:"project,omitempty"`
	Errors   []string        `json:"errors,omitempty"`
	Warnings []string        `json:"warnings,omitempty"`
	ParseUS  int64           `json:"parse_us"`
}

// Coolify keys that the Compose schema does not allow. They become x- keys
// for the load and get their names back in the output.
var serviceKeys = map[string]string{"exclude_from_hc": "x-coolify-exclude-from-hc"}

var volumeKeys = map[string]string{
	"content":      "x-coolify-content",
	"isDirectory":  "x-coolify-is-directory",
	"is_directory": "x-coolify-is-directory",
	// File mode of a Coolify file mount; not a Compose key, and not used by Nodes.
	"mode": "x-coolify-mode",
}

// warnings collects the logrus messages of compose-go, for example
// "The X variable is not set. Defaulting to a blank string."
type warnings struct{ lines []string }

func (w *warnings) Levels() []logrus.Level { return logrus.AllLevels }

func (w *warnings) Fire(entry *logrus.Entry) error {
	w.lines = append(w.lines, entry.Message)
	return nil
}

func main() {
	raw, err := io.ReadAll(os.Stdin)
	var in input
	if err == nil {
		err = json.Unmarshal(raw, &in)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "compose-parse: input is not valid JSON:", err)
		os.Exit(2)
	}
	_ = json.NewEncoder(os.Stdout).Encode(parse(in))
}

func parse(in input) output {
	collected := &warnings{}
	logrus.SetOutput(io.Discard)
	logrus.StandardLogger().ReplaceHooks(logrus.LevelHooks{})
	logrus.AddHook(collected)

	start := time.Now()
	content, err := renameKeys([]byte(in.Compose), serviceKeys, volumeKeys)
	var project *types.Project
	if err == nil {
		project, err = load(content, in.Environment)
	}
	var encoded []byte
	if err == nil {
		// MarshalJSON drops the x- keys of services and volumes; MarshalYAML keeps them.
		encoded, err = project.MarshalYAML()
	}
	if err == nil {
		encoded, err = restoreKeys(encoded)
	}
	elapsed := time.Since(start).Microseconds()
	if err != nil {
		return output{Errors: []string{err.Error()}, Warnings: collected.lines, ParseUS: elapsed}
	}

	return output{Project: encoded, Warnings: collected.lines, ParseUS: elapsed}
}

// load loads the Compose file in two steps, so that a named volume that the
// file does not declare in the top-level volumes gets declared, as the v4
// parser of Coolify does. Compose itself refuses such a file.
func load(content []byte, environment map[string]string) (*types.Project, error) {
	details := types.ConfigDetails{
		WorkingDir:  "/stack",
		ConfigFiles: []types.ConfigFile{{Filename: "docker-compose.yaml", Content: content}},
		Environment: types.Mapping(environment),
	}
	options := loader.ToOptions(&details, []func(*loader.Options){func(o *loader.Options) {
		o.SetProjectName("stack", true)
		// A relative bind (./data) stays relative: the mapper makes it a named stack volume.
		o.ResolvePaths = false
		// A Coolify stack has no include and no extends.file across files.
		o.SkipInclude = true
	}})
	model, err := loader.LoadModelWithContext(context.Background(), details, func(o *loader.Options) { *o = *options })
	if err != nil {
		return nil, err
	}
	declared, _ := model["volumes"].(map[string]any)
	if declared == nil {
		declared = map[string]any{}
	}
	services, _ := model["services"].(map[string]any)
	for _, service := range services {
		service, _ := service.(map[string]any)
		volumes, _ := service["volumes"].([]any)
		for _, volume := range volumes {
			volume, _ := volume.(map[string]any)
			source, _ := volume["source"].(string)
			if volume["type"] == "volume" && source != "" && declared[source] == nil {
				declared[source] = map[string]any{}
			}
		}
	}
	if len(declared) > 0 {
		model["volumes"] = declared
	}

	return loader.ModelToProject(model, options, details)
}

// renameKeys renames the Coolify keys of each service and of each long volume
// of a service in the YAML tree, so that anchors and tags stay as written.
func renameKeys(content []byte, services, volumes map[string]string) ([]byte, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(content, &document); err != nil {
		// compose-go gives its own error for invalid YAML.
		return content, nil
	}
	if len(document.Content) == 0 {
		return content, nil
	}
	changed := false
	rename := func(mapping *yaml.Node, names map[string]string) {
		if mapping.Kind != yaml.MappingNode {
			return
		}
		for i := 0; i < len(mapping.Content); i += 2 {
			if name, ok := names[mapping.Content[i].Value]; ok {
				mapping.Content[i].Value = name
				changed = true
				// Coolify writes file content as it is: compose-go must not interpolate it.
				if name == "x-coolify-content" && mapping.Content[i+1].Kind == yaml.ScalarNode {
					mapping.Content[i+1].Value = strings.ReplaceAll(mapping.Content[i+1].Value, "$", "$$")
				}
			}
		}
	}
	servicesNode := value(document.Content[0], "services")
	if servicesNode == nil || servicesNode.Kind != yaml.MappingNode {
		return content, nil
	}
	for i := 1; i < len(servicesNode.Content); i += 2 {
		service := servicesNode.Content[i]
		rename(service, services)
		if list := value(service, "volumes"); list != nil && list.Kind == yaml.SequenceNode {
			for _, volume := range list.Content {
				rename(volume, volumes)
			}
		}
	}
	if !changed {
		return content, nil
	}
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	if err := encoder.Encode(&document); err != nil {
		return nil, err
	}

	return buffer.Bytes(), encoder.Close()
}

func value(mapping *yaml.Node, key string) *yaml.Node {
	if mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}

	return nil
}

// restoreKeys converts the YAML project to JSON and gives the Coolify keys their names back.
func restoreKeys(encoded []byte) ([]byte, error) {
	var project map[string]any
	if err := yaml.Unmarshal(encoded, &project); err != nil {
		return nil, err
	}
	services, _ := project["services"].(map[string]any)
	for _, service := range services {
		service, _ := service.(map[string]any)
		restore(service)
		volumes, _ := service["volumes"].([]any)
		for _, volume := range volumes {
			volume, _ := volume.(map[string]any)
			restore(volume)
		}
	}

	return json.Marshal(project)
}

func restore(m map[string]any) {
	for key, v := range m {
		if strings.HasPrefix(key, "x-coolify-") {
			delete(m, key)
			m[strings.ReplaceAll(strings.TrimPrefix(key, "x-coolify-"), "-", "_")] = v
		}
	}
}
