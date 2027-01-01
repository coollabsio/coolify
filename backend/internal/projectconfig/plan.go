package projectconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/envvars"
	"app/internal/export"
	"app/internal/phpvalue"
	"app/models"
)

// Context is an ApplyContext. Call is the request of the actor, or a call without a request in a job.
type Context struct {
	*apiwrite.Call
	Link *Link
	// Actor is false for a push: nobody's rights limit the plan.
	Actor    bool
	Template bool

	values map[int]*apiwrite.Map
	stored []export.Stored
	reader export.Reader
}

// ForActor plans with the rights of the caller.
func ForActor(c *apiwrite.Call, link *Link) *Context {
	return newContext(&Context{Call: c, Link: link, Actor: true})
}

// WithoutActor plans for a push.
func WithoutActor(u *apiwrite.Unit, link *Link) *Context {
	return newContext(&Context{Call: &apiwrite.Call{Unit: u, P: access.Principal{TeamID: link.Team}}, Link: link})
}

func newContext(c *Context) *Context {
	c.reader = export.NewReader(c.Ctx, c.Tx, c.Crypt, config.Get().Paths.Root)
	c.values = map[int]*apiwrite.Map{}
	return c
}

// Change is one planned change. A change of a variable has no values.
type Change struct {
	Kind, Key, Path     string
	Destructive, Secret bool
	From, To            any
}

// Plan is a ConfigPlan.
type Plan struct {
	Changes    []Change
	Errors     Problems
	Warnings   []string
	StateHash  string
	missing    *apiwrite.Map
	RemovesAll bool
}

// Destructive tells whether the plan needs an approval.
func (p *Plan) Destructive() bool {
	return p.RemovesAll || slices.ContainsFunc(p.Changes, func(c Change) bool { return c.Destructive })
}

// View is ConfigPlan::toArray().
func (p *Plan) View() *apiwrite.Map {
	changes := []any{}
	for _, c := range p.Changes {
		if c.Secret {
			c.From, c.To = nil, nil
		}
		changes = append(changes, apiwrite.M("kind", c.Kind, "key", c.Key, "path", c.Path, "destructive", c.Destructive, "secret", c.Secret, "from", c.From, "to", c.To))
	}
	var missing any = []any{}
	if p.missing.Len() > 0 {
		missing = p.missing
	}
	return apiwrite.M("changes", changes, "errors", p.Errors.View(), "warnings", phpvalue.AnyList(p.Warnings), "missing_required", missing,
		"state_hash", p.StateHash, "destructive", p.Destructive(), "removes_all", p.RemovesAll)
}

// managed are the resources with a key, in the order that the plan lists them.
type managed struct {
	keys []string
	at   map[string]int // The position in Context.stored.
}

func (m *managed) has(key string) bool { _, ok := m.at[key]; return ok }

func (m *managed) set(key string, at int) {
	if !m.has(key) {
		m.keys = append(m.keys, key)
	}
	m.at[key] = at
}

func (m *managed) remove(key string) {
	delete(m.at, key)
	m.keys = slices.DeleteFunc(m.keys, func(k string) bool { return k == key })
}

func (c *Context) load() (*managed, error) {
	var err error
	if c.stored, err = c.reader.Resources(c.Link.Environment.ID); err != nil {
		return nil, err
	}
	m := &managed{at: map[string]int{}}
	for i, s := range c.stored {
		if s.Managed() {
			m.set(s.Key(), i)
		}
	}
	slices.Sort(m.keys)
	return m, nil
}

func (c *Context) read(at int) (*apiwrite.Map, error) {
	if value := c.values[at]; value != nil {
		return value, nil
	}
	value, err := c.reader.Read(c.stored[at])
	c.values[at] = value
	return value, err
}

func (c *Context) stateHash(m *managed) (string, error) {
	state := apiwrite.M()
	resources := apiwrite.M()
	for _, key := range m.keys {
		value, err := c.read(m.at[key])
		if err != nil {
			return "", err
		}
		resources.Set(key, value)
	}
	if resources.Len() > 0 {
		state.Set("resources", resources)
	}
	var unkeyed []string
	for _, s := range c.stored {
		if !s.Managed() {
			unkeyed = append(unkeyed, s.UUID())
		}
	}
	if len(unkeyed) > 0 {
		state.Set("unkeyed", phpvalue.AnyList(sortTexts(unkeyed)))
	}
	raw, err := apiwrite.Encode(state)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), err
}

// Plan compares the desired state of the environment with what the database has. It writes nothing.
func (c *Context) Plan(e *Environment) (*Plan, error) {
	known, err := c.load()
	if err != nil {
		return nil, err
	}
	p := &Plan{missing: apiwrite.M(), RemovesAll: len(e.Resources) == 0}
	if c.Template {
		// The keys stay unique. Resources of an earlier link can still use the keys of the file.
		for _, key := range known.keys {
			if e.resource(key) != nil {
				p.Errors.add("resources."+key, `"%s" in this environment already uses this key. Rename the key in the file.`, c.stored[known.at[key]].Name())
			}
		}
		known = &managed{at: map[string]int{}}
	}
	if p.StateHash, err = c.stateHash(known); err != nil {
		return nil, err
	}
	c.moves(e, known, p)
	imported := c.imports(e, known, p)
	for _, one := range e.unmanage {
		if key := apiwrite.String(one.value); known.has(key) {
			p.Changes = append(p.Changes, Change{Kind: "unmanage", Key: key})
			known.remove(key)
		}
	}
	var pending []string
	for _, d := range e.Resources {
		warnings, err := c.resource(d, known, p)
		if err != nil {
			return nil, err
		}
		pending = append(pending, warnings...)
	}
	c.references(e, p)
	for _, key := range known.keys {
		if e.resource(key) == nil {
			p.Changes = append(p.Changes, Change{Kind: "remove", Key: key, Destructive: true, From: c.stored[known.at[key]].Type()})
		}
	}
	if c.Template {
		return p, nil
	}
	var moved []string
	for _, change := range p.Changes {
		if change.Kind == "update" && (change.Path == "server" || change.Path == "destination") && !slices.Contains(moved, change.Key) {
			moved = append(moved, change.Key)
			p.Warnings = append(p.Warnings, `"`+change.Key+`" moves to another server or network. Coolify stops it on the old one and starts it on the new one. Volumes and their data stay on the old server.`)
		}
	}
	for i, s := range c.stored {
		if !s.Managed() && !imported[i] {
			p.Warnings = append(p.Warnings, fmt.Sprintf(`"%s" (%s) is not managed by coolify.json.`, s.Name(), s.Type()))
		}
	}
	p.Warnings = append(p.Warnings, pending...)
	return p, nil
}

func (c *Context) moves(e *Environment, known *managed, p *Plan) {
	for _, one := range e.moved {
		from, to := apiwrite.String(get(one.value, "from")), apiwrite.String(get(one.value, "to"))
		if !known.has(from) {
			continue
		}
		if known.has(to) {
			p.Errors.add("moved."+one.key, `Both "%s" and "%s" exist. Remove one of them first.`, from, to)
			continue
		}
		known.set(to, known.at[from])
		known.remove(from)
		p.Changes = append(p.Changes, Change{Kind: "rename", Key: to, From: from, To: to})
	}
}

func (c *Context) imports(e *Environment, known *managed, p *Plan) map[int]bool {
	imported := map[int]bool{}
	for _, one := range e.imports {
		to, uuid := apiwrite.String(get(one.value, "to")), apiwrite.String(get(one.value, "uuid"))
		path := "environments." + e.Name + ".import." + one.key
		desired := e.resource(to)
		if desired == nil || !export.Known(desired.kind()) {
			continue
		}
		at := slices.IndexFunc(c.stored, func(s export.Stored) bool { return s.Type() == desired.kind() && s.UUID() == uuid })
		switch {
		case at < 0:
			p.Errors.add(path+".uuid", "No %s with this UUID is in this environment.", desired.kind())
		case c.stored[at].Managed() && c.stored[at].Key() == to:
		case c.stored[at].Managed():
			p.Errors.add(path+".uuid", `This resource is already managed as "%s".`, c.stored[at].Key())
		case known.has(to):
			p.Errors.add(path+".to", `"%s" already exists.`, to)
		default:
			known.set(to, at)
			imported[at] = true
			p.Changes = append(p.Changes, Change{Kind: "import", Key: to, To: uuid})
		}
	}
	return imported
}

// resource plans one resource of the file. It gives the warnings that come last in the plan.
func (c *Context) resource(d Desired, known *managed, p *Plan) ([]string, error) {
	kind := d.kind()
	if !export.Known(kind) {
		p.Errors.add("resources."+d.Key+".type", `Coolify cannot manage "%s" resources from coolify.json yet.`, kind)
		return nil, nil
	}
	var current *export.Stored
	at, found := known.at[d.Key]
	if found {
		current = &c.stored[at]
	}
	schema, err := schemaOf(kind)
	if err != nil {
		return nil, err
	}
	unknownKeys(&p.Errors, d.Entry, schema, "resources."+d.Key)
	if err := c.check(d, current, p); err != nil {
		return nil, err
	}
	pending, err := c.pending(d, current)
	if err != nil {
		return nil, err
	}
	missing, err := c.missingRequired(d, current)
	if err != nil {
		return nil, err
	}
	if len(missing) > 0 {
		p.missing.Set(d.Key, phpvalue.AnyList(missing))
	}
	if err := c.sharedReferences(d, current, p); err != nil {
		return nil, err
	}
	if !found {
		p.Changes = append(p.Changes, Change{Kind: "create", Key: d.Key})
		return pending, nil
	}
	if current.Type() != kind {
		p.Changes = append(p.Changes, Change{Kind: "remove", Key: d.Key, Destructive: true, From: current.Type()}, Change{Kind: "create", Key: d.Key, To: kind})
		return pending, nil
	}
	value, err := c.read(at)
	if err != nil {
		return nil, err
	}
	if !d.Entry.Has("storage_backups") {
		value = asMap(value)
		value.Delete("storage_backups")
	}
	desired := canonical(d, current)
	if defaults := export.Volumes(kind); len(defaults) > 0 {
		stored, err := c.reader.Storages(*current)
		if err != nil {
			return nil, err
		}
		withStoredVolumes(desired, value, stored, defaults)
	}
	for _, difference := range between(value, desired) {
		change, err := c.change(kind, d.Key, difference)
		if err != nil {
			return nil, err
		}
		p.Changes = append(p.Changes, change)
	}
	return pending, nil
}

// Only a declared change to a default volume should restart a database.
func withStoredVolumes(desired, current, stored *apiwrite.Map, defaults []string) {
	volumes := asMap(desired.Get("storages"))
	for _, key := range defaults {
		if !stored.Has(key) || volumes.Has(key) && !same(volumes.Get(key), stored.Get(key)) {
			continue
		}
		volumes.Delete(key)
		if entry := get(current, "storages", key); entry != nil {
			volumes.Set(key, entry)
		}
	}
	if volumes.Len() == 0 {
		desired.Delete("storages")
	} else {
		desired.Set("storages", volumes.Sort())
	}
}

var removalIsDestructive = []string{"env", "storages", "files", "scheduled_tasks", "storage_backups"}

func (c *Context) change(kind, key string, d difference) (Change, error) {
	group, _, nested := strings.Cut(d.path, ".")
	change := Change{Kind: "update", Key: key, Path: d.path, Secret: group == "env", From: d.from, To: d.to}
	change.Destructive = d.path == "server" || d.path == "destination" || nested && d.to == nil && slices.Contains(removalIsDestructive, group)
	if !change.Destructive {
		var err error
		if change.Destructive, err = c.losesData(kind, d); err != nil {
			return change, err
		}
	}
	return change, nil
}

// references checks that each resource.<key>.<property> has a value.
func (c *Context) references(e *Environment, p *Plan) {
	for _, d := range e.Resources {
		for _, one := range entries(d.Entry.Get("env")) {
			parts := strings.Split(apiwrite.String(get(one.value, "ref")), ".")
			if parts[0] != "resource" || len(parts) < 3 {
				continue
			}
			target, path := e.resource(parts[1]), "resources."+d.Key+".env."+one.key
			switch {
			case target == nil:
			case target.kind() == "service":
				p.Errors.add(path, "Services have no single address. Reference a service domain with a value instead.")
			case hasNoValue(target, parts[2]):
				p.Errors.add(path, `"%s" has no %s.`, parts[1], parts[2])
			}
		}
	}
}

func hasNoValue(target *Desired, property string) bool {
	if property == "host" {
		return false
	}
	if target.kind() == "application" {
		port, _, _ := strings.Cut(apiwrite.String(get(target.Entry, "ports", "exposes")), ",")
		return property == "port" && !apiwrite.Filled(port)
	}
	return target.kind() == "sqlite"
}

func (c *Context) missingRequired(d Desired, current *export.Stored) ([]string, error) {
	var missing []string
	for _, one := range entries(d.Entry.Get("env")) {
		if get(one.value, "required") != true {
			continue
		}
		if current != nil {
			rows, err := models.List[models.EnvironmentVariable](c.Ctx, "id", "resourceable_type=$1 AND resourceable_id=$2 AND key=$3 AND NOT is_preview", current.Class(), current.ID(), one.key)
			if err != nil {
				return nil, err
			}
			if len(rows) > 0 {
				value, err := envvars.Value(c.Unit, rows[0])
				if err != nil {
					return nil, err
				}
				if value != nil && apiwrite.Filled(*value) {
					continue
				}
			}
		}
		missing = append(missing, one.key)
	}
	return missing, nil
}

type difference struct {
	path     string
	from, to any
}

var unitGroups = []string{"env", "storages", "files", "scheduled_tasks"}

// between is ConfigDiff::between(). Each variable, volume, file and task is one value.
func between(current, desired any) []difference { return walk(current, desired, "") }

func walk(current, desired any, base string) []difference {
	var all []difference
	for _, key := range keysOf(current, desired) {
		from, to := get(current, key), get(desired, key)
		path := join(base, key)
		switch {
		case same(from, to):
		case base == "" && slices.Contains(unitGroups, key):
			for _, unit := range keysOf(from, to) {
				if before, after := get(from, unit), get(to, unit); !same(before, after) {
					all = append(all, difference{path + "." + unit, before, after})
				}
			}
		case isMap(from) && isMap(to):
			all = append(all, walk(from, to, path)...)
		default:
			all = append(all, difference{path, from, to})
		}
	}
	return all
}

func keysOf(values ...any) []string {
	var keys []string
	for _, value := range values {
		for _, e := range entries(value) {
			keys = append(keys, e.key)
		}
	}
	return sortTexts(unique(keys))
}

var schemas = sync.OnceValues(func() (any, error) {
	raw, err := os.ReadFile(filepath.Join(config.Get().Paths.Root, "public", "schemas", "coolify.v1.json"))
	if err != nil {
		return nil, err
	}
	return apiwrite.Decode(raw)
})

func schemaOf(kind string) (any, error) {
	all, err := schemas()
	return get(all, "$defs", kind), err
}

func unknownKeys(p *Problems, value, schema any, path string) {
	if get(schema, "$ref") != nil || !isArray(value) {
		return
	}
	if branches := get(schema, "oneOf"); branches != nil {
		kind := "object"
		if isList(value) {
			kind = "array"
		}
		for _, branch := range entries(branches) {
			if get(branch.value, "type") == kind {
				unknownKeys(p, value, branch.value, path)
				return
			}
		}
		return
	}
	if isList(value) {
		if items := get(schema, "items"); isArray(items) {
			for _, e := range entries(value) {
				unknownKeys(p, e.value, items, path+"."+e.key)
			}
		}
		return
	}
	properties, additional := get(schema, "properties"), get(schema, "additionalProperties")
	for _, e := range entries(value) {
		if known := get(properties, e.key); known != nil {
			unknownKeys(p, e.value, known, path+"."+e.key)
		} else if additional == false {
			p.add(path+"."+e.key, "Unknown key.")
		} else if isArray(additional) {
			unknownKeys(p, e.value, additional, path+"."+e.key)
		}
	}
}
