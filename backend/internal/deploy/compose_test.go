package deploy

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"app/internal/application"
	"app/internal/compose/php"
	"app/internal/dockerconf"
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
