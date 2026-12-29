package projectconfig

import (
	"slices"
	"strings"

	"app/internal/apiwrite"
)

// Environment is a ResolvedEnvironment: the desired state of one environment. Its resources are in the order of their creation.
type Environment struct {
	Name, Branch string
	Resources    []Desired
	moved        []entry
	unmanage     []entry
	imports      []entry
}

// Desired is one resource of the file.
type Desired struct {
	Key   string
	Entry *apiwrite.Map
}

func (d Desired) kind() string { return apiwrite.String(d.Entry.Get("type")) }

func (e *Environment) resource(key string) *Desired {
	i := slices.IndexFunc(e.Resources, func(d Desired) bool { return d.Key == key })
	if i < 0 {
		return nil
	}
	return &e.Resources[i]
}

func (d *Document) withBranch(branch string) (string, bool) {
	for _, name := range d.environments.Keys() {
		if get(d.environments.Get(name), "branch") == branch {
			return name, true
		}
	}
	return "", false
}

// ForBranch is the environment that follows a branch.
func (d *Document) ForBranch(branch string) (*Environment, error) {
	name, found := d.withBranch(branch)
	if !found {
		return nil, Problems{{"environments", `No environment uses branch "` + branch + `". Add it to "environments".`}}
	}
	return d.resolve(name)
}

// ForEnvironment is the environment with a name.
func (d *Document) ForEnvironment(name string) (*Environment, error) {
	if !d.environments.Has(name) {
		return nil, Problems{{"environments", `The file has no environment "` + name + `".`}}
	}
	return d.resolve(name)
}

// ForTemplate uses the environment of the branch, or else the one with the name, or else only the resources.
func (d *Document) ForTemplate(branch, name string) (*Environment, error) {
	if found, ok := d.withBranch(branch); ok {
		name = found
	}
	return d.resolve(name)
}

func (d *Document) resolve(name string) (*Environment, error) {
	environment := d.environments.Get(name)
	var problems Problems
	resources := asMap(d.resources)
	for _, e := range entries(get(environment, "resources")) {
		path := "environments." + name + ".resources." + e.key
		kind := get(e.value, "type")
		switch {
		case !resources.Has(e.key) && kind == nil:
			problems.add(path+".type", `A resource that only this environment has needs a "type".`)
		case !resources.Has(e.key):
			resources.Set(e.key, e.value)
		case kind != nil && kind != get(resources.Get(e.key), "type"):
			problems.add(path+".type", `Change the type in "resources", not in an environment override.`)
		default:
			resources.Set(e.key, mergeResource(resources.Get(e.key), e.value))
		}
	}
	for _, key := range resources.Keys() {
		if get(resources.Get(key), "enabled") == false {
			resources.Delete(key)
			continue
		}
		resource := asMap(resources.Get(key))
		resource.Delete("enabled")
		resources.Set(key, resource)
	}
	imports := entries(get(environment, "import"))
	for _, e := range imports {
		if to := apiwrite.String(get(e.value, "to")); !resources.Has(to) {
			problems.add("environments."+name+".import."+e.key+".to", `"%s" is not a resource of this environment.`, to)
		}
	}
	ordered := order(resources, &problems)
	if len(problems) > 0 {
		return nil, problems
	}
	return &Environment{Name: name, Branch: apiwrite.String(get(environment, "branch")), Resources: ordered, moved: d.moved, unmanage: d.unmanage, imports: imports}, nil
}

// mergeResource merges an override: objects by key, lists replace and null removes. A variable replaces the inherited one.
func mergeResource(base, override any) *apiwrite.Map {
	env := asMap(get(base, "env"))
	changes := asMap(override)
	if changes.Has("env") {
		for _, e := range entries(changes.Get("env")) {
			if e.value == nil {
				env.Delete(e.key)
			} else {
				env.Set(e.key, e.value)
			}
		}
		if changes.Get("env") == nil {
			env = apiwrite.M()
		}
		changes.Delete("env")
	}
	merged := merge(base, changes)
	merged.Delete("env")
	if env.Len() > 0 {
		merged.Set("env", env)
	}
	return merged
}

func merge(base, override any) *apiwrite.Map {
	merged := asMap(base)
	for _, e := range entries(override) {
		switch {
		case e.value == nil:
			merged.Delete(e.key)
		case isMap(e.value) && isMap(merged.Get(e.key)):
			merged.Set(e.key, merge(merged.Get(e.key), e.value))
		default:
			merged.Set(e.key, e.value)
		}
	}
	return merged
}

type need struct{ target, variable string }

// order sorts the resources so that each one comes after the resources that its variables reference.
func order(resources *apiwrite.Map, problems *Problems) []Desired {
	type item struct {
		key   string
		needs []need
	}
	var remaining []item
	for _, key := range resources.Keys() {
		next := item{key: key}
		for _, reference := range references(resources.Get(key)) {
			if !resources.Has(reference.target) {
				problems.add("resources."+key+".env."+reference.variable, `"%s" is not a resource of this environment.`, reference.target)
				continue
			}
			if i := slices.IndexFunc(next.needs, func(n need) bool { return n.target == reference.target }); i >= 0 {
				next.needs[i] = reference
			} else {
				next.needs = append(next.needs, reference)
			}
		}
		remaining = append(remaining, next)
	}
	done := map[string]bool{}
	var ordered []Desired
	for len(remaining) > 0 {
		ready := slices.IndexFunc(remaining, func(i item) bool {
			return !slices.ContainsFunc(i.needs, func(n need) bool { return !done[n.target] })
		})
		if ready < 0 {
			for _, i := range remaining {
				for _, n := range i.needs {
					if !done[n.target] {
						problems.add("resources."+i.key+".env."+n.variable, "This reference is part of a cycle.")
					}
				}
			}
			break
		}
		key := remaining[ready].key
		done[key] = true
		ordered = append(ordered, Desired{key, asMap(resources.Get(key))})
		remaining = slices.Delete(remaining, ready, ready+1)
	}
	return ordered
}

// references are the resources that the variables use. The preview of a variable wins over the variable.
func references(resource any) []need {
	var found []need
	for _, e := range entries(get(resource, "env")) {
		target := ""
		for _, ref := range []any{get(e.value, "ref"), get(e.value, "preview", "ref")} {
			if name, ok := ref.(string); ok && strings.HasPrefix(name, "resource.") {
				target = strings.Split(name, ".")[1]
			}
		}
		if target != "" {
			found = append(found, need{target, e.key})
		}
	}
	return found
}

// DefaultPlacement is where a resource goes when the file names no server.
type DefaultPlacement struct{ Server, Destination string }

func (e *Environment) place(p DefaultPlacement) {
	if p.Server == "" {
		return
	}
	for _, d := range e.Resources {
		if d.Entry.Has("server") {
			continue
		}
		d.Entry.Set("server", p.Server)
		if p.Destination != "" && !d.Entry.Has("destination") {
			d.Entry.Set("destination", p.Destination)
		}
	}
}

// Source is the repository and the credential that a user adds as a template.
type Source struct {
	Repository, Branch string
	Kind, Name         string // The credential, for example "github_app". Both are empty for a public repository.
}

// asTemplate keeps only the resources. An application without a repository builds from the repository of the template.
func (e *Environment) asTemplate(source Source) {
	e.moved, e.unmanage, e.imports = nil, nil, nil
	for _, d := range e.Resources {
		if d.kind() != "application" || get(d.Entry, "build", "pack") == "dockerimage" || get(d.Entry, "source", "repository") != nil {
			continue
		}
		var current []entry
		if value := d.Entry.Get("source"); value != nil {
			current = cast(value)
		}
		merged := apiwrite.M("repository", source.Repository, "branch", source.Branch)
		if branch := get(d.Entry, "source", "branch"); branch != nil {
			merged.Set("branch", branch)
		}
		if source.Kind != "" && !slices.ContainsFunc(credentialKinds, func(kind string) bool { return has(d.Entry.Get("source"), kind) }) {
			merged.Set(source.Kind, source.Name)
		}
		for _, c := range current {
			if !merged.Has(c.key) {
				merged.Set(c.key, c.value)
			}
		}
		d.Entry.Set("source", merged)
	}
}

var credentialKinds = []string{"github_app", "gitlab_app", "gitea_app", "deploy_key"}
