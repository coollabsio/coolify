package compose

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Compare only the storage portion of the checked-in ServiceParserReferenceTest
// snapshots. Each phase has the same inputs as its PHP counterpart.
type snapshot struct {
	Error   string
	Compose struct {
		Services map[string]struct{ Volumes []any }
		Volumes  map[string]any
	}
	Applications, Databases map[string]Records
	Records                 `yaml:",inline"`
}

type Records struct {
	Files   []File
	Volumes []string
}

func read(t *testing.T, name string) []byte {
	t.Helper()
	return file(t, filepath.Join("../../../tests/Fixtures/parser", name+".yaml"))
}

func file(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestStorageReference(t *testing.T) {
	for _, fixture := range []string{"reference", "reference-with-application-settings", "reference-with-exact-caddy-labels", "reference-with-exact-traefik-labels", "reference-with-migrated-services", "application", "application-with-settings", "application-with-exact-caddy-labels", "application-with-exact-traefik-labels"} {
		t.Run(fixture, func(t *testing.T) {
			var snapshots map[string]snapshot
			if err := yaml.Unmarshal(read(t, "expected/"+fixture), &snapshots); err != nil {
				t.Fatal(err)
			}
			options := Options{UUID: "referenceservice00000001"}
			input := "service-reference"
			if strings.HasPrefix(fixture, "application") {
				options = Options{Application: true, ConnectToDockerNetwork: fixture == "application-with-settings", UUID: "referenceapplication0001", Values: map[string]string{"MAP_EMPTY_FROM_DATABASE": "production-value"}}
				input = "application-reference"
			}
			source := read(t, input)
			compareStorage(t, source, options, snapshots)
		})
	}
}

// scripts/compare-laravel-go-compose creates all expected files in a private copy.
func TestTemplateStorage(t *testing.T) {
	root := os.Getenv("COOLIFY_COMPOSE_REFERENCE")
	if root == "" {
		t.Skip("requires scripts/compare-laravel-go-compose")
	}
	paths, err := filepath.Glob(filepath.Join(root, "templates/compose/*.y*ml"))
	if err != nil || len(paths) == 0 {
		t.Fatal("no Compose templates")
	}
	for _, source := range paths {
		name := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
		t.Run(name, func(t *testing.T) {
			expected := file(t, filepath.Join(root, "tests/Fixtures/parser/expected/templates", name+".yaml"))
			var snapshots map[string]snapshot
			if err := yaml.Unmarshal(expected, &snapshots); err != nil {
				t.Fatal(err)
			}
			compareStorage(t, file(t, source), Options{UUID: "referenceservice00000001"}, snapshots)
		})
	}
}

func compareStorage(t *testing.T, source []byte, options Options, snapshots map[string]snapshot) {
	t.Helper()
	stages := []string{"1_deploy", "2_custom_domains", "3_domain_on_applications_without_one"}
	if options.Application {
		stages = []string{"1_deploy", "2_custom_domains", "3_preview", "4_preview_without_generated_domains"}
	}
	if !slices.Equal(stages, slices.Sorted(maps.Keys(snapshots))) {
		t.Fatal("unexpected deployment stages")
	}
	// Application preview rows persist alongside production and earlier previews.
	persistent := map[string]string{}
	for _, step := range stages {
		switch step {
		case "3_preview":
			options.Preview = 7
		case "4_preview_without_generated_domains":
			options.Preview = 8
		}
		if options.Preview > 0 {
			options.Values["MAP_EMPTY_FROM_DATABASE"] = "preview-value"
		}
		expected := snapshots[step]
		got, err := PlanStorage(source, options)
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if !maps.EqualFunc(got.Declarations, expected.Compose.Volumes, reflect.DeepEqual) {
			t.Errorf("%s volume declarations differ", step)
		}
		if len(got.Services) != len(expected.Compose.Services) {
			t.Fatalf("%s: service count differs", step)
		}
		var files []File
		for service, storage := range got.Services {
			want, ok := expected.Compose.Services[service]
			if !ok || !reflect.DeepEqual(storage.Mounts, want.Volumes) {
				t.Errorf("%s/%s: mounts differ", step, service)
			}
			if options.Application {
				files = append(files, storage.Files...)
				maps.Copy(persistent, storage.Volumes)
			} else {
				want, ok := expected.Applications[service]
				if !ok {
					want = expected.Databases[service]
				}
				compareRecords(t, step+"/"+service, storage.Files, storage.Volumes, want)
			}
		}
		if options.Application {
			compareRecords(t, step, files, persistent, expected.Records)
		}
	}
}

func compareRecords(t *testing.T, step string, files []File, volumes map[string]string, want Records) {
	t.Helper()
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.MountPath, b.MountPath) })
	var rows []string
	for _, name := range slices.Sorted(maps.Keys(volumes)) {
		rows = append(rows, name+":"+volumes[name])
	}
	if !reflect.DeepEqual(files, want.Files) || !slices.Equal(rows, want.Volumes) {
		t.Errorf("%s: file or volume storage records differ", step)
	}
}

func TestInvalidStorage(t *testing.T) {
	for source, fixture := range map[string]string{"service-unsafe": "unsafe-volume-path", "service-unsafe-name": "unsafe-service-name", "service-volume-target-without-value": "volume-target-without-value", "service-invalid-yaml": "invalid-yaml"} {
		t.Run(source, func(t *testing.T) {
			var snapshots map[string]snapshot
			if err := yaml.Unmarshal(read(t, "expected/"+fixture), &snapshots); err != nil {
				t.Fatal(err)
			}
			expected := snapshots["1_deploy"]
			got, err := PlanStorage(read(t, source), Options{UUID: "referenceservice00000001"})
			if err == nil || len(got.Services) != 0 || len(got.Declarations) != 0 {
				t.Fatal("invalid compose must not produce a storage plan")
			}
			// The PHP wrapper returns an empty result for invalid YAML.
			if expected.Error != "" && "Exception: "+err.Error() != expected.Error {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestUnsupportedStorageReturnsNoPlan(t *testing.T) {
	for name, input := range map[string]string{
		"multiple documents":             "services: {api: {volumes: ['data:/app']}}\n---\nservices: {web: {}}",
		"include":                        "include: other.yaml\nservices: {api: {}}",
		"relative path outside resource": "services: {api: {volumes: ['data:/app', '../file:/etc/file']}}",
		"non-text inline file":           "services: {api: {volumes: [{type: bind, source: ./cfg, target: /etc/cfg, content: [a]}]}}",
	} {
		t.Run(name, func(t *testing.T) {
			got, err := PlanStorage([]byte(input), Options{UUID: "app"})
			if err == nil || !reflect.DeepEqual(got, Plan{}) {
				t.Fatal("expected an error and an empty plan")
			}
		})
	}
}
