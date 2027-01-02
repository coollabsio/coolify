package sqlcheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"app/internal/apiwrite"
)

// statement is the SQL of one call. args is the number of its arguments, or unknown.
type statement struct {
	at   token.Position
	text string
	args int
}

const unknown = -1

// part is a piece of SQL: fixed text, or an argument of the function that runs the SQL.
type part struct {
	text  string
	of    any // The function, as in sinks. It is nil for fixed text.
	param int
	order bool // The argument is an order: nothing, or the SQL after ORDER BY.
}

// sink is a function that runs SQL: its text, the number of its own arguments, and the parameter with the arguments of the
// caller. rest is unknown when there is none.
type sink struct {
	sql        []part
	args, rest int
}

// The functions that build SQL from a model, as in models/read.go, models/eloquent.go and internal/apiwrite/record.go. {table} and
// {live} (without the deleted rows) come from the model, {team} is its TeamCondition with the team as $1, {1} is an argument, and {order 1} an argument that is an order. All other
// functions that pass SQL on are found in the source.
var modelSinks = map[string]string{
	"app/models.First":       "SELECT * FROM {table} WHERE ({2}){live}{order 1} LIMIT 1",
	"app/models.FirstOrFail": "SELECT * FROM {table} WHERE ({2}){live}{order 1} LIMIT 1",
	"app/models.Load":        "SELECT * FROM {table} WHERE ({1}){live} LIMIT 1 FOR UPDATE",
	"app/models.List":        "SELECT * FROM {table} WHERE ({2}){live}{order 1}",
	"app/models.Exists":      "SELECT 1 FROM {table} WHERE ({1}){live} LIMIT 1",
	"app/models.Count":       "SELECT count(*) FROM {table} WHERE ({1}){live} LIMIT 1",
	"app/models.Value":       "SELECT {1} FROM {table} WHERE ({2}){live} LIMIT 1",
	"app/models.Pluck":       "SELECT {1} FROM {table} WHERE ({3}){live}{order 2}",
	"app/models.DeleteWhere": "DELETE FROM {table} WHERE {1}",
	"app/models.Find":        "SELECT * FROM {table} WHERE (id=$1){live} LIMIT 1",
	"app/models.Lock":        "SELECT * FROM {table} WHERE (id=$1){live} LIMIT 1 FOR UPDATE",

	"app/models.LoadOwned":   "SELECT * FROM {table} WHERE ({team} AND ({2})){live} LIMIT 1 FOR UPDATE",
	"app/models.FirstOwned":  "SELECT * FROM {table} WHERE ({team} AND ({3})){live}{order 2} LIMIT 1",
	"app/models.ListOwned":   "SELECT * FROM {table} WHERE ({team} AND ({3})){live}{order 2}",
	"app/models.ExistsOwned": "SELECT 1 FROM {table} WHERE ({team} AND ({2})){live} LIMIT 1",

	"app/models.DeleteWhereOwned": "DELETE FROM {table} WHERE {team} AND ({2})",
	"app/models.ValueOwned":       "SELECT {2} FROM {table} WHERE ({team} AND ({3})){live} LIMIT 1",
	"app/models.PluckOwned":       "SELECT {2} FROM {table} WHERE ({team} AND ({4})){live}{order 3}",

	"app/models.LoadOwnedRecord":  "SELECT * FROM {table} WHERE ({team} AND ({2})){live} LIMIT 1 FOR UPDATE",
	"app/models.ListOwnedRecords": "SELECT * FROM {table} WHERE ({team} AND ({3})){live} ORDER BY {2}",

	"app/models.Related":     "SELECT * FROM {table} WHERE (id=ANY($1)){live}",
	"app/models.RelatedMany": "SELECT * FROM {table} WHERE ({2}=ANY($1)){live}{order 1}",

	"(*app/internal/apiwrite.Unit).Load":        "SELECT * FROM {table} WHERE ({1}){live} LIMIT 1 FOR UPDATE",
	"(*app/internal/apiwrite.Unit).List":        "SELECT * FROM {table} WHERE ({2}){live} ORDER BY {1}",
	"(*app/internal/apiwrite.Unit).ListTrashed": "SELECT * FROM {table} WHERE ({2}) ORDER BY {1}",
}

type param struct {
	of    any
	index int
}

type source struct {
	*types.Info
	path   string
	files  []*ast.File
	params map[*types.Var]param
	// values has the only value of each variable that is never changed.
	values map[*types.Var]ast.Expr
}

type collector struct {
	files    *token.FileSet
	packages []*source
	tables   map[string]string // Table by name of the model type.
	teams    map[string]string // TeamCondition by name of the type that has the method.
	// teamConditions has the TeamCondition by name of the model type, also from embedded columns.
	teamConditions map[string]string
	sinks          map[any][]sink // By full name, or by variable for a local function.
	found          []statement
	skipped        int             // Calls with SQL that is built at run time.
	unused         map[string]bool // The functions of modelSinks without a call.
}

// collect reads the Go files of the module that become part of a program, without the migrations.
var collect = sync.OnceValues(func() (*collector, error) {
	c := &collector{files: token.NewFileSet(), tables: map[string]string{}, teams: map[string]string{}, teamConditions: map[string]string{}, sinks: map[any][]sink{}, unused: map[string]bool{}}
	for name := range modelSinks {
		c.unused[name] = true
	}
	if err := c.load("../.."); err != nil {
		return nil, err
	}
	for _, p := range c.packages {
		p.readVariables()
		c.readTables(p)
	}
	for _, p := range c.packages {
		for _, object := range p.Defs {
			if name, ok := object.(*types.TypeName); ok && c.tables[types.TypeString(name.Type(), nil)] != "" {
				c.teamConditions[types.TypeString(name.Type(), nil)] = c.teamCondition(name.Type())
			}
		}
	}
	for added := true; added; { // A function can pass its SQL to another one that does.
		added = false
		for _, p := range c.packages {
			p.calls(func(_ string, call *ast.CallExpr) { added = c.addSink(p, call) || added })
		}
	}
	for _, p := range c.packages {
		p.calls(func(_ string, call *ast.CallExpr) { c.addStatement(p, call) })
	}
	return c, nil
})

// load checks the types from the source, and takes the imports from the build cache.
func (c *collector) load(root string) error {
	command := exec.Command("go", "list", "-export", "-deps", "-json=ImportPath,Dir,GoFiles,Export,Module", "./...")
	command.Dir = root
	command.Stderr = os.Stderr
	list, err := command.Output()
	if err != nil {
		return err
	}
	type listed struct {
		ImportPath, Dir, Export string
		GoFiles                 []string
		Module                  *struct{ Main bool }
	}
	var own []listed
	exports := map[string]string{}
	for decoder := json.NewDecoder(strings.NewReader(string(list))); ; {
		var p listed
		if err := decoder.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}
		exports[p.ImportPath] = p.Export
		if p.Module != nil && p.Module.Main && p.ImportPath != "app/database/migrations" {
			own = append(own, p)
		}
	}
	imports := importer.ForCompiler(c.files, "gc", func(path string) (io.ReadCloser, error) { return os.Open(exports[path]) })
	for _, listed := range own {
		p := &source{
			path: listed.ImportPath,
			Info: &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{},
				Uses: map[*ast.Ident]types.Object{}, Instances: map[*ast.Ident]types.Instance{}},
			params: map[*types.Var]param{}, values: map[*types.Var]ast.Expr{},
		}
		for _, name := range listed.GoFiles {
			file, err := parser.ParseFile(c.files, filepath.Join(listed.Dir, name), nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			p.files = append(p.files, file)
		}
		config := types.Config{Importer: imports}
		if _, err := config.Check(listed.ImportPath, c.files, p.files, p.Info); err != nil {
			return err
		}
		c.packages = append(c.packages, p)
	}
	return nil
}

func (p *source) calls(visit func(string, *ast.CallExpr)) {
	for _, file := range p.files {
		for _, decl := range file.Decls {
			fn := "<package>"
			if d, ok := decl.(*ast.FuncDecl); ok {
				fn = p.Defs[d.Name].(*types.Func).FullName()
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					visit(fn, call)
				}
				return true
			})
		}
	}
}

func (p *source) variable(e ast.Expr) *types.Var {
	if name, ok := ast.Unparen(e).(*ast.Ident); ok {
		v, _ := p.ObjectOf(name).(*types.Var)
		return v
	}
	return nil
}

// readVariables finds the parameters, and the variables with one value. It leaves out a parameter that decides the way through its
// function, because the SQL then does not run for each value: switch kind { case "team": ... }.
func (p *source) readVariables() {
	writes := map[*types.Var]int{}
	write := func(target, value ast.Expr) {
		if v := p.variable(target); v != nil {
			writes[v]++
			p.values[v] = value
		}
	}
	decide := func(condition ast.Expr) {
		if condition == nil {
			return
		}
		ast.Inspect(condition, func(n ast.Node) bool {
			if name, ok := n.(*ast.Ident); ok {
				write(name, nil)
			}
			return true
		})
	}
	for _, file := range p.files {
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				p.readParams(p.Defs[n.Name].(*types.Func).FullName(), n.Type)
			case *ast.AssignStmt:
				for i, target := range n.Lhs {
					var value ast.Expr
					if n.Tok == token.DEFINE && len(n.Lhs) == len(n.Rhs) {
						value = n.Rhs[i]
					}
					write(target, value)
					if function, ok := value.(*ast.FuncLit); ok {
						p.readParams(p.variable(target), function.Type)
					}
				}
			case *ast.ValueSpec:
				for i, name := range n.Names {
					if len(n.Values) == len(n.Names) && !name.IsExported() {
						write(name, n.Values[i])
					} else {
						write(name, nil)
					}
				}
			case *ast.IfStmt:
				decide(n.Cond)
			case *ast.SwitchStmt:
				decide(n.Tag)
			case *ast.CaseClause:
				for _, value := range n.List {
					decide(value)
				}
			case *ast.RangeStmt:
				write(n.Key, nil)
				write(n.Value, nil)
			case *ast.UnaryExpr:
				if n.Op == token.AND {
					write(n.X, nil)
				}
			}
			return true
		})
	}
	for v, count := range writes {
		if _, isParam := p.params[v]; isParam {
			delete(p.params, v)
			delete(p.values, v)
		} else if count > 1 || p.values[v] == nil {
			delete(p.values, v)
		}
	}
}

func (p *source) readParams(of any, function *ast.FuncType) {
	index := 0
	for _, field := range function.Params.List {
		for _, name := range field.Names {
			if v, ok := p.Defs[name].(*types.Var); ok {
				p.params[v] = param{of, index}
			}
			index++
		}
		if len(field.Names) == 0 {
			index++
		}
	}
}

func (c *collector) readTables(p *source) {
	for _, file := range p.files {
		for _, declaration := range file.Decls {
			method, ok := declaration.(*ast.FuncDecl)
			if !ok || method.Recv == nil || method.Name.Name != "TableName" && method.Name.Name != "TeamCondition" {
				continue
			}
			if result, ok := method.Body.List[0].(*ast.ReturnStmt); ok {
				value, _ := p.sql(result.Results[0])
				found := c.tables
				if method.Name.Name == "TeamCondition" {
					found = c.teams
				}
				found[types.TypeString(p.TypeOf(method.Recv.List[0].Type), nil)] = text(value)
			}
		}
	}
}

// sql evaluates an expression to fixed text and parameters. It is false for SQL that is built at run time.
func (p *source) sql(e ast.Expr) ([]part, bool) {
	if value := p.Types[e].Value; value != nil && value.Kind() == constant.String {
		return []part{{text: constant.StringVal(value)}}, true
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		return p.sql(e.X)
	case *ast.BinaryExpr:
		left, okLeft := p.sql(e.X)
		right, okRight := p.sql(e.Y)
		return slices.Concat(left, right), okLeft && okRight
	case *ast.CallExpr: // string(query) of a query with the type sqltext.SQL.
		if p.Types[e.Fun].IsType() && isSQL(p.TypeOf(e.Args[0])) {
			return p.sql(e.Args[0])
		}
		if key, _ := p.callee(e); key == "app/internal/sqltext.Name" {
			return p.sql(e.Args[0])
		}
	case *ast.Ident:
		v := p.variable(e)
		if known, ok := p.params[v]; ok {
			return []part{{of: known.of, param: known.index}}, true
		}
		if value := p.values[v]; value != nil {
			return p.sql(value)
		}
	}
	return nil, false
}

func isSQL(t types.Type) bool { return types.TypeString(t, nil) == "app/internal/sqltext.SQL" }

func text(parts []part) string {
	var out strings.Builder
	for _, part := range parts {
		out.WriteString(part.text)
	}
	return out.String()
}

// callee is the called function: its key in sinks, and its name in the source.
func (p *source) callee(call *ast.CallExpr) (key any, name *ast.Ident) {
	fun := ast.Unparen(call.Fun)
	switch generic := fun.(type) {
	case *ast.IndexExpr:
		fun = generic.X
	case *ast.IndexListExpr:
		fun = generic.X
	}
	switch fun := fun.(type) {
	case *ast.Ident:
		name = fun
	case *ast.SelectorExpr:
		name = fun.Sel
	default:
		return nil, nil
	}
	switch object := p.Uses[name].(type) {
	case *types.Func:
		return object.Origin().FullName(), name
	case *types.Var:
		return object, name
	}
	return nil, name
}

// sinksOf are the statements that a call runs. They have no SQL when the model is only known at run time.
func (c *collector) sinksOf(p *source, call *ast.CallExpr) []sink {
	key, name := p.callee(call)
	if key == nil {
		return nil
	}
	if template, ok := modelSinks[fmt.Sprint(key)]; ok {
		delete(c.unused, fmt.Sprint(key))
		return []sink{c.modelSink(p, call, name, template)}
	}
	if function, ok := p.Uses[name].(*types.Func); ok && isDriver(function) {
		query := function.Signature().Params().Len() - 2
		return []sink{{sql: []part{{of: key, param: query}}, rest: query + 1}}
	}
	return c.sinks[key]
}

// isDriver tells if a function sends its SQL to the database: the text and then the arguments.
func isDriver(function *types.Func) bool {
	params := function.Signature().Params()
	if function.Pkg() == nil || !function.Signature().Variadic() || params.Len() < 2 {
		return false
	}
	if query := params.At(params.Len() - 2).Type(); !types.Identical(query, types.Typ[types.String]) && !isSQL(query) {
		return false
	}
	switch path := function.Pkg().Path(); path {
	case "database/sql", "go.laravel.com/db", "github.com/jackc/pgx/v5", "github.com/jackc/pgx/v5/pgxpool":
		return true
	default: // The interfaces of the module with the methods of database/sql.
		return slices.Contains([]string{"QueryContext", "QueryRowContext", "ExecContext"}, function.Name())
	}
}

var placeholder = regexp.MustCompile(`\{(order )?(\w+)\}`)

func (c *collector) modelSink(p *source, call *ast.CallExpr, name *ast.Ident, template string) sink {
	key, _ := p.callee(call)
	table, live, team := "", "", ""
	if instance, ok := p.Instances[name]; ok {
		model := instance.TypeArgs.At(0)
		table = c.tables[types.TypeString(model, nil)]
		if method, _, _ := types.LookupFieldOrMethod(model, false, p.packageOf(model), "softDeletes"); method != nil {
			live = " AND " + table + ".deleted_at IS NULL"
		}
		team = c.teamCondition(model)
	} else if kind, ok := p.sql(call.Args[0]); ok && !slices.ContainsFunc(kind, func(piece part) bool { return piece.of != nil }) {
		table = `"no table of kind ` + text(kind) + `"`
		for _, model := range apiwrite.Models() {
			if model.Type == text(kind) {
				table = `"` + model.Table + `"`
				if model.SoftDeletes {
					live = " AND deleted_at IS NULL"
				}
			}
		}
	}
	if table == "" {
		return sink{}
	}
	out, end := sink{}, 0
	for _, at := range placeholder.FindAllStringSubmatchIndex(template, -1) {
		out.sql = append(out.sql, part{text: template[end:at[0]]})
		end = at[1]
		switch field := template[at[4]:at[5]]; field {
		case "table":
			out.sql = append(out.sql, part{text: table})
		case "live":
			out.sql = append(out.sql, part{text: live})
		case "team":
			out.sql = append(out.sql, part{text: team})
			out.args = 1
		default:
			index, _ := strconv.Atoi(field)
			out.sql = append(out.sql, part{of: key, param: index, order: at[2] >= 0})
			out.rest = max(out.rest, index+1)
		}
	}
	out.sql = append(out.sql, part{text: template[end:]})
	if out.rest == 0 { // Find and Lock take the ID.
		out.args, out.rest = 1, unknown
	}
	return out
}

// teamCondition is the TeamCondition of a model, also when it comes from embedded columns.
func (c *collector) teamCondition(model types.Type) string {
	method, _, _ := types.LookupFieldOrMethod(model, false, nil, "TeamCondition")
	function, ok := method.(*types.Func)
	if !ok {
		return ""
	}
	return c.teams[types.TypeString(function.Signature().Recv().Type(), nil)]
}

func (*source) packageOf(t types.Type) *types.Package {
	if named, ok := t.(*types.Named); ok {
		return named.Obj().Pkg()
	}
	return nil
}

// resolve puts the arguments of the call into the statement. The result still has parameters when the function around the call gets
// SQL from its own callers. It is false for SQL that is built at run time.
func (p *source) resolve(call *ast.CallExpr, s sink) (sink, bool) {
	out := sink{args: s.args, rest: unknown}
	for _, piece := range s.sql {
		if piece.of == nil {
			out.sql = append(out.sql, piece)
			continue
		}
		if piece.param >= len(call.Args) { // f(g()) with the results of g as arguments.
			return out, false
		}
		value, ok := p.sql(call.Args[piece.param])
		if !ok {
			return out, false
		}
		if piece.order && len(value) == 1 && value[0].of != nil {
			value[0].order = true
		} else if piece.order && (len(value) > 1 || text(value) != "") {
			value = append([]part{{text: " ORDER BY "}}, value...)
		}
		out.sql = append(out.sql, value...)
	}
	if s.args == unknown || s.rest == unknown {
		return out, len(s.sql) > 0
	}
	rest := call.Args[min(s.rest, len(call.Args)):]
	signature := p.TypeOf(call.Fun).(*types.Signature)
	if signature.Variadic() && !call.Ellipsis.IsValid() {
		out.args += len(rest)
		return out, len(s.sql) > 0
	}
	switch list := ast.Unparen(rest[0]).(type) { // The arguments are one slice.
	case *ast.CompositeLit:
		out.args += len(list.Elts)
	case *ast.Ident:
		if from, ok := p.params[p.variable(list)]; ok {
			out.rest = from.index
		} else if list.Name != "nil" {
			out.args = unknown
		}
	default:
		out.args = unknown
	}
	return out, len(s.sql) > 0
}

// caller is the function that gives the SQL its parameters, or nil for fixed SQL.
func (s sink) caller() any {
	for _, piece := range s.sql {
		if piece.of != nil {
			return piece.of
		}
	}
	return nil
}

func (c *collector) addSink(p *source, call *ast.CallExpr) (added bool) {
	key, _ := p.callee(call)
	for _, s := range c.sinksOf(p, call) {
		built, ok := p.resolve(call, s)
		caller := built.caller()
		if !ok || caller == nil || caller == key {
			continue
		}
		if !slices.ContainsFunc(c.sinks[caller], func(known sink) bool { return reflect.DeepEqual(known, built) }) {
			c.sinks[caller] = append(c.sinks[caller], built)
			added = true
		}
	}
	return added
}

func (c *collector) addStatement(p *source, call *ast.CallExpr) {
	for _, s := range c.sinksOf(p, call) {
		built, ok := p.resolve(call, s)
		switch {
		case !ok:
			c.skipped++
		case built.caller() == nil:
			if built.rest != unknown {
				built.args = unknown
			}
			c.found = append(c.found, statement{c.files.Position(call.Pos()), text(built.sql), built.args})
		}
	}
}
