package deploy

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/compose/php"
	"app/internal/compose/yaml"
	"app/internal/dockerconf"
	"go.laravel.com/crypt"
)

// testdata/compose.json has what the PHP functions gave for each list of arguments.
func TestComposeFunctionsMatchPHP(t *testing.T) {
	raw, err := os.ReadFile("testdata/compose.json")
	if err != nil {
		t.Fatal(err)
	}
	var kinds map[string][]struct {
		Args []json.RawMessage
		Want json.RawMessage
	}
	if err := json.Unmarshal(raw, &kinds); err != nil {
		t.Fatal(err)
	}
	orNull := func(text string, ok bool) any {
		if ok {
			return text
		}
		return nil
	}
	value := func(raw json.RawMessage) any { return php.DecodeJSON(string(raw)) }
	functions := map[string]func(raw []json.RawMessage, args []string) any{
		"flags": func(_ []json.RawMessage, args []string) any {
			return application.InjectComposeFlags(args[0], args[1], args[2])
		},
		"args":        func(_ []json.RawMessage, args []string) any { return application.InjectBuildArgs(args[0], args[1]) },
		"readsOnly":   func(_ []json.RawMessage, args []string) any { return readsOnlyInjectedFiles(args[0]) },
		"projectPath": func(_ []json.RawMessage, args []string) any { return projectPath(args[0], args[1]) },
		"dockerfile":  func(raw []json.RawMessage, _ []string) any { return orNull(composeDockerfile(value(raw[0]))) },
		"outside": func(raw []json.RawMessage, args []string) any {
			return orNull(contextOutsideRepository(value(raw[0]), args[1]))
		},
		"skipped": func(raw []json.RawMessage, _ []string) any {
			return skippedArgsMessage("web", value(raw[0]), []string{"COOLIFY_URL", "A", "1BAD", "B"})
		},
		"skippedMany": func(_ []json.RawMessage, args []string) any { return skippedArgsMessage("web", "$x", args) },
		"gpu": func(_ []json.RawMessage, args []string) any {
			options, valid := gpuOptions(args[0])
			if !valid {
				return nil
			}
			pairs := []any{}
			for _, key := range options.StringKeys() {
				pairs = append(pairs, []any{hex.EncodeToString([]byte(key)), hex.EncodeToString([]byte(options.Get(key).(string)))})
			}
			return pairs
		},
		"unsupported": func(_ []json.RawMessage, args []string) any {
			list := []any{}
			for _, option := range dockerconf.UnsupportedRunOptions(args[0]) {
				list = append(list, option)
			}
			return list
		},
	}
	if len(kinds) != len(functions) {
		t.Fatal(len(kinds), len(functions))
	}
	for kind, cases := range kinds {
		for _, c := range cases {
			args := make([]string, len(c.Args))
			for i, arg := range c.Args {
				_ = json.Unmarshal(arg, &args[i])
			}
			var want any
			if err := json.Unmarshal(c.Want, &want); err != nil {
				t.Fatal(err)
			}
			if got := functions[kind](c.Args, args); !reflect.DeepEqual(got, want) {
				t.Errorf("%s(%s)\n got %v\nwant %v", kind, c.Args, got, want)
			}
		}
	}
}

func TestDeclareInStages(t *testing.T) {
	dockerfile := "ARG BASE\nFROM a AS one\nARG A=1\nARG  X\nRUN a\nARG B\nFROM b\nARG B\nRUN b\nFROM c"
	lines, added := declareInStages(strings.Split(dockerfile, "\n"), []int{1, 6, 9}, []string{"A", "B"})
	want := "ARG BASE\nFROM a AS one\nARG B\nARG A=1\nARG  X\nRUN a\nARG B\nFROM b\nARG A\nARG B\nRUN b\nFROM c\nARG A\nARG B"
	if got := strings.Join(lines, "\n"); got != want || added != 4 {
		t.Errorf("added %d lines:\n%s", added, got)
	}
}

func TestRegistryServices(t *testing.T) {
	services := php.Map(
		"app", php.Map("build", php.Map("context", "."), "image", "own:1"),
		"worker", php.Map("image", "own:1"),
		"db", php.Map("image", "postgres:17"),
		"empty", php.Map("command", "x"),
	)
	if got := registryServices(services); !slices.Equal(got, []string{"db"}) {
		t.Error(got)
	}
}

func TestParentDirectory(t *testing.T) {
	for path, want := range map[string]string{"/docker-compose.yaml": "", "/a//b/c.yaml": "/a//b", "/a/b/": "/a"} {
		if got := parentDirectory(path); got != want {
			t.Errorf("%s: %s", path, got)
		}
	}
}

func TestForkBuildFilesStayInTheCheckout(t *testing.T) {
	root := t.TempDir()
	checkout, base := root+"/checkout", root+"/checkout/base"
	for _, dir := range []string{base + "/app", checkout + "/docker", root + "/outside"} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"link": root + "/outside", "gone": root + "/missing", "inner": "../docker"} {
		if err := os.Symlink(target, base+"/"+link); err != nil {
			t.Fatal(err)
		}
	}
	for source, want := range map[string]string{
		"build: ./app": "inside", "build: .": "inside", "build: ./inner": "inside", "build: {context: ./app, dockerfile: ../../docker/x}": "inside",
		"build: ./absent": "inside", "image: x": "", "build: https://example.com/a.git": "",
		"build: ./link": "outside ./link", "build: {context: link/..}": "outside link/..", "build: {context: ./gone}": "outside ./gone",
		"build: {context: ./app, additional_contexts: {shared: ./link, base: 'docker-image://alpine', other: 'service:web'}}": "outside ./link",
		"build: {context: ./app, additional_contexts: ['shared=./link']}":                                                     "outside ./link",
		"build: !override {context: !override ./link}":                                                                        "outside ./link",
		"build: {context: ./app, dockerfile: ../link/Dockerfile}":                                                             "inside",
		// The kernel follows inner first and finds nothing. Docker Compose removes the ".." first and finds link.
		"build: ./inner/../link": "outside " + base + "/link",
	} {
		parsed, err := yaml.ParseWith("services:\n  web:\n    "+source+"\nsecrets:\n  key: {file: ./app}\n", yaml.ParseOptions{Tags: true})
		if err != nil {
			t.Fatal(source, err)
		}
		got := ""
		if paths := buildFiles(yaml.WithoutTags(parsed).(*php.Array)); len(paths) > 0 {
			output, err := exec.Command("sh", "-c", outsideScript(checkout, base, paths)).Output()
			if err != nil {
				t.Fatal(source, err)
			}
			got = strings.TrimSpace(string(output))
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", source, got, want)
		}
	}
	document := php.Map("services", php.Map("web", php.Map("build", ".")), "secrets", php.Map("key", php.Map("file", "./link")))
	if got := buildFiles(document); !slices.Contains(got, "./link") {
		t.Errorf("the file of a secret is not checked: %q", got)
	}
}

func TestAForkCannotSupplyServiceFiles(t *testing.T) {
	encrypter, err := crypt.New(crypt.GenerateKey(crypt.AES256CBC), crypt.AES256CBC)
	if err != nil {
		t.Fatal(err)
	}
	unit := &apiwrite.Unit{Service: &apiwrite.Service{Crypt: encrypter}}
	service := func(text string) string { return "services:\n  web:\n    " + text + "\n" }
	manyAliases := "x-base: &base {image: nginx}\nservices:\n"
	for i := range 150 {
		manyAliases += "  a" + strconv.Itoa(i) + ": *base\n"
	}
	for source, want := range map[string]bool{
		service("image: nginx"): false, service("extends: {file: x.yml, service: a}"): true, service("label_file: x"): true,
		service("extends: !override {file: x.yml, service: a}"): true, service("label_file: !override x"): true,
		"x-web:\n  &web\n  label_file: x\nservices:\n  web:\n    <<: *web\n": true, "x-web:\n  &web\n  image: x\nservices:\n  web:\n    <<: *web\n": false,
		"\uFEFF" + service("label_file: x"): true, manyAliases: false, manyAliases + "  web: {label_file: x}\n": true,
		// The checks cannot read these.
		service("image: nginx\n    &a label_file: x"): true, service("image: nginx\n    &a extends: {file: x.yml}"): true,
		"services: [": true, "": true, "text": true,
	} {
		d := &deployment{application: unit.New("application")}
		if err := errors.Join(d.application.Set("docker_compose_raw", source), d.application.Set("git_branch", "main")); err != nil {
			t.Fatal(err)
		}
		stopped := func() (stopped bool) {
			defer func() { stopped = recover() != nil }()
			d.ensureComposeReadsNoServiceFiles()
			return false
		}()
		if stopped != want {
			t.Errorf("%.80q: stopped is %t", source, stopped)
		}
	}
}
