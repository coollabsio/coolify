package teams

import (
	"app/internal/clusternode"
	"database/sql"
	"maps"
	"slices"
	"strconv"
	"strings"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webshell"
)

// level is App\Enums\AccessLevel.
type level struct{ name, value, label, description string }

var (
	levels = []level{
		{"Read", "read", "Read", "See resources, logs, and settings. Secrets stay hidden."},
		{"ReadSensitive", "read:sensitive", "Read secrets", "Also see environment variables and other secrets."},
		{"Deploy", "deploy", "Deploy", "Deploy, start, stop, and restart."},
		{"Write", "write", "Write", "Change settings and create resources."},
		{"Delete", "delete", "Delete", "Delete resources."},
		{"Root", "root", "Full access", "Every level, with no limits."},
	}
	included = map[string][]string{
		"Read": {"Read"}, "ReadSensitive": {"ReadSensitive", "Read"}, "Deploy": {"Deploy", "Read"}, "Write": {"Write", "Deploy", "ReadSensitive", "Read"},
		"Delete": {"Delete", "Read"}, "Root": {"Read", "ReadSensitive", "Deploy", "Write", "Delete", "Root"},
	}
	grantScopes = []string{"team", "project", "environment", "resource", "server"}
)

// grant is App\Services\Access\Grant. uuid is empty for the whole team.
type grant struct {
	scope, uuid string
	levels      []string // values
}

func (g grant) target() string {
	if g.scope == "team" {
		return "team"
	}
	return g.scope + ":" + g.uuid
}

var defaultGrants = []grant{{scope: "team", levels: []string{"read"}}}

// grantsFrom is Grant::listFrom(). It leaves out what is not a grant.
func grantsFrom(stored any) []grant {
	out := []grant{}
	for _, item := range phpvalue.Items(stored) {
		fields, ok := item.(*apiwrite.Map)
		if !ok {
			continue
		}
		g := grant{scope: apiwrite.String(fields.Get("scope")), levels: []string{}}
		if !slices.Contains(grantScopes, g.scope) {
			continue
		}
		if g.scope != "team" {
			if g.uuid, _ = fields.Get("uuid").(string); g.uuid == "" {
				continue
			}
		}
		for _, value := range phpvalue.Items(fields.Get("levels")) {
			text := apiwrite.String(value)
			if slices.ContainsFunc(levels, func(l level) bool { return l.value == text }) && !slices.Contains(g.levels, text) {
				g.levels = append(g.levels, text)
			}
		}
		out = append(out, g)
	}
	return out
}

func storedGrants(raw []byte) (grants []grant, isDefault bool) {
	if raw == nil {
		return defaultGrants, true
	}
	value, err := apiwrite.Decode(raw)
	if err != nil {
		return []grant{}, false
	}
	return grantsFrom(value), value == nil
}

func grantsJSON(grants []grant) []any {
	out := []any{}
	for _, g := range grants {
		var uuid any
		if g.scope != "team" {
			uuid = g.uuid
		}
		values := []any{}
		for _, value := range g.levels {
			values = append(values, value)
		}
		out = append(out, apiwrite.M("scope", g.scope, "uuid", uuid, "levels", values))
	}
	return out
}

// accessSummary is MemberAccess::summary().
func accessSummary(grants []grant, isDefault bool) string {
	if isDefault {
		return "Team-wide read (default)"
	}
	parts, counts := []string{}, map[string]int{}
	for _, g := range grants {
		if len(g.levels) == 0 {
			continue
		}
		counts[g.scope]++
		if g.scope == "team" {
			names := []string{}
			for _, value := range g.levels {
				names = append(names, strings.ToLower(levels[slices.IndexFunc(levels, func(l level) bool { return l.value == value })].label))
			}
			parts = append(parts, "Team: "+strings.Join(names, ", "))
		}
	}
	if len(counts) == 0 {
		return "No access"
	}
	for _, scope := range []string{"project", "environment", "resource"} {
		if n := counts[scope]; n == 1 {
			parts = append(parts, "1 "+scope)
		} else if n > 1 {
			parts = append(parts, strconv.Itoa(n)+" "+scope+"s")
		}
	}
	return strings.Join(parts, " + ")
}

// accessRows is MemberAccess::rowsFrom(): grants with the same levels share one row of the editor.
func accessRows(grants []grant) []inertia.Props {
	type row struct {
		levels, targets []string
	}
	rows := []*row{}
	for _, g := range grants {
		at := slices.IndexFunc(rows, func(r *row) bool { return slices.Equal(r.levels, g.levels) })
		if at < 0 {
			at, rows = len(rows), append(rows, &row{levels: g.levels, targets: []string{}})
		}
		if !slices.Contains(rows[at].targets, g.target()) {
			rows[at].targets = append(rows[at].targets, g.target())
		}
	}
	out := []inertia.Props{}
	for _, r := range rows {
		checked := inertia.Props{}
		for _, l := range levels {
			checked = append(checked, inertia.Prop{Name: l.name, Value: slices.Contains(r.levels, l.value)})
		}
		out = append(out, inertia.P("targets", r.targets, "levels", checked))
	}
	return out
}

type scopeOption struct {
	Value  string `json:"value"`
	Label  string `json:"label"`
	Header bool   `json:"header,omitempty"`
}

// scopeOptions is MemberAccess::scopeOptionsFor(): what a grant in the team can point to.
func scopeOptions(c *webauth.Context, team int64) ([]scopeOption, error) {
	type record struct {
		id, parent int64
		uuid, name string
	}
	read := func(query string, arg any) (list []record, err error) {
		err = webshell.Rows(c, query, func(rows *sql.Rows) error {
			var r record
			err := rows.Scan(&r.id, &r.parent, &r.uuid, &r.name)
			list = append(list, r)
			return err
		}, arg)
		return list, err
	}
	projects, err := read(`SELECT id,0,uuid,name FROM projects WHERE team_id=$1 ORDER BY name`, team)
	if err != nil {
		return nil, err
	}
	paths := map[int64]string{}
	options := []scopeOption{{"__team", "Team", true}, {"team", "Whole team", false}}
	if len(projects) > 0 {
		options = append(options, scopeOption{"__projects", "Projects", true})
	}
	for _, p := range projects {
		paths[p.id] = p.name
		options = append(options, scopeOption{"project:" + p.uuid, p.name, false})
	}
	section := func(records []record, scope, key, title string) {
		list := []scopeOption{}
		for _, r := range records {
			list = append(list, scopeOption{scope + ":" + r.uuid, paths[r.parent] + " / " + r.name, false})
		}
		slices.SortStableFunc(list, func(a, b scopeOption) int { return phpvalue.CompareNatural(a.Label, b.Label) })
		if len(list) > 0 {
			options = append(append(options, scopeOption{key, title, true}), list...)
		}
	}
	environments, err := read(`SELECT id,project_id,uuid,name FROM environments WHERE project_id=ANY($1)`, slices.Collect(maps.Keys(paths)))
	if err != nil {
		return nil, err
	}
	section(environments, "environment", "__environments", "Environments")
	names := map[int64]string{}
	for _, e := range environments {
		names[e.id] = paths[e.parent] + " / " + e.name
	}
	paths = names
	resources := []record{}
	for _, table := range []string{"applications", "services", "standalone_postgresqls", "standalone_mysqls", "standalone_mariadbs", "standalone_mongodbs", "standalone_redis",
		"standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses", "standalone_influxdbs", "standalone_sqlites"} {
		list, err := read(`SELECT id,environment_id,uuid,name FROM `+table+` WHERE deleted_at IS NULL AND environment_id=ANY($1)`, slices.Collect(maps.Keys(paths)))
		if err != nil {
			return nil, err
		}
		resources = append(resources, list...)
	}
	for _, table := range clusternode.GrantTables {
		list, err := read(`SELECT id,environment_id,uuid,name FROM `+table+` r WHERE environment_id=ANY($1)`, slices.Collect(maps.Keys(paths)))
		if err != nil {
			return nil, err
		}
		resources = append(resources, list...)
	}
	section(resources, "resource", "__resources", "Resources")
	return options, nil
}

// targets is MemberAccess::validTargets().
func targets(c *webauth.Context, team int64) ([]string, error) {
	options, err := scopeOptions(c, team)
	out := []string{}
	for _, option := range options {
		if !option.Header {
			out = append(out, option.Value)
		}
	}
	return out, err
}

// validGrants is SaveTeamMemberAccess::validatedGrants(): the grants of the rows of the editor.
func validGrants(c *webauth.Context, team int64, rows any) ([]grant, error) {
	valid, err := targets(c, team)
	if err != nil {
		return nil, err
	}
	keys, values := []string{}, phpvalue.Items(rows)
	if fields, ok := rows.(*apiwrite.Map); ok {
		keys = fields.Keys()
	}
	for i := len(keys); i < len(values); i++ {
		keys = append(keys, strconv.Itoa(i))
	}
	grants, errs := []grant{}, apiwrite.NewErrors()
	for i, value := range values {
		row, _ := value.(*apiwrite.Map)
		chosen, checked, wrong := []string{}, []string{}, false
		if row != nil {
			list := phpvalue.Items(row.Get("targets"))
			if text, ok := row.Get("targets").(string); ok {
				list = []any{text}
			}
			for _, item := range list {
				if _, nested := item.(*apiwrite.Map); nested || item == nil {
					continue
				}
				if _, nested := item.([]any); nested {
					continue
				}
				text := apiwrite.String(item)
				if !slices.Contains(chosen, text) {
					chosen = append(chosen, text)
				}
				wrong = wrong || !slices.Contains(valid, text)
			}
			if marks, ok := row.Get("levels").(*apiwrite.Map); ok {
				for _, l := range levels {
					if apiwrite.Bool(marks.Get(l.name)) {
						checked = append(checked, l.value)
					}
				}
			}
		}
		if len(chosen) == 0 || wrong {
			errs.Add("grants."+keys[i]+".targets", "Choose at least one scope in this team.")
		}
		if len(checked) == 0 {
			errs.Add("grants."+keys[i]+".levels", "Choose at least one level.")
		}
		for _, target := range chosen {
			scope, uuid, _ := strings.Cut(target, ":")
			grants = append(grants, grant{scope, uuid, checked})
		}
	}
	if errs.Any() {
		return nil, webauth.Errors(errs)
	}
	return grants, nil
}

func accessEditor(c *webauth.Context, team int64) (inertia.Props, error) {
	options, err := scopeOptions(c, team)
	if err != nil {
		return nil, err
	}
	list, projects := []inertia.Props{}, []scopeOption{}
	for _, l := range levels {
		list = append(list, inertia.P("name", l.name, "label", l.label, "description", l.description, "includes", included[l.name]))
	}
	for _, option := range options {
		if strings.HasPrefix(option.Value, "project:") {
			projects = append(projects, option)
		}
	}
	preset := func(scope string, values ...string) inertia.Props {
		return accessRows([]grant{{scope, "__project__", values}})[0]
	}
	return inertia.P("isRootTeam", team == 0, "levels", list, "presets", inertia.P("viewer", preset("team", "read"), "developer", preset("project", "write", "deploy"),
		"operator", preset("team", "write", "deploy", "delete"), "full", preset("team", "root")), "scopeOptions", options, "projectOptions", projects), nil
}
