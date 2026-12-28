package apiwrite

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"app/internal/phpvalue"
)

// TestMatchesPHP repeats what PhpBehavior.php recorded in PHP.
// scripts/test-laravel-go-writes makes the file and runs the test.
func TestMatchesPHP(t *testing.T) {
	path := os.Getenv("LARAVEL_GO_BEHAVIOR")
	if path == "" {
		t.Skip("run scripts/test-laravel-go-writes")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	record := decoded.(*Map)
	for _, item := range record.Get("validation").([]any) {
		c := item.([]any)
		var fields []FieldRules
		for _, pair := range c[0].([]any) {
			rules, isList := pair.([]any)[1].([]any)
			if !isList {
				rules = []any{pair.([]any)[1]}
			}
			fields = append(fields, F(pair.([]any)[0].(string), rules...))
		}
		same(t, fmt.Sprintf("%s for %s", encode(t, c[0]), encode(t, c[1])), Input{Map: c[1].(*Map)}.Validate(nil, fields...), c[2])
	}
	for _, item := range record.Get("text").([]any) {
		c := item.([]any)
		s, _ := c[1].(string)
		var got any
		switch c[0] {
		case "strip_tags":
			got = StripTags(s)
		case "strtolower":
			got = phpvalue.ASCIILower(s)
		case "trim":
			got = phpvalue.Trim(s)
		case "Str::trim":
			got = phpvalue.StrTrim(s)
		case "Str::snake":
			got = snake(s)
		case "Str::headline":
			got = Headline(s)
		case "json_encode":
			got = encode(t, c[1])
		case "string":
			got = String(c[1])
		case "blank":
			got = Blank(c[1])
		case "bool":
			got = Bool(c[1])
		}
		same(t, fmt.Sprintf("%s(%s)", c[0], encode(t, c[1])), got, c[2])
	}
}

func same(t *testing.T, label string, got, want any) {
	t.Helper()
	if g, w := encode(t, got), encode(t, want); g != w {
		t.Errorf("%s\n  Go  %s\n  PHP %s", label, g, w)
	}
}

func encode(t *testing.T, value any) string {
	t.Helper()
	data, err := Encode(value)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}
