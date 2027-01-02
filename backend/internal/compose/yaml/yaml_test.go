package yaml

import (
	"fmt"
	"strings"
	"testing"

	"app/internal/compose/php"
)

// The JSON shows the types that YAML 1.2 gives in Symfony. The full
// comparison with Symfony is scripts/compare-laravel-go-compose.
func TestParse(t *testing.T) {
	for source, want := range map[string]string{
		"a: 1\nb: '1'\nc: 1.5\nd: true\ne: ~\nf: yes\n":      `{"a":1,"b":"1","c":1.5,"d":true,"e":null,"f":"yes"}`,
		"a: 0o17\nb: 017\nc: 0x1F\nd: 1_000\n":               `{"a":15,"b":"017","c":31,"d":1000}`,
		"a: {b: [1, 'x, y'], c: }\n":                         `{"a":{"b":[1,"x, y"],"c":null}}`,
		"a: |\n  one\n  two\nb: >-\n  one\n  two\n":          `{"a":"one\ntwo\n","b":"one two"}`,
		"x: &x\n  a: 1\n  b: 2\ny:\n  <<: *x\n  b: 3\n":      `{"x":{"a":1,"b":2},"y":{"a":1,"b":3}}`,
		"- a: 1\n  b: 2\n- c # comment\n- \"tab\\t\"\n":      `[{"a":1,"b":2},"c","tab\t"]`,
		"ports:\n  - 80:80\n  - \"22:22\"\n8080: x\n":        `{"ports":["80:80","22:22"],"8080":"x"}`,
		"a: http://example.com/#x\nb: '${A:-b}'\nc: it''s\n": `{"a":"http:\/\/example.com\/#x","b":"${A:-b}","c":"it''s"}`,
	} {
		document, err := Parse(source, DefaultMaxAliases)
		if err != nil {
			t.Errorf("%q: %v", source, err)
		} else if got := php.EncodeJSON(document); got != want {
			t.Errorf("%q: got %s, want %s", source, got, want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for source, want := range map[string]string{
		"a: 1\na: 2\n": `Duplicate key "a" detected at line 2 (near "a: 2").`,
		"a: *b\n":      `Reference "b" does not exist at line 1 (near "a: *b").`,
	} {
		if _, err := Parse(source, DefaultMaxAliases); err == nil || err.Error() != want {
			t.Errorf("%q: got %v, want %s", source, err, want)
		}
	}
	if _, err := Parse("a: &a [1]\nb: [*a, *a, *a]\n", 2); err == nil {
		t.Error("three aliases pass a limit of two")
	}
}

func TestAliasesCannotFillTheMemory(t *testing.T) {
	block, flow, merged, text := "a0: &a0 [x, x]\n", "a: [&a0 [x, x]", "a0: &a0 {x: [y]}\n", "a: &a "+strings.Repeat("x", 1<<20)+"\nb:\n"+strings.Repeat("- *a\n", 100)
	for i := 1; i <= 20; i++ {
		block += fmt.Sprintf("a%d: &a%d\n  - *a%d\n  - *a%d\n", i, i, i-1, i-1)
		flow += fmt.Sprintf(", &a%d [*a%d, *a%d]", i, i-1, i-1)
		merged += fmt.Sprintf("a%d: &a%d\n  <<: *a%d\n  k%d: *a%d\n", i, i, i-1, i, i-1)
	}
	for name, source := range map[string]string{"block": block, "flow": flow + "]\n", "merge": merged, "text": text} {
		if _, err := Parse(source, DefaultMaxAliases); err == nil || !strings.Contains(err.Error(), "too much data") {
			t.Errorf("%s: %v", name, err)
		}
	}
	shared := "x: &x\n" + strings.Repeat("  - a line of a shared part\n", 1000) + "all:\n" + strings.Repeat("  - *x\n", 100)
	if value, err := Parse(shared, DefaultMaxAliases); err != nil || value.(*php.Array).Get("all").(*php.Array).Get(99).(*php.Array).Len() != 1000 {
		t.Errorf("a shared part: %v", err)
	}
}

func TestDump(t *testing.T) {
	document := php.Map(
		"number", 5, "text", "5", "float", 1.0, "truth", "true", "null", nil, "empty", php.NewArray(),
		"list", php.List("a: b", "it's", php.Map("x", "", "y", "one\ntwo")),
	)
	want := "number: 5\ntext: '5'\nfloat: 1.0\ntruth: 'true'\n'null': null\nempty: {}\n" +
		"list:\n  - 'a: b'\n  - \"it's\"\n  -\n    x: ''\n    'y': \"one\\ntwo\"\n"
	if got := Dump(document, Options{Inline: 10, Indent: 2}); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	if got, want := Dump(document, Options{Inline: 1, Indent: 2}), "list: ['a: b', \"it's\", { x: '', 'y': \"one\\ntwo\" }]\n"; got[len(got)-len(want):] != want {
		t.Errorf("got %s", got)
	}
}

// The results are those of Symfony with PARSE_CUSTOM_TAGS, PARSE_OBJECT_FOR_MAP and DUMP_EMPTY_ARRAY_AS_SEQUENCE.
func TestTags(t *testing.T) {
	for source, want := range map[string]string{
		"a: !override\n- x\nb: !reset null\n":            "a: !override\n  - x\nb: !reset null\n",
		"a: !reset\nb: {}\nc: []\n":                      "a: !reset ''\nb: {}\nc: []\n",
		"a: !override [1, {b: !t x}]\n":                  "a: !override\n  - 1\n  -\n    b: !t x\n",
		"a: &x !override\n  - 1\nb: *x\nc: !reset {}\n":  "a: !override\n  - 1\nb: !override\n  - 1\nc: !reset\n  {}",
		"- !t\n  a: 1\n- !t |\n  one\n  two\n- <<: {}\n": "- !t\n  a: 1\n- !t \"one\\ntwo\\n\"\n- {}\n",
	} {
		value, err := ParseWith(source, ParseOptions{Tags: true, EmptyMaps: true})
		if err != nil {
			t.Errorf("%q: %v", source, err)
		} else if got := Dump(value, Options{Inline: 12, Indent: 2, EmptyList: true}); got != want {
			t.Errorf("%q: got %q, want %q", source, got, want)
		}
	}
	if _, err := Parse("a: !reset null\n", DefaultMaxAliases); err == nil {
		t.Error("a custom tag passes without the option")
	}
}
