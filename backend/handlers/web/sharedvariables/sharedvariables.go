// Package sharedvariables has the pages of the shared variables of a team, project, environment or server.
package sharedvariables

import (
	"cmp"
	"database/sql"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/handlers/web/resources"
	"app/internal/apiwrite"
	"app/internal/canvasview"
	"app/internal/envvars"
	"app/internal/inertia"
	"app/internal/phptime"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/remote"
	"app/internal/sharedvariables"
	"app/internal/sqltext"
	"app/internal/teamresources"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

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

func Projects(c *webauth.Context) (*webauth.Response, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	projects, err := places.TeamProjects(c, access, "LOWER(name)")
	if err != nil {
		return nil, err
	}
	counts := map[int64]int64{}
	if err := webshell.Rows(c, `SELECT project_id,count(*) FROM shared_environment_variables WHERE type='project' AND team_id=$1 AND project_id IS NOT NULL GROUP BY project_id`, func(rows *sql.Rows) error {
		var id, count int64
		err := rows.Scan(&id, &count)
		counts[id] = count
		return err
	}, c.Team.ID); err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, p := range projects {
		if !access.Allows("read", p.UUID, "", "") {
			continue
		}
		icon, err := c.ImageURL(p.Icon, "project.icon", "project_uuid", p.UUID)
		if err != nil {
			return nil, err
		}
		out = append(out, inertia.P("uuid", p.UUID, "name", p.Name, "description", p.Description, "iconUrl", icon, "variables", counts[p.ID],
			"url", c.Path("shared-variables.project.show", "project_uuid", p.UUID)))
	}
	return renderVariables(c, "SharedVariables/Projects", inertia.P("title", "Project Variables | Coolify", "projects", out))
}

func Environments(c *webauth.Context) (*webauth.Response, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	projects, err := places.TeamProjects(c, access, "LOWER(name)")
	if err != nil {
		return nil, err
	}
	if _, err := places.LoadEnvironments(c, access, projects, ""); err != nil {
		return nil, err
	}
	out := []inertia.Props{}
	for _, p := range projects {
		environments := []inertia.Props{}
		for _, e := range p.Environments {
			if access.Allows("read", p.UUID, e.UUID, "") {
				environments = append(environments, inertia.P("uuid", e.UUID, "name", e.Name, "description", e.Description,
					"url", c.Path("shared-variables.environment.show", "project_uuid", p.UUID, "environment_uuid", e.UUID)))
			}
		}
		if len(environments) > 0 {
			out = append(out, inertia.P("uuid", p.UUID, "name", p.Name, "description", p.Description, "environments", environments))
		}
	}
	return renderVariables(c, "SharedVariables/Environments", inertia.P("title", "Environment Variables | Coolify", "projects", out))
}

func Servers(c *webauth.Context) (*webauth.Response, error) {
	servers := []inertia.Props{}
	err := webshell.Rows(c, `SELECT s.uuid,s.name,s.description,s.ip,`+remote.FunctionalServer+` FROM servers s LEFT JOIN server_settings t ON t.server_id=s.id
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

// Show lists the variables of one owner. A value is only in the text of the developer view.
func Show(c *webauth.Context) (*webauth.Response, error) {
	if c.Route.Name == "shared-variables.team.index" && canvasview.Opens(c, "team_variables") {
		return c.Redirect(c.Path("shared-variables.team.canvas")), nil
	}
	o, err := sharedvariables.FindOwner(c)
	if err != nil {
		var abort *webauth.Abort
		if errors.As(err, &abort) && abort.Status == http.StatusNotFound && c.Params["environment_uuid"] == "" {
			return c.Redirect(c.Path("dashboard")), nil
		}
		return nil, err
	}
	if !o.Reads() {
		return nil, webauth.Forbidden
	}
	if o.Scope != "team" && canvasview.Opens(c, o.Scope+"_variables") {
		return c.Redirect(o.Canvas(c)), nil
	}
	var rows, fixed []inertia.Props
	rows, fixed = []inertia.Props{}, []inertia.Props{}
	created, sorted, lines := []int64{}, []int64{}, []string{}
	err = c.Write(func(u *apiwrite.Unit) error {
		variables, err := o.Variables(u)
		if err != nil {
			return err
		}
		for _, v := range variables {
			created = append(created, v.ID)
			if o.Scope == "server" && slices.Contains(sharedvariables.BuiltIn, v.Key) {
				fixed = append(fixed, inertia.P("id", v.ID, "key", v.Key, "value", readable(u, v), "comment", v.Comment))
			} else {
				rows = append(rows, variableRow(c, o, v))
			}
		}
		slices.SortStableFunc(variables, func(a, b *models.SharedEnvironmentVariable) int { return phpvalue.Compare(a.Key, b.Key) })
		for _, v := range variables {
			sorted = append(sorted, v.ID)
			if o.Scope != "server" || !slices.Contains(sharedvariables.BuiltIn, v.Key) {
				lines = append(lines, variableLine(u, v, o.Allows("read:sensitive")))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	heading := o.Name
	switch o.Scope {
	case "team":
		heading = "Team variables"
	case "environment":
		heading = o.Place.Project.Name + " / " + o.Name
	}
	label := apiwrite.Headline(o.Scope)
	props := inertia.P("title", label+" Variables | Coolify", "scope", o.Scope, "heading", heading, "variablesLabel", label+" shared variables", "canUpdate", o.Updates(),
		"variables", rows, "readOnlyVariables", fixed, "positions", inertia.P("creation", created, "alphabetical", sorted), "devView", strings.Join(lines, "\n"),
		"urls", inertia.P("list", c.RouteURL(o.Page(), o.Params()...), "canvas", o.Canvas(c), "store", c.Path("shared-variables."+o.Scope+".store", o.Params()...),
			"devView", c.Path("shared-variables."+o.Scope+".dev-view", o.Params()...)))
	breadcrumbs, err := o.Breadcrumbs(c)
	if err != nil {
		return nil, err
	}
	if breadcrumbs != nil {
		props = props.With("breadcrumbs", breadcrumbs)
	}
	return renderVariables(c, "SharedVariables/Editor", props)
}

// variableLine is formatEnvVariableForDevView() for a shared variable, which has only the flag literal.
func variableLine(u *apiwrite.Unit, v *models.SharedEnvironmentVariable, visible bool) string {
	switch {
	case !visible:
		return v.Key + "=(Hidden, only admins can view)"
	case v.IsShownOnce:
		return v.Key + "=(Locked Secret, delete and add again to change)"
	case v.IsMultiline:
		return v.Key + "=(Multiline environment variable, edit in normal view)"
	}
	value, ok := envvars.DevViewValue(v.Value.Text(u.Crypt))
	if !ok {
		return v.Key + "=(Value cannot be shown in this view, edit in normal view)"
	}
	if v.IsLiteral {
		return "# coolify: literal\n" + v.Key + "=" + value
	}
	return v.Key + "=" + value
}

func variableRow(c *webauth.Context, o *sharedvariables.Owner, v *models.SharedEnvironmentVariable) inertia.Props {
	link := func(name string) string {
		return c.Path("shared-variables.variable."+name, "variable_id", strconv.FormatInt(v.ID, 10))
	}
	return inertia.P("id", v.ID, "key", v.Key, "comment", v.Comment, "isPreview", false, "isMultiline", v.IsMultiline,
		"isLiteral", v.IsLiteral, "isRuntime", true, "isBuildtime", true, "isRequired", false, "isReallyRequired", false,
		"isLocked", v.IsShownOnce,
		"isMagic", strings.HasPrefix(v.Key, "SERVICE_FQDN") || strings.HasPrefix(v.Key, "SERVICE_URL") || strings.HasPrefix(v.Key, "SERVICE_NAME"),
		"isRedisCredential", false, "isValueHidden", !o.Allows("read:sensitive"), "canUpdate", o.Allows("write"), "canDelete", o.Allows("write"),
		"composeInfo", nil, "connectLink", c.URL(o.Canvas(c))+selectVariable(v.ID),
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
	in.Set("key", phpvalue.StrTrim(in.Text("key")))
	for _, field := range []string{"is_multiline", "is_literal"} {
		in.Set(field, in.Boolean(field, false))
	}
	return in
}

// createVariable is CreateSharedVariable with the policy `update` on the owner.
func createVariable(u *apiwrite.Unit, c *webauth.Context, o *sharedvariables.Owner, in apiwrite.Input) error {
	if !o.Updates() {
		return webauth.Forbidden
	}
	if o.Scope == "server" && slices.Contains(sharedvariables.BuiltIn, in.Text("key")) {
		return webauth.Refusal("Cannot create predefined variable.")
	}
	taken, err := models.Exists[models.SharedEnvironmentVariable](u.Ctx, "type=$1 AND "+sqltext.Name(o.Scope)+"_id=$2 AND key=$3", o.Scope, o.ID, in.Text("key"))
	if err != nil {
		return err
	}
	if taken {
		return webauth.Refusal("Variable already exists.")
	}
	switch in.Get("value").(type) {
	case []any, map[string]any:
		return webauth.Refusal("openssl_encrypt(): Argument #1 ($data) must be of type string, array given")
	}
	attributes := apiwrite.M("key", in.Get("key"), "value", in.Get("value"), "is_multiline", in.Get("is_multiline"), "is_literal", in.Get("is_literal"),
		"comment", in.Get("comment"), "type", o.Scope, "team_id", c.Team.ID)
	attributes.Set(o.Scope+"_id", o.ID)
	_, err = models.Create[models.SharedEnvironmentVariable](u.Ctx, attributes)
	return err
}

func Store(c *webauth.Context) (*webauth.Response, error) {
	o, err := sharedvariables.FindOwner(c)
	if err != nil {
		return nil, err
	}
	if !o.Reads() {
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
		text, err := webshell.ErrorText(c, err)
		if err != nil {
			return nil, err
		}
		return resources.Error(c, phpvalue.EscapeHTML(text))
	}
	return resources.Toasts(c, inertia.P("saved", true))
}

// SaveLines saves the developer view. A line that is not valid changes nothing.
func SaveLines(c *webauth.Context) (*webauth.Response, error) {
	o, err := sharedvariables.FindOwner(c)
	if err != nil {
		return nil, err
	}
	in := c.Form()
	if errs := in.Validate(nil, apiwrite.F("variables", "nullable", "string")); errs.Any() {
		return nil, webauth.Errors(errs)
	}
	var lines []envvars.Line
	if err = webauth.Forbidden; o.Updates() {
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
			err = webauth.Refusal(invalid)
		}
		text, err := webshell.ErrorText(c, err)
		if err != nil {
			return nil, err
		}
		return resources.Toasts(c, inertia.P("saved", parsed), resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(text)})
	}
	if !changed {
		return resources.Toasts(c, inertia.P("saved", true))
	}
	return resources.Toasts(c, inertia.P("saved", true), resources.Toast{Type: "success", Title: "Success", Text: "Environment variables updated."})
}

// syncVariables is SaveSharedVariablesDevView. It leaves the variables that the developer view does not show.
func syncVariables(u *apiwrite.Unit, c *webauth.Context, o *sharedvariables.Owner, lines []envvars.Line) (changed bool, err error) {
	variables, err := o.Variables(u)
	if err != nil {
		return false, err
	}
	protected := func(key string) bool { return o.Scope == "server" && slices.Contains(sharedvariables.BuiltIn, key) }
	byKey := map[string]*models.SharedEnvironmentVariable{}
	for _, v := range variables {
		if !protected(v.Key) && !slices.ContainsFunc(lines, func(l envvars.Line) bool { return l.Key == v.Key }) {
			if err := models.Delete(u.Ctx, v); err != nil {
				return false, err
			}
			changed = true
		} else if byKey[v.Key] == nil {
			byKey[v.Key] = v
		}
	}
	for _, line := range lines {
		if protected(line.Key) {
			continue
		}
		attributes := apiwrite.M("value", line.Value)
		if o.Scope == "server" {
			attributes.Set("comment", nil)
			if line.Comment != nil {
				attributes.Set("comment", *line.Comment)
			}
		}
		literal := line.Settings.Get("is_literal")
		if found := byKey[line.Key]; found != nil {
			if found.IsShownOnce || found.IsMultiline {
				continue
			}
			value := found.Value.Text(u.Crypt)
			if _, shown := envvars.DevViewValue(value); !shown {
				continue
			}
			if value == line.Value {
				attributes.Delete("value")
			}
			if literal != nil {
				attributes.Set("is_literal", literal)
			}
			rec, err := models.Record(u.Ctx, found)
			if err != nil {
				return false, err
			}
			if err := rec.Fill(attributes); err != nil {
				return false, err
			}
			if len(rec.Dirty()) > 0 {
				changed = true
				if err := u.Save(rec); err != nil {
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
		attributes.Set("type", o.Scope)
		attributes.Set("team_id", c.Team.ID)
		attributes.Set(o.Scope+"_id", o.ID)
		if _, err := models.Create[models.SharedEnvironmentVariable](u.Ctx, attributes); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

// variablePage is a request for one shared variable of the current team.
type variablePage struct {
	c        *webauth.Context
	u        *apiwrite.Unit
	variable *models.SharedEnvironmentVariable
	owner    *sharedvariables.Owner
}

// shown is the value for the browser, or nil when it is locked or hidden.
func (v *variablePage) shown() any {
	if !v.owner.Allows("read:sensitive") || v.variable.IsShownOnce {
		return nil
	}
	return readable(v.u, v.variable)
}

// readable is the value, or nil when it cannot be decrypted.
func readable(u *apiwrite.Unit, v *models.SharedEnvironmentVariable) any {
	value, err := v.Value.Open(u.Crypt)
	if err != nil {
		return nil
	}
	return value
}

func WithVariable(level string, handler func(*variablePage) (*webauth.Response, error)) webauth.Handler {
	return func(c *webauth.Context) (response *webauth.Response, err error) {
		err = c.Write(func(u *apiwrite.Unit) error {
			variable, err := models.LoadOwned[models.SharedEnvironmentVariable](u.Ctx, c.Team.ID, "id=$2", c.Params["variable_id"])
			if err != nil {
				return err
			}
			if variable == nil {
				return &webauth.Abort{Status: http.StatusNotFound, Message: `No query results for model [App\Models\SharedEnvironmentVariable] ` + c.Params["variable_id"]}
			}
			v := &variablePage{c: c, u: u, variable: variable, owner: &sharedvariables.Owner{Scope: variable.Type, Admin: c.Team.Admin()}}
			if v.owner.Access, err = c.AccessTo(c.Team.ID); err != nil {
				return err
			}
			query, owner := sqltext.SQL(""), variable.ProjectID
			switch v.owner.Scope {
			case "project":
				query = `SELECT p.team_id,p.uuid,'' FROM projects p WHERE p.id=$1`
			case "environment":
				query, owner = `SELECT p.team_id,p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1`, variable.EnvironmentID
			}
			if query != "" {
				p := &places.Place{Project: &places.Project{}, Environment: &places.Environment{}}
				err := u.Tx.QueryRowContext(u.Ctx, query, owner).Scan(&p.Team, &p.Project.UUID, &p.Environment.UUID)
				if errors.Is(err, sql.ErrNoRows) {
					return webauth.Forbidden
				}
				if err != nil {
					return err
				}
				if p.Access, err = c.AccessTo(p.Team); err != nil {
					return err
				}
				v.owner.Place = p
			}
			if !v.owner.Allows(level) {
				return webauth.Forbidden
			}
			response, err = handler(v)
			return err
		})
		var reply *variableReply
		if errors.As(err, &reply) {
			text, err := webshell.ErrorText(c, reply.err)
			if err != nil {
				return nil, err
			}
			return resources.Toasts(c, inertia.P(reply.field, false), resources.Toast{Type: "error", Title: "Error", Text: phpvalue.EscapeHTML(text)})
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

func Values(v *variablePage) (*webauth.Response, error) {
	return v.c.JSON(http.StatusOK, inertia.P("value", v.shown(), "realValue", nil, "isShared", false, "legacyEscapingChangesValue", false))
}

func Copy(v *variablePage) (*webauth.Response, error) {
	return v.c.JSON(http.StatusOK, inertia.P("value", v.shown()))
}

func Update(v *variablePage) (*webauth.Response, error) {
	if err := textFields(v.c.Input); err != nil {
		return nil, err
	}
	locked := v.variable.IsShownOnce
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
	if err := models.Update(v.u.Ctx, v.variable, changes); err != nil {
		return nil, &variableReply{"saved", webauth.Translated(err)}
	}
	return resources.Toasts(v.c, inertia.P("saved", true), resources.Toast{Type: "success", Title: "Success", Text: "Environment variable updated."})
}

func Lock(v *variablePage) (*webauth.Response, error) {
	if err := models.Update(v.u.Ctx, v.variable, apiwrite.M("is_shown_once", true)); err != nil {
		return nil, err
	}
	return resources.Toasts(v.c, nil)
}

func Delete(v *variablePage) (*webauth.Response, error) {
	if err := models.Delete(v.u.Ctx, v.variable); err != nil {
		return nil, &variableReply{"deleted", webauth.Translated(err)}
	}
	return resources.Toasts(v.c, inertia.P("deleted", true), resources.Toast{Type: "success", Title: "Success", Text: "Environment variable deleted successfully."})
}

// overviewRow is a shared variable in the overview.
type overviewRow struct {
	key, scope  string
	owner, link any
	resources   int
	updated     time.Time
}

func Index(c *webauth.Context) (*webauth.Response, error) {
	access, err := c.AccessTo(c.Team.ID)
	if err != nil {
		return nil, err
	}
	resources, err := teamresources.List(c, c.Team.ID, access)
	if err != nil {
		return nil, err
	}
	byKey := map[string]*teamresources.Resource{}
	for _, r := range resources {
		byKey[r.Key()] = r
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
			if r.scope == "server" && slices.Contains(sharedvariables.BuiltIn, r.key) {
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
				r.owner = phpvalue.OrEmpty(parentName) + " / " + *environmentName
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
		variables, err := models.List[models.EnvironmentVariable](u.Ctx, "key", `is_preview=false AND resourceable_type||'#'||resourceable_id=ANY($1)`, slices.Collect(maps.Keys(byKey)))
		if err != nil {
			return err
		}
		used := map[string]bool{}
		for _, v := range variables {
			r := byKey[*v.ResourceableType+"#"+strconv.FormatInt(*v.ResourceableID, 10)]
			value, err := envvars.Value(u, v)
			if err != nil {
				return err
			}
			if value == nil {
				continue
			}
			for _, scope := range sharedvariables.Scopes {
				owner := map[string]string{"team": strconv.FormatInt(c.Team.ID, 10), "project": strconv.FormatInt(r.ProjectID, 10), "environment": strconv.FormatInt(r.EnvironmentID, 10)}[scope]
				if scope == "server" && r.Server != nil {
					owner = strconv.FormatInt(*r.Server, 10)
				}
				for _, key := range sharedvariables.ReferencedKeys(scope, *value) {
					reference := scope + "|" + owner + "|" + key
					row := ids[reference]
					if row == nil {
						missing[reference] = true
					} else if pair := reference + "#" + r.UUID; !used[pair] {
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
	for _, scope := range sharedvariables.Scopes {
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
