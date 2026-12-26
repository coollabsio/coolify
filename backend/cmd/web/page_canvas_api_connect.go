package main

import (
	"database/sql"
	"net/http"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/envvars"
	"app/internal/inertia"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/routes"
)

func init() {
	routes.Pages = append(routes.Pages, func(app *webauth.App) {
		canvasRead(app, "tags/canvas", tagsGraph)
		canvasWrite(app, "POST canvas/api/tags/canvas/links", addTag)
		canvasWrite(app, "DELETE canvas/api/tags/canvas/links/{link_id}", removeTag)
		for _, scope := range []string{"team", "{scope}/{uuid}"} {
			canvasRead(app, "shared-variables/"+scope+"/canvas", variablesGraph)
			canvasWrite(app, "POST canvas/api/shared-variables/"+scope+"/canvas/links", useVariable)
			canvasWrite(app, "DELETE canvas/api/shared-variables/"+scope+"/canvas/links/{link_id}", removeVariable)
		}
	})
}

// canvasWrite registers a change of canvas/api that also needs the data of a canvas.
func canvasWrite(app *webauth.App, route string, change func(*canvasAPI, *apiwrite.Call) (*apiwrite.Response, error)) {
	app.Handle(route, func(c *webauth.Context) (*webauth.Response, error) {
		c.Team = c.TokenTeam()
		access, err := c.AccessTo(c.Team.ID)
		if err != nil {
			return nil, err
		}
		page := &canvasAPI{c, access, false}
		return c.API(c.App.Write.Handle(func(call *apiwrite.Call) (*apiwrite.Response, error) { return change(page, call) })), nil
	})
}

// connectPayload is a canvas with the sources at the left and the resources that can use them at the right.
func connectPayload(title, page string, edits bool, zone inertia.Props, connected string, nodes, links []inertia.Props) inertia.Props {
	return inertia.P("title", title, "title_link", page, "can_edit", edits, "can_move", false, "layout", "connect",
		"zones", []inertia.Props{zone.With("id", "sources"), inertia.P("id", "connected", "name", connected, "icon", "link"), inertia.P("id", "resources", "name", "Other resources", "icon", "service")},
		"nodes", nodes, "links", links, "positions", []string{})
}

// connectCards are the cards of the resources, all in the zone of the resources without a link.
func (c *canvasAPI) connectCards(resources []*teamResource) ([]inertia.Props, error) {
	g, err := c.graph(resources)
	if err != nil {
		return nil, err
	}
	for _, node := range g.cards {
		node.props = node.props.With("zone", "resources").With("extra_zones", []string{})
		node.owned(c.Context, node.context())
	}
	return g.nodes(), nil
}

func (c *canvasAPI) byUUID(uuid string, resources []*teamResource) *teamResource {
	if at := slices.IndexFunc(resources, func(r *teamResource) bool { return r.uuid == uuid }); at >= 0 {
		return resources[at]
	}
	return nil
}

// ends splits the ID of a link into the ID of its source and the UUID of its resource.
func ends(c *apiwrite.Call) (source, target string) {
	source, target, _ = strings.Cut(c.Param("link_id"), "|")
	return source, target
}

func linkInput(c *apiwrite.Call) (source, target string, err error) {
	in, err := c.Body()
	if err != nil {
		return "", "", err
	}
	if errs := in.Validate(nil, apiwrite.F("source", "required", "string", "max:255"), apiwrite.F("target", "required", "string", "max:255")); errs.Any() {
		return "", "", apiwrite.Invalid(errs)
	}
	return in.Text("source"), in.Text("target"), nil
}

// refusedTarget is a 422 whose message is also the error of the target.
func refusedTarget(text string) error {
	return apiwrite.Fail(http.StatusUnprocessableEntity, apiwrite.M("message", text, "errors", apiwrite.M("target", []any{text})))
}

var errNoLink = apiwrite.NotFound("Link")

// canvasTag is a tag of the team.
type canvasTag struct {
	id         int64
	uuid, name string
}

func (c *canvasAPI) tags() ([]canvasTag, error) {
	out := []canvasTag{}
	return out, webshell.Rows(c.Context, `SELECT id,uuid,name FROM tags WHERE team_id=$1 ORDER BY name`, func(rows *sql.Rows) error {
		var t canvasTag
		err := rows.Scan(&t.id, &t.uuid, &t.name)
		out = append(out, t)
		return err
	}, c.Team.ID)
}

func (t canvasTag) node() string { return "tag:" + t.uuid }

func (t canvasTag) link(r *teamResource) inertia.Props {
	return inertia.P("id", t.node()+"|"+r.uuid, "source", t.node(), "target", r.uuid, "key", t.name, "keys", []string{}, "label", nil, "removable", true, "missing", false)
}

// tagsGraph is TagCanvasController::show().
func tagsGraph(c *canvasAPI) (*webauth.Response, error) {
	c.sensitive = false
	tags, err := c.tags()
	if err != nil {
		return nil, err
	}
	resources, err := teamResources(c.Context, c.Team.ID, c.access)
	if err != nil {
		return nil, err
	}
	cards, err := c.connectCards(resources)
	if err != nil {
		return nil, err
	}
	nodes, links := []inertia.Props{}, []inertia.Props{}
	for _, t := range tags {
		nodes = append(nodes, inertia.P("id", t.node(), "type", "tag", "name", t.name, "link", c.RouteURL("tags.show", "tagName", t.name), "missing", false,
			"zone", "sources", "extra_zones", []string{}, "status", nil))
	}
	byTable := map[string][]int64{}
	for _, r := range resources {
		byTable[r.table] = append(byTable[r.table], r.id)
	}
	used := map[string][]inertia.Props{}
	for table, ids := range byTable {
		class := `App\Models\` + resourceModels[table]
		found, err := taggables(c.Context, class, ids)
		if err != nil {
			return nil, err
		}
		for id, own := range found {
			used[modelOf(class, id)] = own
		}
	}
	for _, r := range resources {
		for _, own := range used[r.key()] {
			if at := slices.IndexFunc(tags, func(t canvasTag) bool { return t.id == own.Get("id") }); at >= 0 {
				links = append(links, tags[at].link(r))
			}
		}
	}
	return c.JSON(http.StatusOK, connectPayload("Tags", c.RouteURL("tags.show"), c.access.Allows("write", "", "", ""), inertia.P("name", "Tags", "icon", "tag"),
		"Tagged resources", append(nodes, cards...), links))
}

// tagged finds the tag and the resource of a link, and tells whether the resource has the tag. Both can be nil.
func (c *canvasAPI) tagged(call *apiwrite.Call, source, target string) (tag *canvasTag, resource *teamResource, has bool, err error) {
	tags, err := c.tags()
	if err != nil {
		return nil, nil, false, err
	}
	resources, err := teamResources(c.Context, c.Team.ID, c.access)
	if err != nil {
		return nil, nil, false, err
	}
	if at := slices.IndexFunc(tags, func(t canvasTag) bool { return t.node() == source }); at >= 0 {
		tag = &tags[at]
	}
	resource = c.byUUID(target, resources)
	if tag == nil || resource == nil {
		return tag, resource, false, nil
	}
	has, err = call.Exists("taggables WHERE tag_id=$1 AND taggable_id=$2 AND taggable_type=$3", tag.id, resource.id, `App\Models\`+resourceModels[resource.table])
	return tag, resource, has, err
}

func (r *teamResource) authorize(c *apiwrite.Call, ability string) (*apiwrite.Resource, error) {
	record, err := c.Find(r.kind(), r.uuid)
	if err != nil {
		return nil, err
	}
	return record, c.Authorize(ability, record)
}

// addTag is TagCanvasController::storeLink().
func addTag(c *canvasAPI, call *apiwrite.Call) (*apiwrite.Response, error) {
	source, target, err := linkInput(call)
	if err != nil {
		return nil, err
	}
	tag, resource, has, err := c.tagged(call, source, target)
	if err != nil {
		return nil, err
	}
	errs := apiwrite.NewErrors()
	if tag == nil {
		errs.Add("source", "The source must be a tag of this team.")
	}
	if resource == nil {
		errs.Add("target", "The target must be a resource of this team.")
	}
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if _, err := resource.authorize(call, "update"); err != nil {
		return nil, err
	}
	if has {
		return nil, refusedTarget(resource.name + " already has the " + tag.name + " tag.")
	}
	if _, err := call.Tx.ExecContext(call.Ctx, "INSERT INTO taggables(tag_id,taggable_id,taggable_type) VALUES($1,$2,$3)", tag.id, resource.id, `App\Models\`+resourceModels[resource.table]); err != nil {
		return nil, err
	}
	return linkReply(tag.link(resource))
}

func linkReply(link inertia.Props) (*apiwrite.Response, error) {
	body := apiwrite.M()
	for _, field := range link {
		value := field.Value
		if list, ok := value.([]string); ok {
			items := []any{}
			for _, item := range list {
				items = append(items, item)
			}
			value = items
		}
		body.Set(field.Name, value)
	}
	return apiwrite.JSON(http.StatusCreated, body)
}

// removeTag is TagCanvasController::destroyLink(). The tag stays, also without resources.
func removeTag(c *canvasAPI, call *apiwrite.Call) (*apiwrite.Response, error) {
	source, target := ends(call)
	tag, resource, has, err := c.tagged(call, source, target)
	if err != nil {
		return nil, err
	}
	if !has {
		return nil, errNoLink
	}
	if _, err := resource.authorize(call, "update"); err != nil {
		return nil, err
	}
	if _, err := call.Tx.ExecContext(call.Ctx, "DELETE FROM taggables WHERE tag_id=$1 AND taggable_id=$2 AND taggable_type=$3", tag.id, resource.id, `App\Models\`+resourceModels[resource.table]); err != nil {
		return nil, err
	}
	return apiwrite.Message(http.StatusOK, "Link removed.")
}

// connector is the owner of shared variables with the resources that can use them.
type connector struct {
	*variableOwner
	resources []*teamResource
}

// connector finds the owner in the route.
func (c *canvasAPI) connector() (*connector, error) {
	scope, uuid := c.Params["scope"], c.Params["uuid"]
	switch scope {
	case "environment":
		var project string
		if err := webshell.Rows(c.Context, `SELECT p.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.uuid=$1 AND p.team_id=$2`, func(rows *sql.Rows) error { return rows.Scan(&project) }, uuid, c.Team.ID); err != nil {
			return nil, err
		}
		if project == "" {
			return nil, webauth.Missing("Environment")
		}
		c.Params["project_uuid"], c.Params["environment_uuid"] = project, uuid
	case "project", "server":
		c.Params[scope+"_uuid"] = uuid
	}
	owner, err := findVariableOwner(c.Context)
	if err != nil {
		return nil, err
	}
	if !owner.reads() {
		return nil, webauth.Forbidden
	}
	out := &connector{variableOwner: owner}
	out.resources, err = teamResources(c.Context, c.Team.ID, c.access)
	out.resources = slices.DeleteFunc(out.resources, func(r *teamResource) bool {
		switch owner.scope {
		case "project":
			return r.projectID != owner.id
		case "environment":
			return r.environmentID != owner.id
		case "server": // {{server.KEY}} is a variable of the main server of the resource.
			return r.server == nil || *r.server != owner.id
		}
		return false
	})
	return out, err
}

func variableNode(id int64) string { return "variable:" + apiwrite.String(id) }

func (o *connector) reference(key string) string { return "{{" + o.scope + "." + key + "}}" }

// exact tells whether the value is the reference and nothing else.
func (o *connector) exact(key, value string) bool {
	const spaces = " \t\n\v\f\r"
	inner, opened := strings.CutPrefix(apiwrite.Trim(value), "{{")
	inner, closed := strings.CutSuffix(inner, "}}")
	return opened && closed && strings.TrimRight(strings.TrimLeft(inner, spaces), spaces) == o.scope+"."+strings.TrimRight(key, spaces)
}

// sharedUse is a link between a shared variable and a resource, with the variables of the resource that have the reference.
type sharedUse struct {
	source, key string
	resource    *teamResource
	keys        []string
	removable   bool
	missing     bool
}

func (l *sharedUse) props() inertia.Props {
	var label any
	if len(l.keys) != 1 || l.keys[0] != l.key {
		label = strings.Join(l.keys, ", ")
	}
	return inertia.P("id", l.source+"|"+l.resource.uuid, "source", l.source, "target", l.resource.uuid, "key", l.key, "keys", l.keys, "label", label, "removable", l.removable, "missing", l.missing)
}

// uses is SharedVariableCanvas::links().
func (o *connector) uses(u *apiwrite.Unit, shared []*apiwrite.Record, resources []*teamResource) ([]*sharedUse, error) {
	owners, ids := byKey(resources), []string{}
	for key := range owners {
		ids = append(ids, key)
	}
	variables, err := u.List("environment_variable", "key", `is_preview=false AND resourceable_type||'#'||resourceable_id=ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	sources := map[string]string{}
	for _, v := range shared {
		sources[v.Text("key")] = variableNode(v.ID())
	}
	var out []*sharedUse
	links := map[string]*sharedUse{}
	for _, v := range variables {
		value, err := envvars.Value(u, v)
		if err != nil {
			return nil, err
		}
		if value == nil {
			continue
		}
		resource := owners[modelOf(v.Text("resourceable_type"), apiwrite.Int(v.Raw("resourceable_id")))]
		for _, key := range referencedKeys(o.scope, *value) {
			source, known := sources[key]
			if !known {
				source = "missing:" + key
			}
			link := links[source+"|"+resource.uuid]
			if link == nil {
				link = &sharedUse{source: source, key: key, resource: resource, removable: true, missing: !known}
				links[source+"|"+resource.uuid], out = link, append(out, link)
			}
			if name := v.Text("key"); !slices.Contains(link.keys, name) {
				link.keys = append(link.keys, name)
			}
			link.removable = link.removable && o.exact(key, *value)
		}
	}
	return out, nil
}

// variablesGraph is SharedVariableCanvasController::show(). It never sends a value.
func variablesGraph(c *canvasAPI) (*webauth.Response, error) {
	c.sensitive = false
	o, err := c.connector()
	if isMissing(err) {
		return canvasMissing(c.Context, apiwrite.Headline(c.Params["scope"]))
	}
	if err != nil {
		return nil, err
	}
	nodes, missing, links := []inertia.Props{}, []inertia.Props{}, []inertia.Props{}
	node := func(id, name, subtitle string, missing bool) inertia.Props {
		return inertia.P("id", id, "type", "variable", "name", name, "subtitle", subtitle, "reference", o.reference(name), "missing", missing, "zone", "sources", "extra_zones", []string{}, "status", nil)
	}
	hidden := func(key string) bool { return o.scope == "server" && slices.Contains(builtIn, key) }
	label := apiwrite.Headline(o.scope)
	err = c.Write(func(u *apiwrite.Unit) error {
		shared, err := u.List("shared_environment_variable", "key", "type=$1 AND "+o.scope+"_id=$2", o.scope, o.id)
		if err != nil {
			return err
		}
		shared = slices.DeleteFunc(shared, func(v *apiwrite.Record) bool { return hidden(v.Text("key")) })
		for _, v := range shared {
			comment := v.Text("comment")
			if apiwrite.Blank(comment) {
				comment = label + " variable"
			}
			nodes = append(nodes, node(variableNode(v.ID()), v.Text("key"), comment, false))
		}
		uses, err := o.uses(u, shared, o.resources)
		if err != nil {
			return err
		}
		for _, link := range uses {
			if hidden(link.key) {
				continue
			}
			links = append(links, link.props())
			if link.missing && !slices.ContainsFunc(missing, func(n inertia.Props) bool { return n.Get("id") == link.source }) {
				missing = append(missing, node(link.source, link.key, "Deleted shared variable", true))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	cards, err := c.connectCards(o.resources)
	if err != nil {
		return nil, err
	}
	title := o.name
	switch o.scope {
	case "team":
		title = "Team"
	case "environment":
		title = o.place.project.name + " / " + o.name
	}
	return c.JSON(http.StatusOK, connectPayload(title+" variables", c.RouteURL(o.page(), o.params()...), o.updates(), inertia.P("name", label+" variables", "icon", "variable"),
		"Using these variables", append(append(nodes, missing...), cards...), links).With("scope", o.scope))
}

// change finds the owner for a change of its links.
func (c *canvasAPI) change() (*connector, error) {
	o, err := c.connector()
	if isMissing(err) {
		return nil, apiwrite.NotFound(apiwrite.Headline(c.Params["scope"]))
	}
	if err == webauth.Forbidden {
		return nil, apiwrite.Denied("")
	}
	return o, err
}

// variable is a shared variable of the owner by the ID of its node, or nil.
func (o *connector) variable(c *apiwrite.Call, node string) (*apiwrite.Record, error) {
	id, ok := strings.CutPrefix(node, "variable:")
	if !ok {
		return nil, nil
	}
	return c.Load("shared_environment_variable", "type=$1 AND "+o.scope+"_id=$2 AND id=$3", o.scope, o.id, apiwrite.Int(id))
}

// useVariable is SharedVariableCanvasController::storeLink().
func useVariable(c *canvasAPI, call *apiwrite.Call) (*apiwrite.Response, error) {
	o, err := c.change()
	if err != nil {
		return nil, err
	}
	source, target, err := linkInput(call)
	if err != nil {
		return nil, err
	}
	shared, err := o.variable(call, source)
	if err != nil {
		return nil, err
	}
	resource, errs := c.byUUID(target, o.resources), apiwrite.NewErrors()
	if shared == nil {
		errs.Add("source", "The source must be a shared variable of this scope.")
	}
	if resource == nil {
		errs.Add("target", "The target must be a resource that can use this shared variable.")
	}
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	record, err := resource.authorize(call, "manageEnvironment")
	if err != nil {
		return nil, err
	}
	key, class := shared.Text("key"), record.Model.Class
	existing, err := call.List("environment_variable", "id", "is_preview=false AND resourceable_type=$1 AND resourceable_id=$2 AND key=$3", class, resource.id, key)
	if err != nil {
		return nil, err
	}
	if len(existing) > 0 {
		value, err := envvars.Value(call.Unit, existing[0])
		if err != nil {
			return nil, err
		}
		if value != nil && slices.Contains(referencedKeys(o.scope, *value), key) {
			return nil, refusedTarget(resource.name + " already uses " + key + ".")
		}
		return nil, refusedTarget(resource.name + " already has a variable named " + key + ". Rename or remove it first.")
	}
	if _, err := call.Create("environment_variable", apiwrite.M("key", key, "value", o.reference(key), "is_multiline", shared.Get("is_multiline") == true, "is_literal", shared.Get("is_literal") == true,
		"resourceable_id", resource.id, "resourceable_type", class)); err != nil {
		return nil, err
	}
	uses, err := o.uses(call.Unit, []*apiwrite.Record{shared}, []*teamResource{resource})
	if err != nil {
		return nil, err
	}
	for _, link := range uses {
		if link.source == variableNode(shared.ID()) {
			return linkReply(link.props())
		}
	}
	return apiwrite.JSON(http.StatusCreated, apiwrite.M())
}

// removeVariable is SharedVariableCanvasController::destroyLink().
func removeVariable(c *canvasAPI, call *apiwrite.Call) (*apiwrite.Response, error) {
	o, err := c.change()
	if err != nil {
		return nil, err
	}
	source, target := ends(call)
	resource := c.byUUID(target, o.resources)
	shared, err := o.variable(call, source)
	if err != nil {
		return nil, err
	}
	key := strings.TrimPrefix(source, "missing:")
	if shared != nil {
		key = shared.Text("key")
	} else if key == source {
		key = ""
	}
	if resource == nil || apiwrite.Blank(key) {
		return nil, errNoLink
	}
	record, err := resource.authorize(call, "manageEnvironment")
	if err != nil {
		return nil, err
	}
	// The preview copies of the variables of an application go with them.
	variables, err := call.List("environment_variable", "id", "resourceable_type=$1 AND resourceable_id=$2", record.Model.Class, resource.id)
	if err != nil {
		return nil, err
	}
	var references []*apiwrite.Record
	var embedded, names []string
	saved := false
	for _, v := range variables {
		value, err := envvars.Value(call.Unit, v)
		if err != nil {
			return nil, err
		}
		if value == nil || !slices.Contains(referencedKeys(o.scope, *value), key) {
			continue
		}
		name := v.Text("key")
		references, saved = append(references, v), saved || !apiwrite.Bool(v.Raw("is_preview"))
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
		if !o.exact(key, *value) && !slices.Contains(embedded, name) {
			embedded = append(embedded, name)
		}
	}
	if !saved {
		return nil, errNoLink
	}
	if len(embedded) > 0 {
		return nil, apiwrite.FailMessage(http.StatusUnprocessableEntity, strings.Join(embedded, ", ")+" on "+resource.name+" uses "+o.reference(key)+" inside a longer value. Edit it on the resource.")
	}
	if resource.table == "services" || resource.table == "applications" && record.Text("build_pack") == "dockercompose" {
		for _, name := range names {
			if reason := compose.VariableUse(record.Text("docker_compose"), name); reason != "" {
				return nil, apiwrite.FailMessage(http.StatusUnprocessableEntity, "Cannot remove "+name+" from "+resource.name+". "+reason)
			}
		}
	}
	for _, v := range references {
		if err := call.Delete(v); err != nil {
			return nil, err
		}
	}
	return apiwrite.Message(http.StatusOK, "Link removed.")
}
