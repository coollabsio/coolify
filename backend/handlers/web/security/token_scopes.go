package security

import (
	"context"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/clusternode"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
)

// scopeOption is a project, environment, resource or server that a token can be limited to. parents are the scopes that
// already include it.
type scopeOption struct {
	value, label string
	parents      []string
	header       bool
}

func (o scopeOption) props() inertia.Props {
	props := inertia.P("value", o.value, "label", o.label)
	if o.header {
		return props.With("header", true)
	}
	if o.parents != nil {
		return props.With("parents", o.parents)
	}
	return props
}

// resourceTables are AccessResolver::RESOURCE_MODELS, in this order.
var resourceTables = []string{"applications", "services", "standalone_postgresqls", "standalone_mysqls", "standalone_mariadbs", "standalone_mongodbs", "standalone_redis",
	"standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses", "standalone_influxdbs", "standalone_sqlites"}

// scopeOptions is ListApiTokenScopes::handle(). A project or an environment is an option only when the member has a grant
// on all of it, because a token cannot have more access than its owner.
func scopeOptions(c *webauth.Context) ([]scopeOption, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	var out []scopeOption
	add := func(value, label string, options []scopeOption) {
		if len(options) > 0 {
			out = append(append(out, scopeOption{value: "__" + value, label: label, header: true}), options...)
		}
	}
	byLabel := func(options []scopeOption) {
		slices.SortStableFunc(options, func(a, b scopeOption) int { return phpvalue.CompareNatural(a.label, b.label) })
	}

	var options []scopeOption
	err = rows(c, func(columns []string) {
		if uuid := columns[0]; access.Allows("read", uuid, "", "") {
			options = append(options, scopeOption{value: "project:" + uuid, label: columns[1]})
		}
	}, `SELECT uuid,name FROM projects WHERE team_id=$1 ORDER BY name`, c.Team.ID)
	if err != nil {
		return nil, err
	}
	add("projects", "Projects", options)

	options = nil
	err = rows(c, func(columns []string) {
		if project, uuid := columns[0], columns[2]; access.Allows("read", project, uuid, "") {
			options = append(options, scopeOption{value: "environment:" + uuid, label: columns[1] + " / " + columns[3], parents: []string{"project:" + project}})
		}
	}, `SELECT p.uuid,p.name,e.uuid,e.name FROM environments e JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1 ORDER BY e.id`, c.Team.ID)
	if err != nil {
		return nil, err
	}
	byLabel(options)
	add("environments", "Environments", options)

	options = nil
	for _, table := range append(slices.Clone(resourceTables), clusternode.GrantTables...) {
		live := "r.deleted_at IS NULL"
		if slices.Contains(clusternode.GrantTables, table) {
			live = "true"
		}
		err = rows(c, func(columns []string) {
			if project, environment, uuid := columns[0], columns[2], columns[4]; access.Allows("read", project, environment, uuid) {
				options = append(options, scopeOption{value: "resource:" + uuid, label: columns[1] + " / " + columns[3] + " / " + columns[5],
					parents: []string{"project:" + project, "environment:" + environment}})
			}
		}, `SELECT p.uuid,p.name,e.uuid,e.name,r.uuid,r.name FROM `+table+` r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id
 WHERE p.team_id=$1 AND `+live+` ORDER BY r.id`, c.Team.ID)
		if err != nil {
			return nil, err
		}
	}
	byLabel(options)
	add("resources", "Resources", options)

	options = nil
	// A server scope covers endpoints of the team, so only a user with access to the whole team can pick it.
	if access.WholeTeam() {
		err = rows(c, func(columns []string) {
			options = append(options, scopeOption{value: "server:" + columns[0], label: columns[1]})
		}, `SELECT uuid,name FROM servers WHERE team_id=$1 AND deleted_at IS NULL AND COALESCE(server_metadata#>>'{transfer,status}','')<>'transferred' ORDER BY name`, c.Team.ID)
	}
	add("servers", "Servers", options)
	return out, err
}

func rows(c *webauth.Context, each func(columns []string), query string, args ...any) error {
	list, err := c.App.DB.QueryContext(context.Context(c), query, args...)
	if err != nil {
		return err
	}
	defer list.Close()
	names, err := list.Columns()
	if err != nil {
		return err
	}
	columns, targets := make([]string, len(names)), make([]any, len(names))
	for i := range columns {
		targets[i] = &columns[i]
	}
	for list.Next() {
		if err := list.Scan(targets...); err != nil {
			return err
		}
		each(columns)
	}
	return list.Err()
}

func scopeLabels(options []scopeOption) map[string]string {
	labels := map[string]string{}
	for _, option := range options {
		if !option.header {
			labels[option.value] = option.label
		}
	}
	return labels
}

// withoutCovered drops the selected scopes that a selected project or environment already includes.
func withoutCovered(options []scopeOption, selected []string) []string {
	var out []string
	for _, value := range selected {
		at := slices.IndexFunc(options, func(o scopeOption) bool { return o.value == value })
		covered := at >= 0 && slices.ContainsFunc(options[at].parents, func(parent string) bool { return slices.Contains(selected, parent) })
		if !covered && !slices.Contains(out, value) {
			out = append(out, value)
		}
	}
	return out
}

// savedScope is one entry of the scopes column.
type savedScope struct{ kind, uuid string }

func savedScopes(value any) []savedScope {
	list, ok := value.([]any)
	if !ok {
		return nil
	}
	out := []savedScope{}
	for _, item := range list {
		fields, _ := item.(*apiwrite.Map)
		if fields != nil {
			out = append(out, savedScope{apiwrite.String(fields.Get("scope")), apiwrite.String(fields.Get("uuid"))})
		}
	}
	return out
}

func (s savedScope) key() string { return s.kind + ":" + s.uuid }

// known is Grant::fromArray() of a scope below the team.
func (s savedScope) known() bool {
	return slices.Contains([]string{"project", "environment", "resource", "server"}, s.kind) && s.uuid != ""
}

var scopeOrder = map[string]int{"project": 0, "environment": 1, "resource": 2}

// compareScopes is the sortBy() of ApiTokenController::tokenData(). array_search() gives false for a server, and false is
// equal to 0 and less than any other number.
func compareScopes(a, b inertia.Props) int {
	kindA, kindB := a.Get("type").(string), b.Get("type").(string)
	orderA, orderedA := scopeOrder[kindA]
	orderB, orderedB := scopeOrder[kindB]
	if !orderedA || !orderedB {
		orderA, orderB = min(orderA, 1), min(orderB, 1)
	}
	if orderA != orderB {
		return orderA - orderB
	}
	return phpvalue.CompareNatural(a.Get("label").(string), b.Get("label").(string))
}

func lower(parts []string) string { return strings.ToLower(strings.Join(parts, " ")) }
