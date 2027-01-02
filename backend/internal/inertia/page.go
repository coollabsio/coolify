// Package inertia builds the page objects of inertia-laravel 3. The Inertia package of Laravel Go is not used: it adds
// props that the Svelte pages do not have, and it does not send sharedProps.
package inertia

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
)

// Prop is one named prop. The order is the order in the page object.
type Prop struct {
	Name  string
	Value any
}

// Props is an ordered object. Use it for nested objects too, so that a partial reload can ask for "a.b".
type Props []Prop

// P builds Props from name and value pairs.
func P(pairs ...any) Props {
	props := make(Props, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		props = append(props, Prop{pairs[i].(string), pairs[i+1]})
	}
	return props
}

func (p Props) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, prop := range p {
		if i > 0 {
			out.WriteByte(',')
		}
		name, err := json.Marshal(prop.Name)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(prop.Value)
		if err != nil {
			return nil, err
		}
		out.Write(name)
		out.WriteByte(':')
		out.Write(value)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// Get returns the value of a prop, or nil.
func (p Props) Get(name string) any {
	for _, prop := range p {
		if prop.Name == name {
			return prop.Value
		}
	}
	return nil
}

// With replaces or appends a prop.
func (p Props) With(name string, value any) Props { return p.set(Prop{name, value}) }

func (p Props) set(prop Prop) Props {
	for i := range p {
		if p[i].Name == prop.Name {
			p[i] = prop
			return p
		}
	}
	return append(p, prop)
}

// Lazy is a prop that runs only when the client gets it, like a closure in PHP.
type Lazy func() (any, error)

type always struct{ value any }
type optional struct{ load Lazy }
type deferred struct {
	load  Lazy
	group string
}

// Always sends a prop in every partial reload too.
func Always(value any) any { return always{value} }

// Optional sends a prop only when a partial reload names it.
func Optional(load Lazy) any { return optional{load} }

// Defer sends a prop in a second request after the first render.
func Defer(load Lazy, group ...string) any {
	return deferred{load, append(group, "default")[0]}
}

// Page is one response.
type Page struct {
	Component        string
	Shared, Props    Props
	URL, Version     string
	Flash            any
	ClearHistory     bool
	PreserveFragment bool
}

type resolver struct {
	partial      bool
	only, except []string
	deferred     Props
}

func header(r *http.Request, name string) []string {
	var out []string
	for part := range strings.SplitSeq(r.Header.Get(name), ",") {
		if part != "" && part != "0" {
			out = append(out, part)
		}
	}
	return out
}

func within(path, parent string) bool { return path == parent || strings.HasPrefix(path, parent+".") }

func (v *resolver) wanted(path string) bool {
	if v.only != nil && !slices.ContainsFunc(v.only, func(only string) bool { return within(path, only) || strings.HasPrefix(only, path+".") }) {
		return false
	}
	return !slices.ContainsFunc(v.except, func(except string) bool { return within(path, except) })
}

func (v *resolver) resolve(props Props, prefix string, parentResolved bool) (Props, error) {
	out := Props{}
	for _, prop := range props {
		path, value, resolved := prefix+prop.Name, prop.Value, true
		var load Lazy
		_, isAlways := value.(always)
		if v.partial && !isAlways && !parentResolved && !v.wanted(path) {
			continue
		}
		switch p := value.(type) {
		case optional:
			if !v.partial {
				continue
			}
			load = p.load
		case deferred:
			if !v.partial {
				paths, _ := v.deferred.Get(p.group).([]string)
				v.deferred = v.deferred.set(Prop{p.group, append(paths, path)})
				continue
			}
			load = p.load
		case always:
			value = p.value
		case Lazy:
			load = p
		case func() (any, error):
			load = p
		default:
			resolved = parentResolved
		}
		var err error
		if load != nil {
			if value, err = load(); err != nil {
				return nil, err
			}
		}
		if nested, ok := value.(Props); ok {
			if value, err = v.resolve(nested, path+".", resolved); err != nil {
				return nil, err
			}
		}
		out = append(out, Prop{prop.Name, value})
	}
	return out, nil
}

// Resolve runs the props that this request asks for and returns the page object.
func (p Page) Resolve(r *http.Request) (Props, error) {
	v := &resolver{partial: r.Header.Get("X-Inertia-Partial-Component") == p.Component, only: header(r, "X-Inertia-Partial-Data"), except: header(r, "X-Inertia-Partial-Except")}
	props := slices.Clone(p.Shared)
	names := make([]string, 0, len(p.Shared))
	for _, prop := range p.Shared {
		names = append(names, prop.Name)
	}
	for _, prop := range p.Props {
		props = props.set(prop)
	}
	resolved, err := v.resolve(props, "", false)
	if err != nil {
		return nil, err
	}
	page := P("component", p.Component, "props", resolved, "url", p.URL, "version", p.Version)
	if len(names) > 0 {
		page = append(page, Prop{"sharedProps", names})
	}
	if len(v.deferred) > 0 {
		page = append(page, Prop{"deferredProps", v.deferred})
	}
	if p.ClearHistory {
		page = append(page, Prop{"clearHistory", true})
	}
	if p.Flash != nil {
		page = append(page, Prop{"flash", p.Flash})
	}
	if p.PreserveFragment {
		page = append(page, Prop{"preserveFragment", true})
	}
	return page, nil
}
