package routes

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// layers lists for each directory the parts of the module that it must not import. The more general layer never knows its users.
var layers = map[string][]string{
	"internal": {"app/handlers", "app/routes", "app/bootstrap"},
	"handlers": {"app/routes", "app/bootstrap"},
	"routes":   {"app/bootstrap"},
}

// TestLayers checks the direction of the imports, and that no handler package registers something on its own: routes/ lists every route.
func TestLayers(t *testing.T) {
	registrations := []string{"Handle", "HandleSlow", "HandleUpload", "HandleFunc"}
	for directory, forbidden := range layers {
		files := 0
		err := filepath.WalkDir(filepath.Join("..", directory), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || filepath.Ext(path) != ".go" {
				return err
			}
			files++
			set := token.NewFileSet()
			file, err := parser.ParseFile(set, path, nil, 0)
			if err != nil {
				return err
			}
			for _, item := range file.Imports {
				name, _ := strconv.Unquote(item.Path.Value)
				if slices.ContainsFunc(forbidden, func(part string) bool { return name == part || strings.HasPrefix(name, part+"/") }) {
					t.Errorf("%s imports %s", set.Position(item.Pos()), name)
				}
			}
			for _, declaration := range file.Decls {
				function, ok := declaration.(*ast.FuncDecl)
				if !ok || function.Recv != nil || function.Name.Name != "init" {
					continue
				}
				if directory != "internal" {
					t.Errorf("%s has an init function: list the route in routes/", set.Position(function.Pos()))
					continue
				}
				ast.Inspect(function, func(node ast.Node) bool {
					if call, ok := node.(*ast.SelectorExpr); ok && slices.Contains(registrations, call.Sel.Name) {
						t.Errorf("%s registers a route in an init function", set.Position(call.Pos()))
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if files == 0 {
			t.Errorf("no files in %s", directory)
		}
	}
}

// TestAPIProgramHasNoPages checks that the API program does not contain the handlers of the web pages.
func TestAPIProgramHasNoPages(t *testing.T) {
	packages, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "app").Output()
	if err != nil {
		t.Fatal(err)
	}
	for name := range strings.Lines(string(packages)) {
		if strings.HasPrefix(name, "app/handlers/web/") {
			t.Errorf("the API program contains %s", strings.TrimSpace(name))
		}
	}
}
