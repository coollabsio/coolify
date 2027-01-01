package handoff

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Match GoHandoff::arguments and ::parameters without booting Laravel.
type signature map[string]bool // true for a required parameter

func phpSignatures(t *testing.T) map[string]signature {
	read := func(path string) string {
		b, err := os.ReadFile("../../../app/" + path + ".php")
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	src := read("Queue/GoHandoff")
	imports := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^use (App[\\\w]+)(?: as (\w+))?;`).FindAllStringSubmatch(src, -1) {
		alias := m[2]
		if alias == "" {
			alias = ShortName(m[1])
		}
		imports[alias] = m[1]
	}
	_, list, ok := strings.Cut(src, "public const ALLOWED = [")
	list, _, end := strings.Cut(list, "];")
	if !ok || !end {
		t.Fatal("cannot read GoHandoff::ALLOWED")
	}
	entry := regexp.MustCompile(`^(\w+)::class,$`)
	comments := regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*`)
	param := regexp.MustCompile(`^[\w\s?|\\]*\$(\w+)\s*(=\s*(?:[\w.:-]+|\[\]|'[^']*'))?$`)
	result := map[string]signature{}
	for line := range strings.Lines(list) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		m := entry.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("unparsed ALLOWED entry %q", line)
		}
		class := imports[m[1]]
		if class == "" {
			class = `App\Queue\` + m[1]
		}
		path := strings.ReplaceAll(class[4:], `\`, "/")
		body := comments.ReplaceAllString(read(path), "")
		method := "__construct"
		if strings.HasPrefix(path, "Actions/") {
			method = "handle"
			if regexp.MustCompile(`function\s+asJob\s*\(`).MatchString(body) {
				method = "asJob"
			}
		} else if strings.Contains(body, "use BroadcastsToTeam") && !strings.Contains(body, "function __construct") {
			body = read("Traits/BroadcastsToTeam")
		} else if strings.Contains(body, "extends ProjectConfigNotification") && !strings.Contains(body, "function __construct") {
			body = read("Notifications/ProjectConfig/ProjectConfigNotification")
		}
		sig := signature{}
		result[class] = sig
		if strings.HasPrefix(class, Notifications) {
			sig["notifiable"] = true
			sig["onlyChannel"] = false
		}
		match := regexp.MustCompile(`function\s+` + method + `\s*\(([^()]*)\)`).FindStringSubmatch(body)
		if match == nil {
			if method != "__construct" || strings.Contains(body, method) || strings.Contains(body, " extends ") {
				t.Fatalf("cannot parse %s::%s", class, method)
			}
			continue
		}
		if strings.TrimSpace(match[1]) == "" {
			continue
		}
		for _, p := range strings.Split(strings.TrimSuffix(strings.TrimSpace(match[1]), ","), ",") {
			p = strings.TrimSpace(p)

			fields := param.FindStringSubmatch(p)
			if fields == nil {
				t.Fatalf("%s: unparsed parameter %q", class, p)
			}
			sig[fields[1]] = fields[2] == ""
		}
	}
	return result
}

type site struct {
	file, fn    string
	params      []*ast.Field
	method      bool
	call        *ast.CallExpr
	class, args ast.Expr
	pos         token.Pos
}

type sources struct {
	files  *token.FileSet
	values map[*ast.Object][]ast.Expr
	keys   map[*ast.Object][]ast.Expr
	ends   map[ast.Expr]token.Pos
	calls  map[string][]site
	funcs  map[string]*ast.FuncDecl
	jobs   []site
}

func (s *sources) scan(path string) error {
	f, err := parser.ParseFile(s.files, path, nil, 0)
	if err != nil {
		return err
	}
	path = strings.TrimPrefix(filepath.ToSlash(path), "../../")
	dir := filepath.Dir(path)
	pkg := ""
	for _, imp := range f.Imports {
		if str(imp.Path) == "app/internal/handoff" {
			pkg = "handoff"
			if imp.Name != nil {
				pkg = imp.Name.Name
			}
		}
	}
	for _, decl := range f.Decls {
		at := site{file: path}
		if fn, ok := decl.(*ast.FuncDecl); ok {
			at.fn = fn.Name.Name
			at.params = fn.Type.Params.List
			at.method = fn.Recv != nil
			if at.fn == "modelArgs" || at.fn == "proxyChange" {
				s.funcs[dir+"."+at.fn] = fn
			}
		}
		var scanErr error
		ast.PreorderStack(decl, nil, func(node ast.Node, stack []ast.Node) bool {
			at.pos = node.Pos()
			switch n := node.(type) {
			case *ast.AssignStmt:
				for i, lhs := range n.Lhs {
					switch v := lhs.(type) {
					case *ast.Ident:
						if v.Obj != nil && len(n.Lhs) == len(n.Rhs) {
							s.values[v.Obj] = append(s.values[v.Obj], n.Rhs[i])
						}
					case *ast.IndexExpr:
						if id, ok := v.X.(*ast.Ident); ok && id.Obj != nil {
							s.keys[id.Obj] = append(s.keys[id.Obj], v.Index)
							// A branch that returns cannot affect a later call outside it.
							if block, ok := stack[len(stack)-1].(*ast.BlockStmt); ok && len(block.List) > 0 {
								if _, returns := block.List[len(block.List)-1].(*ast.ReturnStmt); returns {
									s.ends[v.Index] = block.End()
								}
							}
						}
					}
				}
			case *ast.ValueSpec:
				if len(n.Names) == len(n.Values) {
					for i, id := range n.Names {
						s.values[id.Obj] = []ast.Expr{n.Values[i]}
					}
				}
			case *ast.CallExpr:
				name := astName(n.Fun)
				sel, method := n.Fun.(*ast.SelectorExpr)
				// notify.Notify runs a job. Env.Notify sends one.
				if method && name == "Notify" && astName(sel.X) == "notify" {
					return true
				}
				key := helperKey(dir, name, method)
				if key == "" {
					return true
				}
				call := at
				// A named local closure can forward its own parameters.
				for i, ancestor := range stack {
					if fn, ok := ancestor.(*ast.FuncLit); ok && i > 0 {
						if a, ok := stack[i-1].(*ast.AssignStmt); ok && len(a.Lhs) == 1 {
							call.fn = astName(a.Lhs[0])
							call.params = fn.Type.Params.List
						}
					}
				}
				call.call = n
				s.calls[key] = append(s.calls[key], call)
			case *ast.CompositeLit:
				typ := n.Type
				if typ == nil && len(stack) > 0 {
					if _, ok := stack[len(stack)-1].(*ast.KeyValueExpr); ok {
						stack = stack[:len(stack)-1]
					}
				}
				if typ == nil && len(stack) > 0 {
					if outer, ok := stack[len(stack)-1].(*ast.CompositeLit); ok {
						switch group := outer.Type.(type) {
						case *ast.ArrayType:
							typ = group.Elt
						case *ast.MapType:
							typ = group.Value
						}
					}
				}
				if ptr, ok := typ.(*ast.StarExpr); ok {
					typ = ptr.X
				}
				if astName(typ) != "Job" {
					return true
				}
				if id, ok := typ.(*ast.SelectorExpr); ok {
					if pkg == "" || astName(id.X) != pkg {
						return true
					}
				} else if dir != "internal/handoff" && pkg != "." {
					return true
				}
				job := at
				for _, field := range n.Elts {
					kv, ok := field.(*ast.KeyValueExpr)
					if !ok {
						scanErr = fmt.Errorf("%s: unkeyed Job", s.files.Position(n.Pos()))
						return false
					}
					switch astName(kv.Key) {
					case "Class":
						job.class = kv.Value
					case "Args":
						job.args = kv.Value
					}
				}
				s.jobs = append(s.jobs, job)
			}
			return true
		})
		if scanErr != nil {
			return scanErr
		}
	}
	return nil
}

func astName(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.SelectorExpr:
		return v.Sel.Name
	}
	return ""
}

// Resolve literals, local variables, and the small helpers that return a
// class or argument map. An unsupported expression must reach the review list.
func (s *sources) resolve(dir string, e ast.Expr, depth int) []ast.Expr {
	if depth > 16 {
		return nil
	}
	switch v := e.(type) {
	case *ast.BasicLit, *ast.CompositeLit:
		return []ast.Expr{e}
	case *ast.SelectorExpr:
		if astName(v.X) == "handoff" {
			switch v.Sel.Name {
			case "Notifications":
				return literal(Notifications)
			case "Events":
				return literal(Events)
			case "VolumeTransfer":
				return literal(VolumeTransfer)
			}
		}
	case *ast.BinaryExpr:
		if v.Op != token.ADD {
			return nil
		}
		l, r := s.resolve(dir, v.X, depth+1), s.resolve(dir, v.Y, depth+1)
		if len(l) == 1 && len(r) == 1 && str(l[0]) != "" && str(r[0]) != "" {
			return literal(str(l[0]) + str(r[0]))
		}
	case *ast.Ident:
		var out []ast.Expr
		for _, value := range s.values[v.Obj] {
			resolved := s.resolve(dir, value, depth+1)
			if len(resolved) == 0 {
				return nil
			}
			out = append(out, resolved...)
		}
		return out
	case *ast.CallExpr:
		name := astName(v.Fun)
		if id, ok := v.Fun.(*ast.Ident); ok && len(s.values[id.Obj]) == 1 {
			if fn, ok := s.values[id.Obj][0].(*ast.FuncLit); ok && len(fn.Body.List) == 1 {
				if ret, ok := fn.Body.List[0].(*ast.ReturnStmt); ok {
					return ret.Results
				}
			}
		}

		fn := s.funcs[dir+"."+name]
		if fn == nil {
			return nil
		}
		var out []ast.Expr
		for node := range ast.Preorder(fn.Body) {
			if ret, ok := node.(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
				if name == "proxyChange" && str(ret.Results[0]) == "" && isString(ret.Results[0]) {
					continue
				}
				out = append(out, ret.Results[0])
			}
		}
		return out
	}
	return nil
}

func literal(value string) []ast.Expr {
	return []ast.Expr{&ast.BasicLit{Kind: token.STRING, Value: strconv.Quote(value)}}
}
func isString(e ast.Expr) bool { v, ok := e.(*ast.BasicLit); return ok && v.Kind == token.STRING }
func str(e ast.Expr) string {
	if !isString(e) {
		return ""
	}
	v, _ := strconv.Unquote(e.(*ast.BasicLit).Value)
	return v
}

func (s *sources) arguments(dir string, e ast.Expr, depth int) []string {
	if e == nil {
		return []string{}
	}
	if depth > 12 {
		return nil
	}
	keys := []string{}
	if id, ok := e.(*ast.Ident); ok {
		values := s.values[id.Obj]
		if len(values) != 1 {
			return nil
		}
		keys = s.arguments(dir, values[0], depth+1)
		if keys == nil {
			return nil
		}
		for _, k := range s.keys[id.Obj] {
			if end := s.ends[k]; k.Pos() < id.Pos() && (end == 0 || id.Pos() < end) {
				keys = append(keys, str(k))
			}
		}
		return keys
	}
	values := s.resolve(dir, e, 0)
	if len(values) != 1 {
		return nil
	}
	args, ok := values[0].(*ast.CompositeLit)
	if !ok {
		return nil
	}
	for _, elt := range args.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			return nil
		}
		keys = append(keys, str(kv.Key))
	}
	return keys
}

// Use a package-local name except for the three helpers called across packages.
func helperKey(dir, name string, method bool) string {
	key := dir + "." + name
	switch key {
	case "internal/jobs/backups.notify":
		if method {
			return key + "DB"
		}
	case "internal/jobs/servers.due", "internal/scheduler.fromCDN",
		"handlers/api/services.act", "internal/jobs/backups.event", "internal/jobs/backups.notifyIfMissing", "internal/jobs/backups.checkMissing",
		"internal/jobs/hooks.push", "internal/jobs/misc.pushRunnerJob", "internal/jobs/misc.tellTeam",
		"internal/stopping.broadcast", "internal/projectconfig.queuePlan", "internal/projectconfig.notify",
		"internal/deployqueue.hint", "internal/lifecycle.queueDatabase", "internal/lifecycle.queueService",
		"internal/activity.dispatchEvent", "internal/containerstatus.databaseProxy", "internal/jobs/servers.start",
		"internal/operator.pushFor", "internal/scheduler.delayed", "internal/scheduler.job":
	default:
		switch name {
		case "Push", "Notify", "DispatchReserved":
			return name
		}
		return ""
	}
	return key
}

// Only follow known forwarding functions. Bind both arguments at the same
// call, so that one caller cannot supply a missing argument for another.
func (s *sources) expand(at site, check func(site)) bool {
	key := helperKey(filepath.Dir(at.file), at.fn, at.method)
	if key == "" {
		return false
	}
	var params []*ast.Object
	for _, field := range at.params {
		for _, id := range field.Names {
			params = append(params, id.Obj)
		}
	}
	found := false
	for _, caller := range s.calls[key] {
		if len(caller.call.Args) != len(params) || caller.pos == at.pos {
			continue
		}
		for i, obj := range params {
			s.values[obj] = []ast.Expr{caller.call.Args[i]}
		}
		caller.class, caller.args = at.class, at.args
		check(caller)
		for _, obj := range params {
			delete(s.values, obj)
		}
		found = true
	}
	return found
}

func TestJobArguments(t *testing.T) {
	allowed := phpSignatures(t)
	s := sources{
		files:  token.NewFileSet(),
		values: map[*ast.Object][]ast.Expr{},
		keys:   map[*ast.Object][]ast.Expr{},
		ends:   map[ast.Expr]token.Pos{},
		calls:  map[string][]site{},
		funcs:  map[string]*ast.FuncDecl{},
	}
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") {
			return s.scan(path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// These sites consume runtime data or choose keys and classes together.
	// Consume each exception once. A second unknown site or a stale entry fails.
	dynamic := map[string]string{
		"cmd/coolify/worker.go.pushJob":                         "CLI input",
		"internal/activity/run.go.finished":                     "event and parameter from the activity",
		"internal/horizon/payload.go.command":                   "serialized action",
		"internal/horizon/payload.go.object":                    "serialized PHP object",
		"internal/deploy/lifecycle.go.notify":                   "preview and deployment depend on the notification",
		"internal/notify/dispatch.go.fanOut":                    "replays the original notification",
		"internal/notify/dispatch.go.message":                   "each channel builds a different map",
		"internal/projectconfig/apply.go.start":                 "rewrites the action and key after construction",
		"internal/schedule/delivery.go.publish":                 "resource table supplies class and key",
		"internal/schedule/delivery.go.reportMissed:eventArgs":  "event depends on the missed resource",
		"internal/schedule/delivery.go.reportMissed:args":       "notification depends on the missed resource",
		"internal/containerstatus/stopped.go.checkRestartLimit": "reassigns class and map together",
		"internal/operator/seed.go.seedLocalhost":               "iterates over the seeder's job list",
	}
	// Synthetic Go worker jobs have no PHP contract. Never exempt a production
	// class just because its PHP file is absent.
	synthetic := map[string]string{
		"cmd/coolify/nodes_linux_test.go.push":                             "cluster fixture",
		"internal/live/pools_test.go.pushTo":                               "pool fixture",
		"internal/live/pools_test.go.TestHighStartsBeforeDefaultInOnePool": "PoolOrderJob",
		"internal/live/worker_test.go.push":                                "worker fixture",
		"internal/live/worker_test.go.TestActionRunsUnderItsOwnClass":      "StopThing",
	}
	checked := 0
	active := map[token.Pos]bool{}
	var check func(site)
	check = func(at site) {
		dir := filepath.Dir(at.file)
		where := s.files.Position(at.pos)
		if active[at.pos] {
			t.Errorf("%v recursive job helper", where)
			return
		}
		active[at.pos] = true
		defer delete(active, at.pos)
		classes := s.resolve(dir, at.class, 0)
		args := s.arguments(dir, at.args, 0)
		if len(classes) == 0 || args == nil {
			if s.expand(at, check) {
				return
			}
			key := at.file + "." + at.fn
			if key == "internal/schedule/delivery.go.reportMissed" {
				key += ":" + astName(at.args)
			}
			if dynamic[key] == "" {
				t.Errorf("%v unresolved job in %s", where, key)
			}
			delete(dynamic, key)
			return
		}
		for _, c := range classes {
			class := str(c)
			sig, ok := allowed[class]
			if !ok {
				t.Errorf("%v %q is not in GoHandoff::ALLOWED", where, class)
				continue
			}
			seen := map[string]bool{}
			for _, k := range args {
				// Only the Go worker resumes a partially completed PHP chain.
				if at.file == "internal/horizon/restore.go" && class == VolumeTransfer && (k == "starts" || k == "stops") {
					continue
				}
				if _, ok := sig[k]; !ok {
					t.Errorf("%v %s: unknown argument %q", where, class, k)
				}
				seen[k] = true
			}
			for k, required := range sig {
				if required && !seen[k] {
					t.Errorf("%v %s: missing %q", where, class, k)
				}
			}
			checked++
		}
	}
	empty := map[string]int{"command": 4, "object": 2, "notification": 5} // Error returns, never dispatched.
	for _, job := range s.jobs {
		if job.file == "internal/horizon/payload.go" && job.class == nil && job.args == nil && empty[job.fn] > 0 {
			empty[job.fn]--
			continue
		}
		key := job.file + "." + job.fn
		if synthetic[key] != "" {
			delete(synthetic, key)
			continue
		}
		check(job)
	}
	for name, count := range empty {
		if count != 0 {
			t.Errorf("stale zero-value exception in horizon.%s", name)
		}
	}
	for _, list := range []map[string]string{dynamic, synthetic} {
		for key, reason := range list {
			t.Errorf("stale exception %s (%s)", key, reason)
		}
	}
	t.Logf("%d PHP classes, %d Job literals, %d checks", len(allowed), len(s.jobs), checked)
	if len(s.jobs) < 210 || checked < 300 {
		t.Fatal("too few job checks")
	}
}
