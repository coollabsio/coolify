package main

import (
	"cmp"
	"database/sql"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/envvars"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webresource"
)

func init() {
	pages = append(pages, func(app *webauth.App) {
		app.Handle("shared-variables.index", variablesOverview)
		app.Handle("shared-variables.project.index", variableProjects)
		app.Handle("shared-variables.environment.index", variableEnvironments)
		app.Handle("shared-variables.server.index", variableServers)
		for _, scope := range variableScopes {
			app.Handle((&variableOwner{scope: scope}).page(), variableEditor)
			app.Handle("shared-variables."+scope+".store", storeVariable)
			app.Handle("shared-variables."+scope+".dev-view", saveVariableLines)
		}
		app.Handle("shared-variables.variable.values", withVariable("read", func(v *variablePage) (*webauth.Response, error) {
			return v.c.JSON(http.StatusOK, inertia.P("value", v.shown(), "realValue", nil, "isShared", false, "legacyEscapingChangesValue", false))
		}))
		app.Handle("shared-variables.variable.copy", withVariable("read", func(v *variablePage) (*webauth.Response, error) {
			return v.c.JSON(http.StatusOK, inertia.P("value", v.shown()))
		}))
		app.Handle("shared-variables.variable.update", withVariable("write", updateVariable))
		app.Handle("shared-variables.variable.lock", withVariable("write", lockVariable))
		app.Handle("shared-variables.variable.delete", withVariable("write", deleteVariable))
	})
}

var variableScopes = []string{"team", "project", "environment", "server"}

// builtIn are the server variables that Coolify creates. Only the editor of the server shows them.
var builtIn = []string{"COOLIFY_SERVER_UUID", "COOLIFY_SERVER_NAME"}

// variableOwner is a team, project, environment or server with shared variables, in the current team.
type variableOwner struct {
	scope      string
	id         int64
	uuid, name string
	place      *place // for a project or an environment
	access     *webauth.Access
	admin      bool
}

// findVariableOwner finds the owner in the route, or gives a 404.
func findVariableOwner(c *webauth.Context) (*variableOwner, error) {
	o := &variableOwner{scope: "team", id: c.Team.ID, name: c.Team.Name, admin: c.Team.Admin()}
	var err error
	if o.access, err = c.AccessTo(c.Team.ID); err != nil {
		return nil, err
	}
	if uuid := c.Params["server_uuid"]; uuid != "" {
		o.scope, o.uuid = "server", uuid
		err := c.App.DB.QueryRowContext(c, `SELECT id,name FROM servers WHERE team_id=$1 AND uuid=$2 AND deleted_at IS NULL`, c.Team.ID, uuid).Scan(&o.id, &o.name)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, webauth.Missing("Server")
		}
		return o, err
	}
	if c.Params["project_uuid"] == "" {
		return o, nil
	}
	if o.place, err = findPlace(c, false); err != nil {
		return nil, err
	}
	o.scope, o.id, o.uuid, o.name = "project", o.place.project.id, o.place.project.uuid, o.place.project.name
	if e := o.place.environment; e != nil {
		o.scope, o.id, o.uuid, o.name = "environment", e.id, e.uuid, e.name
	}
	return o, nil
}

// reads is viewSharedVariables.
func (o *variableOwner) reads() bool {
	if o.place != nil {
		return o.place.allows("read")
	}
	return o.access.Allows("read", "", "", "")
}

func (o *variableOwner) updates() bool {
	if o.place != nil {
		return o.place.allows("write")
	}
	return o.admin
}

// allows is the policy of a variable of the owner.
func (o *variableOwner) allows(level string) bool {
	if o.place != nil {
		return o.place.allows(level)
	}
	return (level == "read" || o.admin) && o.access.Allows(level, "", "", "")
}

func (o *variableOwner) params() []string {
	switch o.scope {
	case "server":
		return []string{"server_uuid", o.uuid}
	case "team":
		return nil
	}
	return o.place.params()
}

func (o *variableOwner) page() string {
	if o.scope == "team" {
		return "shared-variables.team.index"
	}
	return "shared-variables." + o.scope + ".show"
}

func (o *variableOwner) canvas(c *webauth.Context) string {
	return c.Path("shared-variables."+o.scope+".canvas", o.params()...)
}

func (o *variableOwner) variables(u *apiwrite.Unit) ([]*apiwrite.Record, error) {
	return u.List("shared_environment_variable", "ctid", "type=$1 AND "+o.scope+"_id=$2", o.scope, o.id)
}

// breadcrumbs are the switchers of a project or an environment, or nil.
func (o *variableOwner) breadcrumbs(c *webauth.Context) (inertia.Props, error) {
	switch o.scope {
	case "project":
		return placeBreadcrumbsTo(c, o.place, "shared-variables.project.show")
	case "environment":
		return placeBreadcrumbs(c, o.place)
	}
	return nil, nil
}

func variableSearch(c *webauth.Context) ([]inertia.Props, error) {
	var navigate bool
	if err := c.App.DB.QueryRowContext(c, `SELECT COALESCE(is_wire_navigate_enabled,true) FROM instance_settings WHERE id=0`).Scan(&navigate); err != nil {
		return nil, err
	}
	items := []inertia.Props{}
	for _, link := range [][2]string{{"Overview", "shared-variables.index"}, {"Team", "shared-variables.team.index"}, {"Projects", "shared-variables.project.index"},
		{"Environments", "shared-variables.environment.index"}, {"Servers", "shared-variables.server.index"}} {
		items = append(items, inertia.P("label", link[0], "breadcrumb", "Shared variables", "search_text", link[0]+" Shared variables", "href", c.RouteURL(link[1]), "navigate", navigate))
	}
	return items, nil
}

func renderVariables(c *webauth.Context, component string, props inertia.Props) (*webauth.Response, error) {
	search, err := variableSearch(c)
	if err != nil {
		return nil, err
	}
	return c.Render(component, props.With("searchItems", search))
}

func variableProjects(c *webauth.Context) (*webauth.Response, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	projects, err := teamProjects(c, access, "LOWER(name)")
	if err != nil {
		return nil, err
	}
	counts := map[int64]int64{}
	if err := scan(c, `SELECT project_id,count(*) FROM shared_environment_variables WHERE type='project' AND team_id=$1 AND project_id IS NOT NULL GROUP BY project_id`, func(rows *sql.Rows) error {
		var id, count int64
		err := rows.Scan(&id, &count)
		counts[id] = count
		return err
	}, c.Team.ID); err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, p := range projects {
		if !access.Allows("read", p.uuid, "", "") {
			continue
		}
		icon, err := c.ImageURL(p.icon, "project.icon", "project_uuid", p.uuid)
		if err != nil {
			return nil, err
		}
		out = append(out, inertia.P("uuid", p.uuid, "name", p.name, "description", p.description, "iconUrl", icon, "variables", counts[p.id],
			"url", c.Path("shared-variables.project.show", "project_uuid", p.uuid)))
	}
	return renderVariables(c, "SharedVariables/Projects", inertia.P("title", "Project Variables | Coolify", "projects", out))
}

func variableEnvironments(c *webauth.Context) (*webauth.Response, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	projects, err := teamProjects(c, access, "LOWER(name)")
	if err != nil {
		return nil, err
	}
	if _, err := projectEnvironments(c, access, projects, ""); err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, p := range projects {
		environments := []inertia.Props{}
		for _, e := range p.environments {
			if access.Allows("read", p.uuid, e.uuid, "") {
				environments = append(environments, inertia.P("uuid", e.uuid, "name", e.name, "description", e.description,
					"url", c.Path("shared-variables.environment.show", "project_uuid", p.uuid, "environment_uuid", e.uuid)))
			}
		}
		if len(environments) > 0 {
			out = append(out, inertia.P("uuid", p.uuid, "name", p.name, "description", p.description, "environments", environments))
		}
	}
	return renderVariables(c, "SharedVariables/Environments", inertia.P("title", "Environment Variables | Coolify", "projects", out))
}

func variableServers(c *webauth.Context) (*webauth.Response, error) {
	servers := []inertia.Props{}
	err := scan(c, `SELECT s.uuid,s.name,s.description,s.ip,`+working+` FROM servers s LEFT JOIN server_settings t ON t.server_id=s.id
 WHERE s.team_id=$1 AND s.deleted_at IS NULL ORDER BY s.name`, func(rows *sql.Rows) error {
		var uuid, name string
		var description, ip *string
		var functional bool
		if err := rows.Scan(&uuid, &name, &description, &ip, &functional); err != nil {
			return err
		}
		servers = append(servers, inertia.P("uuid", uuid, "name", name, "description", description, "ip", ip, "functional", functional,
			"url", c.Path("shared-variables.server.show", "server_uuid", uuid)))
		return nil
	}, c.Team.ID)
	if err != nil {
		return nil, err
	}
	return renderVariables(c, "SharedVariables/Servers", inertia.P("title", "Server Variables | Coolify", "servers", servers))
}

// variableEditor lists the variables of one owner. A value is only in the text of the developer view.
func variableEditor(c *webauth.Context) (*webauth.Response, error) {
	if c.Route.Name == "shared-variables.team.index" && opensCanvas(c, "team_variables") {
		return c.Redirect(c.Path("shared-variables.team.canvas")), nil
	}
	o, err := findVariableOwner(c)
	if err != nil {
		var abort *webauth.Abort
		if errors.As(err, &abort) && abort.Status == http.StatusNotFound && c.Params["environment_uuid"] == "" {
			return c.Redirect(c.Path("dashboard")), nil
		}
		return nil, err
	}
	if !o.reads() {
		return nil, webauth.Forbidden
	}
	if o.scope != "team" && opensCanvas(c, o.scope+"_variables") {
		return c.Redirect(o.canvas(c)), nil
	}
	var rows, fixed []inertia.Props
	rows, fixed = []inertia.Props{}, []inertia.Props{}
	created, sorted, lines := []int64{}, []int64{}, []string{}
	err = c.Write(func(u *apiwrite.Unit) error {
		variables, err := o.variables(u)
		if err != nil {
			return err
		}
		for _, v := range variables {
			created = append(created, v.ID())
			if o.scope == "server" && slices.Contains(builtIn, v.Text("key")) {
				fixed = append(fixed, inertia.P("id", v.ID(), "key", v.Get("key"), "value", v.Get("value"), "comment", v.Get("comment")))
			} else {
				rows = append(rows, variableRow(c, o, v))
			}
		}
		slices.SortStableFunc(variables, func(a, b *apiwrite.Record) int { return phpvalue.Compare(a.Text("key"), b.Text("key")) })
		for _, v := range variables {
			sorted = append(sorted, v.ID())
			if o.scope != "server" || !slices.Contains(builtIn, v.Text("key")) {
				lines = append(lines, variableLine(v, o.allows("read:sensitive")))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	heading := o.name
	switch o.scope {
	case "team":
		heading = "Team variables"
	case "environment":
		heading = o.place.project.name + " / " + o.name
	}
	label := apiwrite.Headline(o.scope)
	props := inertia.P("title", label+" Variables | Coolify", "scope", o.scope, "heading", heading, "variablesLabel", label+" shared variables", "canUpdate", o.updates(),
		"variables", rows, "readOnlyVariables", fixed, "positions", inertia.P("creation", created, "alphabetical", sorted), "devView", strings.Join(lines, "\n"),
		"urls", inertia.P("list", c.RouteURL(o.page(), o.params()...), "canvas", o.canvas(c), "store", c.Path("shared-variables."+o.scope+".store", o.params()...),
			"devView", c.Path("shared-variables."+o.scope+".dev-view", o.params()...)))
	breadcrumbs, err := o.breadcrumbs(c)
	if err != nil {
		return nil, err
	}
	if breadcrumbs != nil {
		props = props.With("breadcrumbs", breadcrumbs)
	}
	return renderVariables(c, "SharedVariables/Editor", props)
}

// variableLine is formatEnvVariableForDevView() for a shared variable, which has only the flag literal.
func variableLine(v *apiwrite.Record, visible bool) string {
	key := v.Text("key")
	switch {
	case !visible:
		return key + "=(Hidden, only admins can view)"
	case v.Get("is_shown_once") == true:
		return key + "=(Locked Secret, delete and add again to change)"
	case v.Get("is_multiline") == true:
		return key + "=(Multiline environment variable, edit in normal view)"
	}
	value, ok := envvars.DevViewValue(v.Text("value"))
	if !ok {
		return key + "=(Value cannot be shown in this view, edit in normal view)"
	}
	if v.Get("is_literal") == true {
		return "# coolify: literal\n" + key + "=" + value
	}
	return key + "=" + value
}

func variableRow(c *webauth.Context, o *variableOwner, v *apiwrite.Record) inertia.Props {
	key := v.Text("key")
	link := func(name string) string {
		return c.Path("shared-variables.variable."+name, "variable_id", strconv.FormatInt(v.ID(), 10))
	}
	return inertia.P("id", v.ID(), "key", key, "comment", v.Get("comment"), "isPreview", false, "isMultiline", v.Get("is_multiline") == true,
		"isLiteral", v.Get("is_literal") == true, "isRuntime", true, "isBuildtime", true, "isRequired", false, "isReallyRequired", false,
		"isLocked", v.Get("is_shown_once") == true,
		"isMagic", strings.HasPrefix(key, "SERVICE_FQDN") || strings.HasPrefix(key, "SERVICE_URL") || strings.HasPrefix(key, "SERVICE_NAME"),
		"isRedisCredential", false, "isValueHidden", !o.allows("read:sensitive"), "canUpdate", o.allows("write"), "canDelete", o.allows("write"),
		"composeInfo", nil, "connectLink", c.URL(o.canvas(c))+selectVariable(v.ID()),
		"urls", inertia.P("values", link("values"), "copy", link("copy"), "update", link("update"), "lock", link("lock"), "delete", link("delete"), "useComposeDefault", nil))
}

func selectVariable(id int64) string {
	return "?select=" + url.QueryEscape("variable:"+strconv.FormatInt(id, 10))
}

// textFields refuses a list in a text field, which PHP cannot store.
func textFields(in map[string]any) error {
	for _, field := range []string{"key", "value", "comment", "newLockedValue"} {
		switch in[field].(type) {
		case []any, map[string]any:
			return webauth.Fail(field, "The "+field+" field must be a string.")
		}
	}
	return nil
}

var variableRules = []apiwrite.FieldRules{
	apiwrite.F("key", apiwrite.RulesOf("environmentVariableKeyRules()")...), apiwrite.F("value", "nullable"),
	apiwrite.F("is_multiline", "required", "boolean"), apiwrite.F("is_literal", "required", "boolean"), apiwrite.F("comment", "nullable", "string", "max:256"),
}

func variableInput(in apiwrite.Input) apiwrite.Input {
	in.Set("key", apiwrite.Trim(in.Text("key")))
	for _, field := range []string{"is_multiline", "is_literal"} {
		in.Set(field, in.Boolean(field, false))
	}
	return in
}

// plainText is an exception with a text for the user.
type plainText string

func (t plainText) Error() string { return string(t) }

// createVariable is CreateSharedVariable with the policy `update` on the owner.
func createVariable(u *apiwrite.Unit, c *webauth.Context, o *variableOwner, in apiwrite.Input) error {
	if !o.updates() {
		return webauth.Forbidden
	}
	if o.scope == "server" && slices.Contains(builtIn, in.Text("key")) {
		return plainText("Cannot create predefined variable.")
	}
	taken, err := u.Exists("shared_environment_variables WHERE type=$1 AND "+o.scope+"_id=$2 AND key=$3", o.scope, o.id, in.Text("key"))
	if err != nil {
		return err
	}
	if taken {
		return plainText("Variable already exists.")
	}
	switch in.Get("value").(type) {
	case []any, map[string]any:
		return plainText("openssl_encrypt(): Argument #1 ($data) must be of type string, array given")
	}
	attributes := apiwrite.M("key", in.Get("key"), "value", in.Get("value"), "is_multiline", in.Get("is_multiline"), "is_literal", in.Get("is_literal"),
		"comment", in.Get("comment"), "type", o.scope, "team_id", c.Team.ID)
	attributes.Set(o.scope+"_id", o.id)
	_, err = u.Create("shared_environment_variable", attributes)
	return err
}

func storeVariable(c *webauth.Context) (*webauth.Response, error) {
	o, err := findVariableOwner(c)
	if err != nil {
		return nil, err
	}
	if !o.reads() {
		return nil, webauth.Forbidden
	}
	if err := textFields(c.Input); err != nil {
		return nil, err
	}
	in := variableInput(c.Form())
	if errs := in.Validate(apiwrite.MessagesOf("environmentVariableKeyMessages()"), variableRules...); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	if err := c.Write(func(u *apiwrite.Unit) error { return createVariable(u, c, o, in) }); err != nil {
		text, err := errorText(c, err)
		if err != nil {
			return nil, err
		}
		return webresource.Error(c, webresource.E(text))
	}
	return webresource.Toasts(c, inertia.P("saved", true))
}

// saveVariableLines saves the developer view. A line that is not valid changes nothing.
func saveVariableLines(c *webauth.Context) (*webauth.Response, error) {
	o, err := findVariableOwner(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("variables", "nullable", "string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	var lines []envvars.Line
	if err = webauth.Forbidden; o.updates() {
		lines, err = envvars.ParseFlaggedLines(in.Text("variables"), []string{"literal"}, false)
	}
	parsed, changed := err == nil, false
	if parsed {
		err = c.Write(func(u *apiwrite.Unit) (err error) {
			changed, err = syncVariables(u, c, o, lines)
			return err
		})
	}
	if err != nil {
		var invalid envvars.InvalidText
		if errors.As(err, &invalid) {
			err = plainText(invalid)
		}
		text, err := errorText(c, err)
		if err != nil {
			return nil, err
		}
		return webresource.Toasts(c, inertia.P("saved", parsed), webresource.Toast{Type: "error", Title: "Error", Text: webresource.E(text)})
	}
	if !changed {
		return webresource.Toasts(c, inertia.P("saved", true))
	}
	return webresource.Toasts(c, inertia.P("saved", true), webresource.Toast{Type: "success", Title: "Success", Text: "Environment variables updated."})
}

// syncVariables is SaveSharedVariablesDevView. It leaves the variables that the developer view does not show.
func syncVariables(u *apiwrite.Unit, c *webauth.Context, o *variableOwner, lines []envvars.Line) (changed bool, err error) {
	variables, err := o.variables(u)
	if err != nil {
		return false, err
	}
	protected := func(key string) bool { return o.scope == "server" && slices.Contains(builtIn, key) }
	byKey := map[string]*apiwrite.Record{}
	for _, v := range variables {
		key := v.Text("key")
		if !protected(key) && !slices.ContainsFunc(lines, func(l envvars.Line) bool { return l.Key == key }) {
			if err := u.Delete(v); err != nil {
				return false, err
			}
			changed = true
		} else if byKey[key] == nil {
			byKey[key] = v
		}
	}
	for _, line := range lines {
		if protected(line.Key) {
			continue
		}
		attributes := apiwrite.M("value", line.Value)
		if o.scope == "server" {
			attributes.Set("comment", nil)
			if line.Comment != nil {
				attributes.Set("comment", *line.Comment)
			}
		}
		literal := line.Settings.Get("is_literal")
		if found := byKey[line.Key]; found != nil {
			if found.Get("is_shown_once") == true || found.Get("is_multiline") == true {
				continue
			}
			if _, shown := envvars.DevViewValue(found.Text("value")); !shown {
				continue
			}
			if found.Text("value") == line.Value {
				attributes.Delete("value")
			}
			if literal != nil {
				attributes.Set("is_literal", literal)
			}
			if err := found.Fill(attributes); err != nil {
				return false, err
			}
			if len(found.Dirty()) > 0 {
				changed = true
				if err := u.Save(found); err != nil {
					return false, err
				}
			}
			continue
		}
		key, err := envvars.NormalizedKey(line.Key)
		if err != nil {
			return false, err
		}
		attributes.Set("key", key)
		attributes.Set("is_multiline", false)
		attributes.Set("is_literal", literal == true)
		attributes.Set("type", o.scope)
		attributes.Set("team_id", c.Team.ID)
		attributes.Set(o.scope+"_id", o.id)
		if _, err := u.Create("shared_environment_variable", attributes); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

// variablePage is a request for one shared variable of the current team.
type variablePage struct {
	c      *webauth.Context
	u      *apiwrite.Unit
	record *apiwrite.Record
	owner  *variableOwner
}

// shown is the value for the browser, or nil when it is locked or hidden.
func (v *variablePage) shown() any {
	if !v.owner.allows("read:sensitive") || v.record.Get("is_shown_once") == true {
		return nil
	}
	return v.record.Get("value")
}

func withVariable(level string, handler func(*variablePage) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (response *webauth.Response, err error) {
		err = c.Write(func(u *apiwrite.Unit) error {
			record, err := u.Load("shared_environment_variable", "team_id=$1 AND id=$2", c.Team.ID, c.Params["variable_id"])
			if err != nil {
				return err
			}
			if record == nil {
				return &webauth.Abort{Status: http.StatusNotFound, Message: `No query results for model [App\Models\SharedEnvironmentVariable] ` + c.Params["variable_id"]}
			}
			v := &variablePage{c: c, u: u, record: record, owner: &variableOwner{scope: record.Text("type"), admin: c.Team.Admin()}}
			if v.owner.access, err = c.AccessTo(c.Team.ID); err != nil {
				return err
			}
			query := ""
			switch v.owner.scope {
			case "project":
				query = `SELECT p.team_id,p.uuid,'' FROM projects p WHERE p.id=$1`
			case "environment":
				query = `SELECT p.team_id,p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1`
			}
			if query != "" {
				p := &place{project: &project{}, environment: &environment{}}
				err := u.Tx.QueryRowContext(u.Ctx, query, record.Raw(v.owner.scope+"_id")).Scan(&p.team, &p.project.uuid, &p.environment.uuid)
				if errors.Is(err, sql.ErrNoRows) {
					return webauth.Forbidden
				}
				if err != nil {
					return err
				}
				if p.access, err = c.AccessTo(p.team); err != nil {
					return err
				}
				v.owner.place = p
			}
			if !v.owner.allows(level) {
				return webauth.Forbidden
			}
			response, err = handler(v)
			return err
		})
		var reply *variableReply
		if errors.As(err, &reply) {
			text, err := errorText(c, reply.err)
			if err != nil {
				return nil, err
			}
			return webresource.Toasts(c, inertia.P(reply.field, false), webresource.Toast{Type: "error", Title: "Error", Text: webresource.E(text)})
		}
		return response, err
	}
}

// variableReply rolls back and answers with a toast and {field: false}.
type variableReply struct {
	field string
	err   error
}

func (r *variableReply) Error() string { return r.err.Error() }

func updateVariable(v *variablePage) (*webauth.Response, error) {
	if err := textFields(v.c.Input); err != nil {
		return nil, err
	}
	locked := v.record.Get("is_shown_once") == true
	in := variableInput(v.c.Form())
	in.Set("is_shown_once", in.Boolean("is_shown_once", locked))
	if errs := in.Validate(apiwrite.MessagesOf("environmentVariableKeyMessages()"), variableRules[0], variableRules[1], variableRules[4], variableRules[2], variableRules[3],
		apiwrite.F("is_shown_once", "required", "boolean"), apiwrite.F("newLockedValue", "nullable", "string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	changes := apiwrite.M("key", in.Get("key"))
	if replacement := in.Get("newLockedValue"); !locked {
		changes.Set("value", in.Get("value"))
		changes.Set("is_shown_once", in.Get("is_shown_once"))
	} else if replacement != nil && phpvalue.Filled(apiwrite.String(replacement)) {
		changes.Set("value", replacement)
	}
	for _, field := range []string{"comment", "is_multiline", "is_literal"} {
		changes.Set(field, in.Get(field))
	}
	err := v.record.Fill(changes)
	if err == nil {
		err = v.u.Save(v.record)
	}
	if err != nil {
		return nil, &variableReply{"saved", webauth.Translated(err)}
	}
	return webresource.Toasts(v.c, inertia.P("saved", true), webresource.Toast{Type: "success", Title: "Success", Text: "Environment variable updated."})
}

func lockVariable(v *variablePage) (*webauth.Response, error) {
	if err := v.record.Set("is_shown_once", true); err != nil {
		return nil, err
	}
	if err := v.u.Save(v.record); err != nil {
		return nil, err
	}
	return webresource.Toasts(v.c, nil)
}

func deleteVariable(v *variablePage) (*webauth.Response, error) {
	if err := v.u.Delete(v.record); err != nil {
		return nil, &variableReply{"deleted", webauth.Translated(err)}
	}
	return webresource.Toasts(v.c, inertia.P("deleted", true), webresource.Toast{Type: "success", Title: "Success", Text: "Environment variable deleted successfully."})
}

// sharedReferences finds {{scope.KEY}} in a value, for each scope.
var sharedReferences = func() map[string]*regexp.Regexp {
	out := map[string]*regexp.Regexp{}
	for _, scope := range variableScopes {
		out[scope] = regexp.MustCompile(`\{\{[\s\v]*` + scope + `\.([^\n]+?)[\s\v]*\}\}`)
	}
	return out
}()

func referencedKeys(scope, value string) []string {
	var keys []string
	if !phpvalue.Filled(value) {
		return nil
	}
	for _, match := range sharedReferences[scope].FindAllStringSubmatch(value, -1) {
		if !slices.Contains(keys, match[1]) {
			keys = append(keys, match[1])
		}
	}
	return keys
}

// overviewRow is a shared variable in the overview.
type overviewRow struct {
	key, scope  string
	owner, link any
	resources   int
	updated     time.Time
}

func variablesOverview(c *webauth.Context) (*webauth.Response, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	resources, err := teamResources(c, c.Team.ID, access)
	if err != nil {
		return nil, err
	}
	byKey := map[string]*teamResource{}
	for _, r := range resources {
		byKey[r.key()] = r
	}
	var rows []*overviewRow
	owners, counts, missing := map[string]map[int64]bool{}, map[string]int{}, map[string]bool{}
	err = c.Write(func(u *apiwrite.Unit) error {
		ids := map[string]*overviewRow{}
		found, err := u.Tx.QueryContext(u.Ctx, `SELECT v.id,v.key,v.type,COALESCE(CASE v.type WHEN 'team' THEN v.team_id WHEN 'project' THEN v.project_id WHEN 'environment' THEN v.environment_id ELSE v.server_id END,0),
 v.updated_at,p.uuid,p.name,e.uuid,e.name,q.uuid,q.name,s.uuid,s.name FROM shared_environment_variables v LEFT JOIN projects p ON p.id=v.project_id LEFT JOIN environments e ON e.id=v.environment_id
 LEFT JOIN projects q ON q.id=e.project_id LEFT JOIN servers s ON s.id=v.server_id AND s.deleted_at IS NULL WHERE v.team_id=$1 ORDER BY v.ctid`, c.Team.ID)
		if err != nil {
			return err
		}
		defer found.Close()
		for found.Next() {
			var id, owner int64
			var updated sql.NullTime
			var project, projectName, environment, environmentName, parent, parentName, server, serverName *string
			r := &overviewRow{}
			if err := found.Scan(&id, &r.key, &r.scope, &owner, &updated, &project, &projectName, &environment, &environmentName, &parent, &parentName, &server, &serverName); err != nil {
				return err
			}
			if r.scope == "server" && slices.Contains(builtIn, r.key) {
				continue
			}
			r.updated = updated.Time
			link := func(name string, params ...string) {
				r.link = c.RouteURL("shared-variables."+name+".canvas", params...) + selectVariable(id)
			}
			switch {
			case r.scope == "team":
				r.owner = "Team"
				link("team")
			case r.scope == "project" && project != nil:
				r.owner = *projectName
				link("project", "project_uuid", *project)
			case r.scope == "environment" && environment != nil:
				r.owner = deref(parentName) + " / " + *environmentName
				if parent != nil {
					link("environment", "project_uuid", *parent, "environment_uuid", *environment)
				}
			case r.scope == "server" && server != nil:
				r.owner = *serverName
				link("server", "server_uuid", *server)
			}
			if owners[r.scope] == nil {
				owners[r.scope] = map[int64]bool{}
			}
			owners[r.scope][owner] = true
			counts[r.scope]++
			ids[r.scope+"|"+strconv.FormatInt(owner, 10)+"|"+r.key] = r
			rows = append(rows, r)
		}
		if err := found.Err(); err != nil {
			return err
		}
		variables, err := u.List("environment_variable", "key", `is_preview=false AND resourceable_type||'#'||resourceable_id=ANY($1)`, slices.Collect(maps.Keys(byKey)))
		if err != nil {
			return err
		}
		used := map[string]bool{}
		for _, v := range variables {
			r := byKey[v.Text("resourceable_type")+"#"+strconv.FormatInt(apiwrite.Int(v.Raw("resourceable_id")), 10)]
			value, err := envvars.Value(u, v)
			if err != nil {
				return err
			}
			if value == nil {
				continue
			}
			for _, scope := range variableScopes {
				owner := map[string]string{"team": strconv.FormatInt(c.Team.ID, 10), "project": strconv.FormatInt(r.projectID, 10), "environment": strconv.FormatInt(r.environmentID, 10)}[scope]
				if scope == "server" && r.server != nil {
					owner = strconv.FormatInt(*r.server, 10)
				}
				for _, key := range referencedKeys(scope, *value) {
					reference := scope + "|" + owner + "|" + key
					row := ids[reference]
					if row == nil {
						missing[reference] = true
					} else if pair := reference + "#" + r.uuid; !used[pair] {
						used[pair] = true
						row.resources++
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	scopes := inertia.Props{}
	for _, scope := range variableScopes {
		scopes = scopes.With(scope, inertia.P("variables", counts[scope], "owners", len(owners[scope])))
	}
	now := c.App.Now()
	list := func(limit int, keep func(*overviewRow) bool, compare func(a, b *overviewRow) int) []inertia.Props {
		chosen := []*overviewRow{}
		for _, r := range rows {
			if keep(r) {
				chosen = append(chosen, r)
			}
		}
		slices.SortStableFunc(chosen, func(a, b *overviewRow) int { return cmp.Or(compare(a, b), phpvalue.Compare(a.key, b.key)) })
		out := []inertia.Props{}
		for _, r := range chosen[:min(limit, len(chosen))] {
			var updated any
			if !r.updated.IsZero() {
				updated = phptime.Short(r.updated, now) + " ago"
			}
			out = append(out, inertia.P("key", r.key, "scope", r.scope, "scopeLabel", apiwrite.Headline(r.scope), "owner", r.owner, "link", r.link, "resources", r.resources, "updatedAt", updated))
		}
		return out
	}
	return renderVariables(c, "SharedVariables/Index", inertia.P("title", "Shared Variables | Coolify", "scopes", scopes,
		"recent", list(6, func(*overviewRow) bool { return true }, func(a, b *overviewRow) int { return b.updated.Compare(a.updated) }),
		"used", list(6, func(r *overviewRow) bool { return r.resources > 0 }, func(a, b *overviewRow) int { return b.resources - a.resources }),
		"unused", list(len(rows), func(r *overviewRow) bool { return r.resources == 0 }, func(a, b *overviewRow) int { return 0 }),
		"missing", len(missing),
		"scopeUrls", inertia.P("team", c.Path("shared-variables.team.index"), "project", c.Path("shared-variables.project.index"),
			"environment", c.Path("shared-variables.environment.index"), "server", c.Path("shared-variables.server.index"))))
}

func deref(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
