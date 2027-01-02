package sqlcheck

import (
	"go/ast"
	"go/types"
	"slices"
	"strings"
	"testing"
)

// The packages that open, translate or migrate a database. Only they can use a connection that accepts a string as SQL.
var drivers = []string{"app/internal/database", "app/internal/latetx", "app/internal/runtimestore", "app/internal/schema", "app/internal/schema/baseline", "app/internal/sqltext"}

// The compiler accepts only constants as sqltext.SQL. This test closes the ways around it.
func TestOnlyConstantsBecomeSQL(t *testing.T) {
	c, err := collect()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range c.packages {
		p.calls(func(_ string, call *ast.CallExpr) {
			if len(call.Args) == 1 && p.Types[call.Fun].IsType() && isSQL(p.TypeOf(call)) && !p.fixed(call.Args[0]) && p.path != "app/internal/sqltext" {
				t.Errorf("%s: a conversion to sqltext.SQL accepts any text. Use constants, or add a function to sqltext.", c.files.Position(call.Pos()))
			}
		})
		if slices.Contains(drivers, p.path) {
			continue
		}
		p.calls(func(_ string, call *ast.CallExpr) {
			_, name := p.callee(call)
			function, ok := p.Uses[name].(*types.Func)
			if !ok || !isDriver(function) {
				return
			}
			if query := function.Signature().Params().Len() - 2; query >= len(call.Args) || !p.fixed(call.Args[query]) {
				t.Errorf("%s: %s accepts any text as SQL. Use a *sqltext.DB, or sqltext.On for a connection.", c.files.Position(call.Pos()), function.Name())
			}
		})
		for name, object := range p.Uses {
			if function, ok := object.(*types.Func); ok && slices.Contains([]string{"(*app/internal/sqltext.DB).Raw", "(*database/sql.DB).PrepareContext", "(*database/sql.DB).Prepare",
				"(*database/sql.Tx).PrepareContext", "(*database/sql.Tx).Prepare", "(*database/sql.Conn).PrepareContext"}, function.FullName()) {
				t.Errorf("%s: only the packages that open a database can use %s", c.files.Position(name.Pos()), strings.TrimPrefix(function.FullName(), "app/internal/"))
			}
		}
	}
}

// fixed tells if the text is a constant, or has the type sqltext.SQL, also as string(query).
func (p *source) fixed(e ast.Expr) bool {
	if e = ast.Unparen(e); p.Types[e].Value != nil || isSQL(p.TypeOf(e)) {
		return true
	}
	if call, ok := e.(*ast.CallExpr); ok && len(call.Args) == 1 && p.Types[call.Fun].IsType() {
		return p.fixed(call.Args[0])
	}
	return false
}
