package handoff

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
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
	reads  readers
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
	if !strings.HasSuffix(path, "_test.go") {
		s.reads.index(dir, f)
	}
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
		reads:  readers{decls: map[string]ast.Node{}},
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
	s.checkReaders(t, allowed)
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

// Reuse the sender scan. Index declarations by package so a handler, its
// decoder and its argument type can live in three different files.
type readers struct {
	decls         map[string]ast.Node
	regs          []registration
	notifications []*ast.CallExpr
}

type registration struct {
	dir, prefix string
	call        *ast.CallExpr
	loop        *ast.RangeStmt
}

func (r *readers) index(dir string, f *ast.File) {
	live := ""
	for _, imp := range f.Imports {
		if str(imp.Path) == "app/internal/live" {
			live = "live"
			if imp.Name != nil {
				live = imp.Name.Name
			}
		}
	}
	for name, obj := range f.Scope.Objects {
		if decl, ok := obj.Decl.(ast.Node); ok {
			r.decls[dir+"."+name] = decl
		}
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if fn.Recv != nil {
			recv := fn.Recv.List[0].Type
			if ptr, ok := recv.(*ast.StarExpr); ok {
				recv = ptr.X
			}
			r.decls[dir+"."+astName(recv)+"."+fn.Name.Name] = fn
		}
		if live == "" && dir != "internal/notify" {
			continue
		}
		ast.PreorderStack(fn, nil, func(n ast.Node, stack []ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			reg := registration{dir: dir, call: call}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && live != "" && astName(sel.X) == live && strings.HasPrefix(sel.Sel.Name, "Register") {
				reg.prefix = map[string]string{
					"Register":             `App\Jobs\`,
					"RegisterAction":       `App\Actions\`,
					"RegisterQueue":        `App\Queue\`,
					"RegisterEvent":        Events,
					"RegisterNotification": Notifications,
				}[sel.Sel.Name]
			} else if dir == "internal/notify" && astName(call.Fun) == "class" {
				r.notifications = append(r.notifications, call)
				return true
			} else {
				return true
			}
			for _, parent := range stack {
				if loop, ok := parent.(*ast.RangeStmt); ok {
					reg.loop = loop
				}
			}
			r.regs = append(r.regs, reg)
			return true
		})
	}
}

type reader struct {
	*sources
	t          *testing.T
	dir, class string
	sig        signature
	seen       map[ast.Node]bool
	targets    []ast.Expr
}

func (s *sources) checkReaders(t *testing.T, allowed map[string]signature) {
	checked := map[string]bool{}
	for _, reg := range s.reads.regs {
		args := reg.call.Args
		check := func(name, handler ast.Expr) {
			class := reg.prefix + str(name)
			if allowed[class] == nil || str(name) == "" {
				t.Errorf("%v unresolved job handler %q", s.files.Position(name.Pos()), class)
				return
			}
			checked[class] = true
			r := reader{sources: s, t: t, dir: reg.dir, class: class, sig: allowed[class], seen: map[ast.Node]bool{}}
			switch {
			case reg.prefix == Notifications && reg.loop != nil:
				r.dir = "internal/notify"
				r.builder(handler)
				r.handler(args[1])
			case reg.dir == "internal/broadcast" && reg.loop != nil:
				r.builder(handler)
				r.handler(args[1])
			default:
				r.handler(handler)
			}
			for _, opt := range args[2:] {
				r.options(opt)
			}
			// Wait for all callbacks before selecting shared fields.
			for _, typ := range r.targets {
				r.structFields(typ)
			}
		}
		if isString(args[0]) || reg.loop == nil {
			check(args[0], args[1])
			continue
		}
		// Notifications register through notify.class. Broadcast events
		// and the two missing-backup jobs iterate over handler maps.
		table := reg.loop.X
		if call, ok := table.(*ast.CallExpr); ok && astName(call.Fun) == "Classes" && reg.prefix == Notifications {
			for _, builder := range s.reads.notifications {
				check(builder.Args[0], builder.Args[1])
			}
			continue
		}
		if spec, ok := s.reads.decls[reg.dir+"."+astName(table)].(*ast.ValueSpec); ok && len(spec.Values) == 1 {
			table = spec.Values[0]
		}
		lit, ok := table.(*ast.CompositeLit)
		if !ok {
			t.Errorf("%v unresolved registration loop", s.files.Position(table.Pos()))
			continue
		}
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				t.Errorf("%v unresolved registration entry", s.files.Position(elt.Pos()))
				continue
			}
			check(kv.Key, kv.Value)
		}
	}
	for class := range allowed {
		if !checked[class] {
			t.Errorf("%s: no Go argument reader checked", class)
		}
	}
	s.checkWorkerReads(t, allowed)
	t.Logf("%d job handlers checked", len(checked))
}

// Two worker paths need arguments before the registered handler runs.
func (s *sources) checkWorkerReads(t *testing.T, allowed map[string]signature) {
	const task = `App\Jobs\CoolifyTask`
	r := reader{sources: s, t: t, dir: "internal/live", class: task, sig: allowed[task], seen: map[ast.Node]bool{}}
	for n := range ast.Preorder(s.reads.decls["internal/live.queueArgument"]) {
		if call, ok := n.(*ast.CallExpr); ok && astName(call.Fun) == "Unmarshal" {
			r.fields(call.Args[1])
		}
	}
	if len(r.targets) == 0 {
		t.Error("cannot read live.queueArgument")
	}
	for _, typ := range r.targets {
		r.structFields(typ)
	}

	// Horizon restores a notification or joins the steps of a volume
	// transfer. Each switch case selects the job(s) whose map it reads.
	for _, method := range []string{"restore", "volumes"} {
		fn := s.reads.decls["internal/horizon.reader."+method]
		ast.PreorderStack(fn, nil, func(n ast.Node, stack []ast.Node) bool {
			idx, ok := n.(*ast.IndexExpr)
			if !ok {
				return true
			}
			switch astName(idx.X) {
			case "args", "Args", "a":
			default:
				return true
			}
			if assign, ok := stack[len(stack)-1].(*ast.AssignStmt); ok && slices.Contains(assign.Lhs, ast.Expr(idx)) {
				return true
			}
			name := str(idx.Index)
			if method == "volumes" && astName(idx.X) == "args" {
				r.class, r.sig = VolumeTransfer, allowed[VolumeTransfer]
				r.key(idx, name, false)
				return true
			}
			for _, parent := range stack {
				if clause, ok := parent.(*ast.CaseClause); ok {
					for _, expr := range clause.List {
						class := str(expr)
						if method == "restore" {
							class = `App\` + class
						}
						// VolumeCloneJob and HostPathCloneJob share a case.
						// The persistentVolume probe selects which pair is used.
						if _, ok := allowed[class][name]; ok {
							return true
						}
					}
					t.Errorf("%v Horizon reads unknown argument %q in %s", s.files.Position(idx.Pos()), name, str(clause.List[0]))
					return true
				}
			}
			t.Errorf("%v unresolved Horizon argument %q", s.files.Position(idx.Pos()), name)
			return true
		})
	}
}

func (r *reader) fail(at ast.Node, reason string) {
	r.t.Errorf("%v %s: %s", r.files.Position(at.Pos()), r.class, reason)
}

func (r *reader) key(at ast.Node, name string, fold bool) {
	// Horizon restores these extra values from serialized PHP jobs
	// (internal/horizon/restore.go, restore and volumes).
	switch r.class {
	case Notifications + `Application\PreviewApprovalRequired`:
		if name == "commit" {
			return
		}
	case Notifications + `ImageScan\ExploitedProblemFound`:
		if name == "stored" {
			return
		}
	case VolumeTransfer:
		if strings.EqualFold(name, "starts") || strings.EqualFold(name, "stops") {
			return
		}
	}
	for k := range r.sig {
		if name == k || fold && strings.EqualFold(name, k) {
			return
		}
	}
	r.fail(at, fmt.Sprintf("handler reads unknown argument %q", name))
}

func (r *reader) lookup(e ast.Expr) ast.Node {
	if lit, ok := e.(*ast.FuncLit); ok {
		return lit
	}
	name := astName(e)
	if sel, ok := e.(*ast.SelectorExpr); ok {
		if r.dir == "internal/notify" && astName(sel.X) == "notify" {
			return r.reads.decls[r.dir+"."+name]
		}
		recv, ok := sel.X.(*ast.CompositeLit)
		if !ok {
			return nil
		}
		name = astName(recv.Type) + "." + name
	}
	return r.reads.decls[r.dir+"."+name]
}

// Inspect each factory return, without following returns inside callbacks.
func (r *reader) factory(call *ast.CallExpr, visit func(ast.Expr)) {
	fn := r.lookup(call.Fun)
	if id, ok := call.Fun.(*ast.Ident); ok && len(r.values[id.Obj]) == 1 {
		fn = r.values[id.Obj][0]
	}
	found := false
	if fn != nil {
		ast.Inspect(fn, func(n ast.Node) bool {
			if _, lit := n.(*ast.FuncLit); lit && n != fn {
				return false
			}
			if ret, ok := n.(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
				visit(ret.Results[0])
				found = true
				return false
			}
			return true
		})
	}
	if !found {
		r.fail(call, "unresolved factory "+astName(call.Fun))
	}
}

func (r *reader) options(e ast.Expr) {
	if u, ok := e.(*ast.UnaryExpr); ok {
		e = u.X
	}
	switch v := e.(type) {
	case *ast.CompositeLit:
		for _, elt := range v.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				r.fail(elt, "unresolved option")
				continue
			}
			switch astName(kv.Key) {
			case "Failed", "Limits", "Dropped", "Key", "ID":
				r.handler(kv.Value)
			case "Overlap", "Unique":
				r.options(kv.Value)
			}
		}
	case *ast.CallExpr:
		r.factory(v, r.options)
	default:
		r.fail(e, "unresolved job options")
	}
}

// Follow the raw argument by object identity, including failure and lock
// callbacks. A new way to consume the payload must get an explicit check.
func (r *reader) handler(e ast.Expr) {
	if call, ok := e.(*ast.CallExpr); ok {
		r.factory(call, r.handler)
		return
	}
	fn := r.lookup(e)
	var params *ast.FieldList
	var body *ast.BlockStmt
	switch f := fn.(type) {
	case *ast.FuncDecl:
		params, body = f.Type.Params, f.Body
	case *ast.FuncLit:
		params, body = f.Type.Params, f.Body
	default:
		r.fail(e, "unresolved job reader "+astName(e))
		return
	}
	if r.seen[fn] {
		return
	}
	r.seen[fn] = true
	for _, p := range params.List {
		if astName(p.Type) != "RawMessage" {
			continue
		}
		for _, raw := range p.Names {
			if raw.Name != "_" {
				r.trace(body, raw)
			}
		}
		return
	}
	r.fail(e, "no raw argument in "+astName(e))
}

func (r *reader) trace(body *ast.BlockStmt, raw *ast.Ident) {
	ast.PreorderStack(body, nil, func(n ast.Node, stack []ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok || id.Obj != raw.Obj {
			return true
		}
		call, ok := stack[len(stack)-1].(*ast.CallExpr)
		if !ok {
			r.fail(id, "unresolved payload use")
			return true
		}
		sel, _ := call.Fun.(*ast.SelectorExpr)
		switch {
		case sel != nil && astName(sel.X) == "notify" && sel.Sel.Name == "Notify" && r.dir == "internal/notify":
			for _, name := range []string{"Notify", "render", "Notification.fanOut"} {
				r.walkBuilder(r.reads.decls[r.dir+"."+name])
			}
		case sel != nil && astName(sel.X) == "json" && sel.Sel.Name == "Unmarshal":
			r.fields(call.Args[1])
		case sel != nil && astName(sel.X) == "apiwrite" && sel.Sel.Name == "Decode" && r.dir == "internal/jobs/ops":
			// finished passes only the nested event data to its listener.
			found := false
			for n := range ast.Preorder(body) {
				if c, ok := n.(*ast.CallExpr); ok && astName(c.Fun) == "Get" {
					r.key(c, str(c.Args[0]), false)
					found = true
				}
			}
			if !found {
				r.fail(call, "unresolved event data")
			}
		case sel != nil && sel.Sel.Name == "Key":
			r.options(sel.X)
		default:
			r.handler(call.Fun)
		}
		return true
	})
}

func (r *reader) fields(dst ast.Expr) {
	if u, ok := dst.(*ast.UnaryExpr); ok {
		dst = u.X
	}
	var typ ast.Expr
	switch v := dst.(type) {
	case *ast.Ident:
		if v.Obj == nil {
			break
		}
		switch decl := v.Obj.Decl.(type) {
		case *ast.ValueSpec:
			typ = decl.Type
		case *ast.Field:
			typ = decl.Type
		}
		if typ == nil && len(r.values[v.Obj]) == 1 {
			x := r.values[v.Obj][0]
			if u, ok := x.(*ast.UnaryExpr); ok {
				x = u.X
			}
			if lit, ok := x.(*ast.CompositeLit); ok {
				typ = lit.Type
			}
		}
	case *ast.SelectorExpr:
		// deleteResourceJob decodes the embedded deletion a second time.
		if v.Sel.Name == "deletion" {
			typ = v.Sel
		}
	}
	if typ == nil {
		r.fail(dst, "unresolved decode target")
		return
	}
	r.targets = append(r.targets, typ)
}

func jsonName(field *ast.Field, id *ast.Ident) string {
	if field.Tag == nil {
		return id.Name
	}
	tag, _, _ := strings.Cut(reflect.StructTag(str(field.Tag)).Get("json"), ",")
	if tag == "" {
		return id.Name
	}
	return tag
}

func (r *reader) structFields(typ ast.Expr) {
	st, ok := typ.(*ast.StructType)
	if !ok {
		key := r.dir + "." + astName(typ)
		if sel, ok := typ.(*ast.SelectorExpr); ok {
			key = "internal/" + astName(sel.X) + "." + sel.Sel.Name
		}
		if spec, ok := r.reads.decls[key].(*ast.TypeSpec); ok {
			st, _ = spec.Type.(*ast.StructType)
		}
	}
	if st == nil {
		r.fail(typ, "unresolved argument struct "+astName(typ))
		return
	}
	shared := r.dir == "internal/broadcast" && astName(typ) == "arguments" || r.dir == "internal/jobs/misc" && astName(typ) == "cleanupArgs"
	if shared && r.class == `App\Jobs\DockerCleanupJob` {
		// dockerCleanupJob passes the decoded options on to cleanupRun.job.
		r.seen[r.reads.decls[r.dir+".cleanupRun.job"]] = true
	}
	if r.seen[st] {
		return
	}
	r.seen[st] = true
	for _, field := range st.Fields.List {
		if len(field.Names) == 0 {
			r.structFields(field.Type)
		}
		for _, id := range field.Names {
			name := jsonName(field, id)
			if !id.IsExported() || name == "-" {
				continue
			}
			// cloud.read also returns an attempt count. Both callers for
			// the status job discard it. Only ValidateNewCloudServerJob uses it.
			if r.class == `App\Jobs\ServerCloudProviderStatusCheckJob` && astName(typ) == "arguments" && id.Name == "Attempt" {
				continue
			}
			if shared && !r.selects(id.Name) {
				continue
			}
			r.key(id, name, true)
		}
	}
}

func (r *reader) selects(name string) bool {
	for fn := range r.seen {
		for node := range ast.Preorder(fn) {
			if sel, ok := node.(*ast.SelectorExpr); ok && sel.Sel.Name == name && (r.dir != "internal/broadcast" || builderType(sel.X) == "arguments") {
				return true
			}
		}
	}
	return false
}

// Events decode a union of fields. Notifications read a map. Follow the
// builder for each class separately, including its shared helpers.
func (r *reader) builder(e ast.Expr) {
	fn := r.lookup(e)
	switch fn.(type) {
	case *ast.FuncDecl, *ast.FuncLit:
	default:
		r.fail(e, "unresolved builder "+astName(e))
		return
	}
	r.walkBuilder(fn)
}

// Identify receivers by declaration, so the local variable name is immaterial.
func builderType(e ast.Expr) string {
	id, ok := e.(*ast.Ident)
	if !ok || id.Obj == nil {
		return ""
	}
	var typ ast.Expr
	switch d := id.Obj.Decl.(type) {
	case *ast.Field:
		typ = d.Type
	case *ast.AssignStmt:
		if len(d.Rhs) == 1 {
			if u, ok := d.Rhs[0].(*ast.UnaryExpr); ok {
				if lit, ok := u.X.(*ast.CompositeLit); ok {
					typ = lit.Type
				}
			}
		}
	}
	if ptr, ok := typ.(*ast.StarExpr); ok {
		typ = ptr.X
	}
	name := astName(typ)
	if name == "builder" || name == "arguments" {
		return name
	}
	return ""
}

func (r *reader) walkBuilder(fn ast.Node) {
	if fn == nil {
		r.t.Errorf("%s: unresolved builder", r.class)
		return
	}
	if r.seen[fn] {
		return
	}
	r.seen[fn] = true
	for n := range ast.Preorder(fn) {
		switch v := n.(type) {
		case *ast.IndexExpr:
			if astName(v.X) == "args" {
				key := str(v.Index)
				if spec, ok := r.lookup(v.Index).(*ast.ValueSpec); ok && len(spec.Values) == 1 {
					key = str(spec.Values[0])
				}
				r.key(v, key, false)
			}
		case *ast.CallExpr:
			if f, ok := v.Fun.(*ast.SelectorExpr); ok {
				typ := builderType(f.X)
				if typ == "" {
					continue
				}
				switch f.Sel.Name {
				case "data", "given", "moment", "read", "text", "flag", "model", "subject":
					r.key(v, str(v.Args[0]), false)
				case "List", "ListTrashed": // Database queries on the embedded Unit.
				default:
					r.walkBuilder(r.reads.decls[r.dir+"."+typ+"."+f.Sel.Name])
				}
				continue
			}
			for _, arg := range v.Args {
				if builderType(arg) == "" {
					continue
				}
				f := v.Fun
				if generic, ok := f.(*ast.IndexExpr); ok {
					f = generic.X
				}
				switch astName(f) {
				case "arg":
					r.key(v, str(v.Args[1]), false)
				case "make": // render calls the registered builder.
				default:
					r.builder(f)
				}
			}
		}
	}
}
