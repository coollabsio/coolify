package canvas

import (
	"database/sql"
	"net/http"
	"slices"

	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/places"
	"app/internal/teamresources"
	"app/internal/webauth"
	"app/internal/webshell"
)

// maxCoordinate and maxPositions limit what a canvas can save.
const (
	maxCoordinate = "100000"
	maxPositions  = "1000"
)

// ProjectsGraph is ProjectCanvasController::index().
func ProjectsGraph(c *canvasAPI) (*webauth.Response, error) {
	projects, err := places.TeamProjects(c.Context, c.access, "name")
	if err != nil {
		return nil, err
	}
	ids, positions := []int64{}, map[int64]any{}
	for _, p := range projects {
		ids = append(ids, p.ID)
	}
	if err := webshell.Rows(c.Context, `SELECT id,canvas_position FROM projects WHERE id=ANY($1)`, func(rows *sql.Rows) error {
		var id int64
		var raw []byte
		err := rows.Scan(&id, &raw)
		positions[id] = storedPosition(raw)
		return err
	}, ids); err != nil {
		return nil, err
	}
	environments, err := c.environments(ids, "e.id")
	if err != nil {
		return nil, err
	}
	resources, err := c.resources(environmentIDs(environments))
	if err != nil {
		return nil, err
	}
	g, err := c.graph(resources)
	if err != nil {
		return nil, err
	}
	for _, node := range g.cards {
		node.props = node.props.With("zone", node.Project).With("extra_zones", []string{})
		node.owned(c.Context, node.EnvironmentName)
	}
	edits, zones, nodes := c.access.Allows("write", "", "", ""), []inertia.Props{}, g.nodes()
	for _, p := range projects {
		zones = append(zones, inertia.P("id", p.UUID, "name", p.Name, "icon", "projects", "link", c.RouteURL("project.show", "project_uuid", p.UUID), "position", positions[p.ID]))
		own := slices.DeleteFunc(slices.Clone(environments), func(e places.Environment) bool { return e.ProjectID != p.ID })
		nodes = append(nodes, c.emptyCards(p, own, resources, p.UUID, edits)...)
	}
	return c.JSON(http.StatusOK, inertia.P("title", "Projects", "title_link", c.RouteURL("project.index"), "can_edit", edits, "can_move", false, "can_move_groups", edits,
		"can_move_zones", edits, "layout", "server", "zones", zones, "nodes", nodes, "links", g.links, "positions", []string{}))
}

func (c *canvasAPI) emptyCards(p *places.Project, environments []places.Environment, resources []*teamresources.Resource, zone string, add bool) []inertia.Props {
	if len(environments) == 0 {
		return []inertia.Props{c.emptyCard(p, nil, zone, "No environments", false)}
	}
	var out []inertia.Props
	for _, e := range environments {
		if !slices.ContainsFunc(resources, func(r *teamresources.Resource) bool { return r.EnvironmentID == e.ID }) {
			out = append(out, c.emptyCard(p, &e, zone, e.Name, add))
		}
	}
	return out
}

// find finds the project of the route, and its environment by the UUID or else by the name. It is nil after a 404.
func (c *canvasAPI) find() (*places.Place, *webauth.Response, error) {
	c.Params["project_uuid"] = c.Params["uuid"]
	p, err := places.Find(c.Context, false)
	if places.IsMissing(err) {
		response, err := canvasMissing(c.Context, "Project")
		return nil, response, err
	}
	return p, nil, err
}

// ProjectGraph is ProjectCanvasController::show().
func ProjectGraph(c *canvasAPI) (*webauth.Response, error) {
	p, missing, err := c.find()
	if p == nil {
		return missing, err
	}
	environments, err := c.environments([]int64{p.Project.ID}, "e.id")
	if err != nil {
		return nil, err
	}
	resources, err := c.resources(environmentIDs(environments))
	if err != nil {
		return nil, err
	}
	g, err := c.graph(resources)
	if err != nil {
		return nil, err
	}
	for _, node := range g.cards {
		node.owned(c.Context, node.EnvironmentName)
	}
	zone, ok := projectZones(g.cards)[p.Project.UUID]
	if !ok {
		zone = emptyZone
		if len(g.zones) > 0 {
			zone = g.zones[0].Get("id").(string)
		}
	}
	edits := p.Allows("write")
	empty := c.emptyCards(p.Project, environments, resources, zone, edits)
	if len(empty) > 0 && zone == emptyZone {
		g.zones = append(g.zones, emptyZoneCard())
	}
	return c.JSON(http.StatusOK, inertia.P("title", p.Project.Name, "title_link", c.RouteURL("project.show", "project_uuid", p.Project.UUID), "can_edit", edits, "can_move", false,
		"can_move_groups", edits, "layout", "server", "zones", g.zones, "nodes", append(g.nodes(), empty...), "links", g.links, "positions", []string{}))
}

// EnvironmentGraph is EnvironmentCanvasController::show().
func EnvironmentGraph(c *canvasAPI) (*webauth.Response, error) {
	p, missing, err := c.find()
	if p == nil {
		return missing, err
	}
	environments, err := c.environments([]int64{p.Project.ID}, "e.id")
	if err != nil {
		return nil, err
	}
	name := c.Params["environment_name_or_uuid"]
	at := slices.IndexFunc(environments, func(e places.Environment) bool { return e.UUID == name })
	if at < 0 {
		at = slices.IndexFunc(environments, func(e places.Environment) bool { return e.Name == name })
	}
	if at < 0 {
		return canvasMissing(c.Context, "Environment")
	}
	p.Environment = &environments[at]
	resources, err := c.resources([]int64{p.Environment.ID})
	if err != nil {
		return nil, err
	}
	g, err := c.graph(resources)
	if err != nil {
		return nil, err
	}
	positions := apiwrite.M()
	for _, node := range g.cards {
		if saved := node.props.Get("saved"); saved != nil {
			positions.Set(node.UUID, saved)
		}
	}
	return c.JSON(http.StatusOK, inertia.P(
		"project", inertia.P("uuid", p.Project.UUID, "name", p.Project.Name, "link", c.RouteURL("project.show", "project_uuid", p.Project.UUID)),
		"environment", inertia.P("uuid", p.Environment.UUID, "name", p.Environment.Name, "link", c.RouteURL("project.resource.index", p.Params()...)),
		"can_edit", p.Allows("write"), "zones", g.zones, "nodes", g.nodes(), "links", g.links, "positions", listWhenEmpty(positions)))
}

// listWhenEmpty is the JSON of an empty PHP array, which has no keys to tell that it is an object.
func listWhenEmpty(m *apiwrite.Map) any {
	if m.Len() == 0 {
		return []any{}
	}
	return m
}

func coordinateRules(name string) apiwrite.FieldRules {
	return apiwrite.F(name, "required", "integer", "between:-"+maxCoordinate+","+maxCoordinate)
}

// SaveZones saves the place of the zones of projects or servers by their UUID.
func SaveZones(kind string) apiwrite.Handler {
	return func(c *apiwrite.Call) (*apiwrite.Response, error) {
		in, err := c.Body()
		if err != nil {
			return nil, err
		}
		if errs := in.Validate(nil, apiwrite.F("positions", "required", "array", "max:"+maxPositions), apiwrite.F("positions.*", "required", "array"),
			coordinateRules("positions.*.x"), coordinateRules("positions.*.y")); errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
		// A place of another team is left out, as an unknown UUID is.
		positions, places := mapOf(in.Get("positions")), []*apiwrite.Resource{}
		records, err := c.List(kind, "id", "team_id=$1 AND uuid=ANY($2)", c.P.TeamID, positions.Keys())
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			place, err := c.Find(kind, record.UUID())
			if err != nil {
				if kind == "project" && !c.P.CanReadProject(record.UUID()) {
					continue
				}
				return nil, err
			}
			places = append(places, place)
		}
		for _, place := range places {
			if err := c.Authorize("update", place); err != nil {
				return nil, err
			}
		}
		saved := apiwrite.M()
		for _, place := range places {
			at := position(positions.Get(place.UUID()))
			if err := place.Set("canvas_position", at); err != nil {
				return nil, err
			}
			if err := c.Save(place.Record); err != nil {
				return nil, err
			}
			saved.Set(place.UUID(), at)
		}
		return apiwrite.JSON(http.StatusOK, apiwrite.M("positions", object(saved)))
	}
}

// canvasEnvironment is findEnvironment() for a change: the user must have write access to it.
func canvasEnvironment(c *apiwrite.Call) (*apiwrite.Resource, error) {
	project, err := c.Find("project", c.Param("uuid"))
	if err != nil {
		return nil, err
	}
	name := c.Param("environment_name_or_uuid")
	for _, column := range []string{"uuid", "name"} {
		found, err := c.List("environment", "id", "project_id=$1 AND "+column+"=$2", project.ID(), name)
		if err != nil {
			return nil, err
		}
		for _, record := range found {
			if c.P.CanOpen(project.UUID(), record.UUID()) {
				environment, err := c.Find("environment", record.UUID())
				if err != nil {
					return nil, err
				}
				return environment, c.Authorize("update", environment)
			}
		}
	}
	return nil, apiwrite.NotFound("Environment")
}

// object is an empty JSON object for an empty map, not the empty list of PHP.
func object(m *apiwrite.Map) any {
	if m.Len() == 0 {
		return struct{}{}
	}
	return m
}

// linkEnd is a resource of the environment.
type linkEnd struct {
	model string
	id    int64
}

// members is EnvironmentCanvas::resourceIndex().
func members(c *apiwrite.Call, environment *apiwrite.Resource) (map[string]linkEnd, error) {
	out := map[string]linkEnd{}
	for _, table := range teamresources.Tables {
		rows, err := c.Tx.QueryContext(c.Ctx, `SELECT id,uuid FROM `+table+` WHERE environment_id=$1 AND deleted_at IS NULL ORDER BY id`, environment.ID())
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			m, uuid := linkEnd{model: `App\Models\` + teamresources.Models[table]}, ""
			if err := rows.Scan(&m.id, &uuid); err != nil {
				rows.Close()
				return nil, err
			}
			if c.P.CanReadResource(environment.Project, environment.Environment, uuid) {
				out[uuid] = m
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// SaveCards is EnvironmentCanvasController::updatePositions().
func SaveCards(c *apiwrite.Call) (*apiwrite.Response, error) {
	environment, err := canvasEnvironment(c)
	if err != nil {
		return nil, err
	}
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(nil, apiwrite.F("positions", "present", "array", "max:"+maxPositions)).Extra(in, "positions"); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	index, err := members(c, environment)
	if err != nil {
		return nil, err
	}
	sent, known := mapOf(in.Get("positions")), apiwrite.M()
	for _, uuid := range sent.Keys() {
		if _, ok := index[uuid]; ok {
			known.Set(uuid, sent.Get(uuid))
		}
	}
	if errs := (apiwrite.Input{Map: apiwrite.M("positions", known)}).Validate(nil, apiwrite.F("positions.*", "required", "array"),
		coordinateRules("positions.*.x"), coordinateRules("positions.*.y")); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if _, err := c.Tx.ExecContext(c.Ctx, `SELECT 1 FROM environments WHERE id=$1 FOR UPDATE`, environment.ID()); err != nil {
		return nil, err
	}
	if err := c.Refresh(environment.Record); err != nil {
		return nil, err
	}
	merged := mapOf(environment.Get("canvas_positions"))
	for _, uuid := range known.Keys() {
		merged.Set(uuid, known.Get(uuid))
	}
	saved := apiwrite.M()
	for _, uuid := range merged.Keys() {
		at := position(merged.Get(uuid))
		if _, ok := index[uuid]; ok && at != nil {
			saved.Set(uuid, at)
		}
	}
	if err := environment.Set("canvas_positions", listWhenEmpty(saved)); err != nil {
		return nil, err
	}
	if err := c.Save(environment.Record); err != nil {
		return nil, err
	}
	return apiwrite.JSON(http.StatusOK, apiwrite.M("positions", object(saved)))
}

func label(value any) any {
	if text := phpvalue.Trim(apiwrite.String(value)); text != "" {
		return text
	}
	return nil
}

func linkBody(link *apiwrite.Record, source, target string) *apiwrite.Map {
	return apiwrite.M("id", link.UUID(), "source", source, "target", target, "label", link.Get("label"))
}

var errLinked = apiwrite.InvalidField("target", "These resources are already linked.")

// CreateLink is EnvironmentCanvasController::storeLink().
func CreateLink(c *apiwrite.Call) (*apiwrite.Response, error) {
	environment, err := canvasEnvironment(c)
	if err != nil {
		return nil, err
	}
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(nil, apiwrite.F("source", "required", "string", "max:255"), apiwrite.F("target", "required", "string", "max:255", "different:source"),
		apiwrite.F("label", "nullable", "string", "max:64")).Extra(in, "source", "target", "label"); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	index, err := members(c, environment)
	if err != nil {
		return nil, err
	}
	source, hasSource := index[in.Text("source")]
	target, hasTarget := index[in.Text("target")]
	errs := apiwrite.NewErrors()
	if !hasSource {
		errs.Add("source", "The source must be a resource of this environment.")
	}
	if !hasTarget {
		errs.Add("target", "The target must be a resource of this environment.")
	}
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	taken, err := c.Exists("resource_links WHERE environment_id=$1 AND source_type=$2 AND source_id=$3 AND target_type=$4 AND target_id=$5", environment.ID(), source.model, source.id, target.model, target.id)
	if err != nil {
		return nil, err
	}
	if taken {
		return nil, errLinked
	}
	link, err := c.Create("resource_link", apiwrite.M("environment_id", environment.ID(), "source_type", source.model, "source_id", source.id,
		"target_type", target.model, "target_id", target.id, "label", label(in.Get("label")), "created_by", c.P.UserID))
	if apiwrite.IsUniqueViolation(err) {
		return nil, errLinked
	}
	if err != nil {
		return nil, err
	}
	return apiwrite.JSON(http.StatusCreated, linkBody(link, in.Text("source"), in.Text("target")))
}

func canvasLink(c *apiwrite.Call, environment *apiwrite.Resource) (*apiwrite.Record, error) {
	link, err := c.Load("resource_link", "environment_id=$1 AND uuid=$2", environment.ID(), c.Param("link_uuid"))
	if err == nil && link == nil {
		err = apiwrite.NotFound("Link")
	}
	return link, err
}

// RenameLink is EnvironmentCanvasController::updateLink().
func RenameLink(c *apiwrite.Call) (*apiwrite.Response, error) {
	environment, err := canvasEnvironment(c)
	if err != nil {
		return nil, err
	}
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	if errs := in.Validate(nil, apiwrite.F("label", "present", "nullable", "string", "max:64")).Extra(in, "label"); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	link, err := canvasLink(c, environment)
	if err != nil {
		return nil, err
	}
	index, err := members(c, environment)
	if err != nil {
		return nil, err
	}
	ends := map[string]string{}
	for uuid, m := range index {
		for _, end := range []string{"source", "target"} {
			if link.Text(end+"_type") == m.model && apiwrite.Int(link.Raw(end+"_id")) == m.id {
				ends[end] = uuid
			}
		}
	}
	if ends["source"] == "" || ends["target"] == "" {
		return nil, apiwrite.NotFound("Link")
	}
	if err := link.Set("label", label(in.Get("label"))); err != nil {
		return nil, err
	}
	if err := c.Save(link); err != nil {
		return nil, err
	}
	return apiwrite.JSON(http.StatusOK, linkBody(link, ends["source"], ends["target"]))
}

// DeleteLink is EnvironmentCanvasController::destroyLink().
func DeleteLink(c *apiwrite.Call) (*apiwrite.Response, error) {
	environment, err := canvasEnvironment(c)
	if err != nil {
		return nil, err
	}
	link, err := canvasLink(c, environment)
	if err != nil {
		return nil, err
	}
	if err := c.Delete(link); err != nil {
		return nil, err
	}
	return apiwrite.Message(http.StatusOK, "Link deleted.")
}
