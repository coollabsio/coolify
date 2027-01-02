package sqlcheck

import (
	"fmt"
	"go/ast"
	"go/printer"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type dynamicCall struct {
	at       token.Position
	function string
	call     *ast.CallExpr
}

// Keep the arguments that form the SQL. Changes to bound values and row
// callbacks do not change the key. If the model is unknown or one expression
// supplies multiple arguments, keep the entire call.
func (s sink) sqlCall(call *ast.CallExpr) *ast.CallExpr {
	if len(s.sql) == 0 {
		return call
	}
	out := &ast.CallExpr{Fun: call.Fun}
	for _, piece := range s.sql {
		if piece.of == nil {
			continue
		}
		if piece.param >= len(call.Args) {
			return call
		}
		out.Args = append(out.Args, call.Args[piece.param])
	}
	return out
}

const inventory = "dynamic.txt"
const update = "UPDATE_DYNAMIC_SQL=1 go test -count=1 -run '^TestDynamicSQL$' ./internal/sqlcheck/..."

func TestDynamicSQL(t *testing.T) {
	c, err := collect()
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	locations := map[string][]int{}
	for _, s := range c.skipped {
		file, err := filepath.Rel(root, s.at.Filename)
		if err != nil {
			t.Fatal(err)
		}
		// An empty file set makes the printer ignore the original line breaks.
		var expr strings.Builder
		if err := printer.Fprint(&expr, token.NewFileSet(), s.call); err != nil {
			t.Fatal(err)
		}
		key := filepath.ToSlash(file) + " " + s.function + " " + strconv.Quote(expr.String())
		locations[key] = append(locations[key], s.at.Line)
	}
	keys := slices.Sorted(maps.Keys(locations))
	t.Logf("%d skipped statements, %d distinct keys", len(c.skipped), len(keys))
	if os.Getenv("UPDATE_DYNAMIC_SQL") == "1" {
		var out strings.Builder
		fmt.Fprintln(&out, "# The initial entries record the starting state. They were not all reviewed.")
		fmt.Fprintln(&out, "# Count, file, function and call with SQL arguments.")
		fmt.Fprintln(&out, "# After review, update from backend with "+update)
		for _, key := range keys {
			fmt.Fprintf(&out, "%d %s\n", len(locations[key]), key)
		}
		if err := os.WriteFile(inventory, []byte(out.String()), 0644); err != nil {
			t.Fatal(err)
		}
		return
	}
	data, err := os.ReadFile(inventory)
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(string(data), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		count, key, _ := strings.Cut(line, " ")
		want, err := strconv.Atoi(count)
		if err != nil || want < 1 || key == "" {
			t.Fatalf("%s:%d: invalid entry", inventory, i+1)
		}
		lines := locations[key]
		if len(lines) < want {
			t.Errorf("%s:%d: remove stale entry or reduce count from %d to %d for %s", inventory, i+1, want, len(lines), key)
		}
		if len(lines) <= want {
			delete(locations, key)
		}
	}
	for _, key := range keys {
		file, rest, _ := strings.Cut(key, " ")
		for _, line := range locations[key] {
			t.Errorf("%s:%d: unlisted or repeated dynamic SQL (count %d): %s", file, line, len(locations[key]), rest)
		}
	}
	if t.Failed() {
		t.Logf("Prefer constant SQL. Otherwise review that no request value enters the SQL text. Then update the list from backend with %s and review the diff.", update)
	}
}
