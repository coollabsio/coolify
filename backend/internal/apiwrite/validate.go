package apiwrite

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"app/internal/phpvalue"
)

// FieldRules are the rules of one attribute, in the order of the PHP array.
type FieldRules struct {
	Name  string
	Rules []any
}

// F takes the rules as PHP writes them: "required|string|max:255", or one
// argument for each rule. A regex contains "|", so pass "regex:/.../" on its
// own. Other rules are a RuleFunc (a closure or a class in app/Rules).
func F(name string, rules ...any) FieldRules { return FieldRules{name, rules} }

// RuleFunc is a PHP closure rule. It returns the $fail() messages, which may
// contain :attribute. It runs only for a value that is present and, with
// nullable, not null.
type RuleFunc func(v *Validation, attribute string, value any) []string

// Messages are the custom messages: "name.regex", "items.*.uuid" or "required". "attributes.<name>" gives an attribute
// another name in the messages.
type Messages map[string]string

// APIMessages are the messages of customApiValidator().
func APIMessages(more Messages) Messages {
	out := Messages{"required": "This field is required."}
	for key, text := range more {
		out[key] = text
	}
	return out
}

// Errors is the MessageBag: messages by attribute, in the order they were added.
type Errors struct{ fields *Map }

func (e *Errors) Add(attribute, message string) {
	list, _ := e.fields.Get(attribute).([]string)
	if !slices.Contains(list, message) {
		e.fields.Set(attribute, append(list, message))
	}
}
func (e *Errors) Any() bool                 { return e.fields.Len() > 0 }
func (e *Errors) Has(attribute string) bool { return e.fields.Has(attribute) }

// First is $errors->first(): the first message of the first attribute.
func (e *Errors) First() string {
	for _, key := range e.fields.Keys() {
		return e.fields.Get(key).([]string)[0]
	}
	return ""
}

// Extra adds "This field is not allowed." for each other field of the request.
func (e *Errors) Extra(in Input, allowed ...string) *Errors {
	for _, key := range in.Keys() {
		if !slices.Contains(allowed, key) {
			e.Add(key, "This field is not allowed.")
		}
	}
	return e
}

// NewErrors makes a bag for errors that a handler finds itself.
func NewErrors() *Errors { return &Errors{M()} }

type rule struct {
	name   string // Snake case, as in the message key.
	params []string
	check  RuleFunc
	regex  *Pattern
}

// Validation is one Validator::make() run.
type Validation struct {
	data     *Map
	messages Messages
	errors   *Errors
	order    []string
	rules    map[string][]rule
	wildcard map[string]string // The pattern that gave an attribute.
	excluded []string
}

// Validate runs every rule like Validator::make($request->all(), ...)->errors().
func (in Input) Validate(messages Messages, fields ...FieldRules) *Errors {
	v := &Validation{data: in.Map, messages: messages, errors: NewErrors(), rules: map[string][]rule{}, wildcard: map[string]string{}}
	expanded := map[string][]rule{}
	var later []string
	for _, field := range fields {
		parsed := parseRules(field.Rules)
		if !strings.Contains(field.Name, "*") {
			v.add(field.Name, parsed)
			continue
		}
		// The parser appends the attributes of a wildcard after all others.
		for _, name := range v.expand(field.Name) {
			v.wildcard[name] = field.Name
			if expanded[name] == nil {
				later = append(later, name)
			}
			expanded[name] = append(expanded[name], parsed...)
		}
	}
	for _, name := range later {
		v.add(name, expanded[name])
	}
	for _, attribute := range v.order {
		v.run(attribute)
	}
	return v.errors
}

func (v *Validation) add(name string, rules []rule) {
	if _, ok := v.rules[name]; !ok {
		v.order = append(v.order, name)
	}
	v.rules[name] = append(v.rules[name], rules...)
}

func parseRules(list []any) []rule {
	var out []rule
	for _, item := range list {
		switch r := item.(type) {
		case RuleFunc:
			out = append(out, rule{check: r})
		case func(*Validation, string, any) []string:
			out = append(out, rule{check: r})
		case []any:
			out = append(out, parseRules(r)...)
		case string:
			parts := []string{r}
			if !strings.HasPrefix(r, "regex:") && !strings.HasPrefix(r, "not_regex:") {
				parts = strings.Split(r, "|")
			}
			for _, part := range parts {
				name, param, found := strings.Cut(part, ":")
				parsed := rule{name: name}
				switch {
				case name == "regex" || name == "not_regex":
					parsed.regex = Regex(param)
				case found:
					parsed.params = strings.Split(param, ",")
				}
				if checks[name] == nil && !slices.Contains(modifiers, name) {
					panic(fmt.Sprintf("validation rule %q is not ported: add it to rules.go", name))
				}
				out = append(out, parsed)
			}
		default:
			panic(fmt.Sprintf("invalid validation rule %T", item))
		}
	}
	return out
}

// expand lists the attributes that a wildcard matches. "a.*.b" gives a name for
// each element, also when the element has no b.
func (v *Validation) expand(pattern string) []string {
	names := []string{""}
	parts := strings.Split(pattern, ".")
	for _, part := range parts {
		var next []string
		for _, name := range names {
			prefix := name
			if prefix != "" {
				prefix += "."
			}
			if part != "*" {
				next = append(next, prefix+part)
				continue
			}
			for _, key := range keysOf(v.Value(name)) {
				next = append(next, prefix+key)
			}
		}
		names = next
	}
	if strings.HasSuffix(pattern, "*") {
		// Laravel finds the elements that are not filled arrays first.
		slices.SortStableFunc(names, func(a, b string) int {
			return min(len(keysOf(v.Value(a))), 1) - min(len(keysOf(v.Value(b))), 1)
		})
	}
	return names
}

func keysOf(value any) []string {
	switch v := value.(type) {
	case *Map:
		return v.Keys()
	case []any:
		keys := make([]string, len(v))
		for i := range v {
			keys[i] = strconv.Itoa(i)
		}
		return keys
	}
	return nil
}

func (v *Validation) lookup(path string) (any, bool) {
	if v.data.Has(path) {
		return v.data.Get(path), true
	}
	var value any = v.data
	for part := range strings.SplitSeq(path, ".") {
		switch parent := value.(type) {
		case *Map:
			if !parent.Has(part) {
				return nil, false
			}
			value = parent.Get(part)
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(parent) {
				return nil, false
			}
			value = parent[i]
		default:
			return nil, false
		}
	}
	return value, true
}

// Value returns another field of the request by its dotted path.
func (v *Validation) Value(path string) any { value, _ := v.lookup(path); return value }

func (v *Validation) has(attribute string, names ...string) bool {
	return slices.ContainsFunc(v.rules[attribute], func(r rule) bool { return r.name != "" && slices.Contains(names, r.name) })
}

func (v *Validation) isExcluded(attribute string) bool {
	return slices.ContainsFunc(v.excluded, func(e string) bool { return attribute == e || strings.HasPrefix(attribute, e+".") })
}

func (v *Validation) run(attribute string) {
	if v.isExcluded(attribute) {
		return
	}
	for _, r := range v.rules[attribute] {
		if slices.Contains(modifiers, r.name) {
			continue
		}
		if strings.HasPrefix(r.name, "exclude") {
			if checks[r.name](v, attribute, nil, r) {
				v.excluded = append(v.excluded, attribute)
				return
			}
			continue
		}
		value, present := v.lookup(attribute)
		implicit := slices.Contains(implicitRules, r.name)
		if !implicit {
			text, isText := value.(string)
			if !present || isText && phpvalue.Trim(text) == "" || value == nil && v.has(attribute, "nullable") {
				continue
			}
		}
		if !present && v.has(attribute, "sometimes") {
			continue
		}
		if r.check != nil {
			for _, message := range r.check(v, attribute, value) {
				v.errors.Add(attribute, strings.ReplaceAll(message, ":attribute", v.display(attribute)))
			}
		} else if !checks[r.name](v, attribute, value, r) {
			v.errors.Add(attribute, v.message(attribute, r))
			if implicit {
				return
			}
		}
		if v.errors.Has(attribute) && v.has(attribute, "bail") {
			return
		}
	}
}

// display is the attribute name in a message. Names from a wildcard stay raw, unless "attributes.<wildcard>" gives one.
func (v *Validation) display(attribute string) string {
	if wildcard := v.wildcard[attribute]; wildcard != "" {
		return cmp.Or(v.messages["attributes."+wildcard], attribute)
	}
	if name, ok := v.messages["attributes."+attribute]; ok {
		return name
	}
	return strings.ReplaceAll(snake(attribute), "_", " ")
}

func (v *Validation) message(attribute string, r rule) string {
	text := v.custom(attribute, r.name)
	if text == "" {
		text = defaultMessages[r.name]
		if text == "" {
			kind := "string"
			if v.has(attribute, numericRules...) {
				kind = "numeric"
			} else if v.has(attribute, "array", "list") {
				kind = "array"
			}
			text = defaultMessages[r.name+"."+kind]
		}
	}
	display := v.display(attribute)
	text = strings.NewReplacer(":attribute", display, ":ATTRIBUTE", strings.ToUpper(display), ":Attribute", capital(display)).Replace(text)
	return v.replace(text, r)
}

func capital(s string) string {
	for i, r := range s {
		return string(unicode.ToUpper(r)) + s[i+len(string(r)):]
	}
	return s
}

func (v *Validation) custom(attribute, name string) string {
	for _, key := range []string{attribute + "." + name, name, attribute} {
		if text, ok := v.messages[key]; ok {
			return text
		}
		for source, text := range v.messages {
			if strings.Contains(source, "*") && wildcardMatch(source, key) {
				return text
			}
		}
	}
	return ""
}

func wildcardMatch(pattern, key string) bool {
	want, got := strings.Split(pattern, "."), strings.Split(key, ".")
	return slices.EqualFunc(want, got, func(w, g string) bool { return w == "*" || w == g })
}

func (v *Validation) replace(text string, r rule) string {
	p := r.params
	displays := func(names []string) []string {
		out := make([]string, len(names))
		for i, name := range names {
			out[i] = v.display(name)
		}
		return out
	}
	switch r.name {
	case "min", "max", "size", "max_digits", "min_digits", "digits":
		return strings.NewReplacer(":min", p[0], ":max", p[0], ":size", p[0], ":digits", p[0]).Replace(text)
	case "between", "digits_between":
		return strings.NewReplacer(":min", p[0], ":max", p[1]).Replace(text)
	case "in", "not_in", "starts_with", "ends_with":
		return strings.ReplaceAll(text, ":values", strings.Join(p, ", "))
	case "required_with", "required_with_all", "required_without", "required_without_all":
		return strings.ReplaceAll(text, ":values", strings.Join(displays(p), " / "))
	case "required_unless", "prohibited_unless":
		return strings.NewReplacer(":other", v.display(p[0]), ":values", strings.Join(p[1:], ", ")).Replace(text)
	case "required_if", "prohibited_if":
		value := v.Value(p[0])
		shown := String(value)
		if b, ok := value.(bool); ok {
			shown = strconv.FormatBool(b)
		} else if value == nil {
			shown = "empty"
		} else if shown == "Array" {
			shown = "array"
		}
		return strings.NewReplacer(":other", v.display(p[0]), ":value", shown).Replace(text)
	case "prohibits":
		return strings.ReplaceAll(text, ":other", strings.Join(displays(p), " / "))
	case "same", "different", "confirmed":
		if len(p) > 0 {
			return strings.ReplaceAll(text, ":other", v.display(p[0]))
		}
	}
	return text
}
