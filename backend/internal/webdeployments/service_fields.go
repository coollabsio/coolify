package webdeployments

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"app/internal/apiwrite"
	"app/internal/envvars"
	"app/internal/phpvalue"
)

// serviceFieldsJSON lists the settings of Service::extraFields(): the first rule that matches the image of a part gives
// the fields of one group.
//
//go:embed service_fields.json
var serviceFieldsJSON []byte

type fieldRule struct {
	Contains []string `json:"contains"`
	Is       string   `json:"is"`
	Grafana  bool     `json:"grafana"`
	Service  string   `json:"service"`
	// Unresolved keeps the references to magic variables in the values.
	Unresolved bool        `json:"unresolved"`
	Fields     []fieldSpec `json:"fields"`
}

type fieldSpec struct {
	Name  string  `json:"name"`
	Key   *string `json:"key"`
	Value *string `json:"value"`
	// Env lists the variables of the value. The first group that has a variable wins.
	Env      [][]string `json:"env"`
	Default  *string    `json:"default"`
	Optional bool       `json:"optional"`
	Rules    string     `json:"rules"`
	Helper   string     `json:"helper"`
	Password bool       `json:"password"`
	Order    int        `json:"order"`
}

var fieldRules = sync.OnceValues(func() (rules struct{ Applications, Databases []fieldRule }, err error) {
	err = json.Unmarshal(serviceFieldsJSON, &rules)
	return rules, err
})

// serviceField is one field of SaveServiceStack::fields().
type serviceField struct {
	service, key, name, rules, helper string
	value                             *string
	password, locked                  bool
	order                             int
}

func (r fieldRule) matches(image string) bool {
	switch {
	case r.Is != "":
		return image == r.Is
	case r.Grafana:
		return slices.Contains([]string{"grafana/grafana", "grafana/grafana-oss", "grafana/grafana-enterprise"}, withoutRegistry(image))
	case len(r.Contains) == 0:
		return true
	}
	return slices.ContainsFunc(r.Contains, func(part string) bool { return strings.Contains(image, part) })
}

func withoutRegistry(image string) string {
	host, name, found := strings.Cut(image, "/")
	if found && (strings.Contains(host, ".") || host == "localhost") {
		return name
	}
	return image
}

// serviceVariables are the environment variables of a service in the order of the table, as the queries of PHP have none.
type serviceVariables struct {
	unit *apiwrite.Unit
	rows []*apiwrite.Record
}

func (v serviceVariables) first(keys ...string) *apiwrite.Record {
	for _, row := range v.rows {
		if slices.Contains(keys, row.Text("key")) {
			return row
		}
	}
	return nil
}

func (v serviceVariables) value(row *apiwrite.Record) (*string, error) {
	return envvars.Value(v.unit, row)
}

func (v serviceVariables) field(rule fieldRule, spec fieldSpec) (f serviceField, found bool, err error) {
	f = serviceField{service: rule.Service, name: spec.Name, rules: spec.Rules, helper: spec.Helper, value: spec.Value, password: spec.Password, order: spec.Order}
	if f.rules == "" {
		f.rules = "nullable"
	}
	if f.order == 0 && f.password {
		f.order = 1
	}
	var row *apiwrite.Record
	for _, keys := range spec.Env {
		if row = v.first(keys...); row != nil {
			break
		}
	}
	if row == nil && spec.Optional {
		return f, false, nil
	}
	if row != nil {
		f.key = row.Text("key")
		if f.value, err = v.value(row); err != nil {
			return f, false, err
		}
		if f.value == nil {
			f.value = spec.Default
		}
	}
	if spec.Key != nil {
		f.key = *spec.Key
	}
	if rule.Unresolved || f.value == nil || !strings.HasPrefix(*f.value, "$SERVICE_") {
		return f, true, nil
	}
	if target := v.first((*f.value)[1:]); target != nil {
		if apiwrite.Bool(target.Raw("is_shown_once")) {
			f.value, f.locked = nil, true
		} else if f.value, err = v.value(target); err != nil {
			return f, false, err
		}
	}
	return f, true, nil
}

// serviceFields is SaveServiceStack::fields(): the settings that the page of a service shows for its known images.
func serviceFields(u *apiwrite.Unit, service *apiwrite.Record) ([]serviceField, error) {
	rules, err := fieldRules()
	if err != nil {
		return nil, err
	}
	rows, err := u.List("environment_variable", "ctid", "resourceable_type=$1 AND resourceable_id=$2", service.Model.Class, service.ID())
	if err != nil {
		return nil, err
	}
	variables := serviceVariables{u, rows}
	names, groups := []string{}, map[string][]serviceField{}
	for _, kind := range []struct {
		name  string
		rules []fieldRule
	}{{"service_application", rules.Applications}, {"service_database", rules.Databases}} {
		parts, err := u.List(kind.name, "ctid", "service_id=$1", service.ID())
		if err != nil {
			return nil, err
		}
		for _, part := range parts {
			image, _, _ := strings.Cut(part.Text("image"), ":")
			i := slices.IndexFunc(kind.rules, func(rule fieldRule) bool { return rule.matches(image) })
			if image == "" || i < 0 {
				continue
			}
			rule, fields := kind.rules[i], []serviceField{}
			for _, spec := range rule.Fields {
				field, found, err := variables.field(rule, spec)
				if err != nil {
					return nil, err
				}
				if found {
					fields = append(fields, field)
				}
			}
			slices.SortStableFunc(fields, func(a, b serviceField) int { return a.order - b.order })
			if _, known := groups[rule.Service]; !known {
				names = append(names, rule.Service)
			}
			groups[rule.Service] = fields
		}
	}
	all, locked := []serviceField{}, map[string]bool{}
	for _, row := range rows {
		if apiwrite.Bool(row.Raw("is_shown_once")) {
			locked[row.Text("key")] = true
		}
	}
	for _, name := range names {
		for _, field := range groups[name] {
			locked[field.key] = locked[field.key] || field.locked
			// A key of two groups keeps its first position with the last field.
			if i := slices.IndexFunc(all, func(f serviceField) bool { return f.key == field.key }); i >= 0 {
				all[i] = field
			} else {
				all = append(all, field)
			}
		}
	}
	for i := range all {
		all[i].locked = locked[all[i].key]
	}
	return all, nil
}

// saveServiceFields is Service::saveExtraFields().
func saveServiceFields(u *apiwrite.Unit, service *apiwrite.Record, fields []serviceField) error {
	for _, field := range fields {
		rows, err := u.List("environment_variable", "ctid", "resourceable_type=$1 AND resourceable_id=$2 AND key=$3", service.Model.Class, service.ID(), field.key)
		if err != nil {
			return err
		}
		var value any
		if field.value != nil {
			value = *field.value
		}
		if len(rows) > 0 {
			if err := rows[0].Set("value", value); err != nil {
				return err
			}
			if err := u.Save(rows[0]); err != nil {
				return err
			}
			continue
		}
		if _, err := u.Create("environment_variable", apiwrite.M("key", field.key, "value", value, "resourceable_type", service.Model.Class, "resourceable_id", service.ID(), "is_preview", false)); err != nil {
			return err
		}
	}
	return nil
}

// textOrNull is filled($text) ? $text : null.
func textOrNull(text string) any {
	if phpvalue.Filled(text) {
		return text
	}
	return nil
}
