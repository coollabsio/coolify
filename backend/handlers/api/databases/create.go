package databases

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"app/internal/apiview"
	"app/internal/apiwrite"
	"app/internal/apiwritetags"
	"app/internal/databases"
	"app/internal/handoff"
)

const missingDeploy = "Missing required permissions: deploy"

func canDeploy(c *apiwrite.Call) bool { return c.P.HasAbility("deploy") }

// Create is create_database() for one engine.
func Create(name string) apiwrite.Handler {
	e := databases.EngineNamed(name)
	return func(c *apiwrite.Call) (*apiwrite.Response, error) { return create(c, e) }
}

func create(c *apiwrite.Call, e databases.Engine) (*apiwrite.Response, error) {
	if fields, err := c.All(); err == nil && fields.Boolean("instant_deploy", false) && !canDeploy(c) {
		return nil, apiwrite.FailMessage(403, missingDeploy)
	}
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	location := []string{"project_uuid", "environment_name", "environment_uuid", "server_uuid", "destination_uuid", "instant_deploy", "tags"}
	known := slices.Concat(databases.EngineNamed("postgresql").Columns(), location)
	for _, other := range databases.Engines {
		known = append(known, other.FieldNames()...)
	}
	if extra := without(in.Keys(), known); len(extra) > 0 {
		// PHP adds only the field names here, without the messages.
		return nil, apiwrite.Fail(422, apiwrite.M("message", "Validation failed.", "errors", extra))
	}
	if apiwrite.Blank(in.Get("environment_uuid")) && apiwrite.Blank(in.Get("environment_name")) {
		return nil, apiwrite.FailMessage(422, "You need to provide at least one of environment_name or environment_uuid.")
	}
	instantDeploy := in.Boolean("instant_deploy", false)
	if apiwrite.Bool(in.Get("is_public")) && !apiwrite.Bool(in.Get("public_port")) {
		in.Set("is_public", false)
	}

	environment, err := findEnvironment(c, in)
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("update", environment); err != nil {
		return nil, err
	}
	server, destination, err := findDestination(c, in)
	if err != nil {
		return nil, err
	}
	if in.Has("public_port") && apiwrite.Bool(in.Get("is_public")) {
		if err := databases.CheckPublicPort(c, server.ID(), in.Get("public_port"), nil); err != nil {
			return nil, err
		}
	}
	for _, field := range []string{"limits_memory", "limits_memory_swap", "limits_memory_reservation", "limits_cpus", "limits_cpuset"} {
		switch value := in.Get(field).(type) {
		case int64, float64:
			in.Set(field, apiwrite.String(value))
		}
	}

	errs := in.Validate(apiwrite.APIMessages(apiwrite.MessagesOf("combinedMessages()")), createRules()...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	tags, err := tagNames(c, in)
	if err != nil {
		return nil, err
	}
	if port := in.Get("public_port"); apiwrite.Bool(port) && (apiwrite.Float(port) < 1024 || apiwrite.Float(port) > 65535) {
		return nil, apiwrite.InvalidField("public_port", "The public port should be between 1024 and 65535.")
	}
	errs = in.Validate(apiwrite.APIMessages(nil), e.Rules()...).Extra(in, slices.Concat(e.Columns(), location, e.FieldNames())...)
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	serverUUID := in.Get("server_uuid")
	removeUnnecessaryFields(in)
	if err := e.DecodeConfig(in); err != nil {
		return nil, err
	}

	database, err := e.Create(c.Unit, environment.ID(), destination, only(in, append(e.Columns(), e.FieldNames()...)))
	if err != nil {
		return nil, err
	}
	if instantDeploy {
		c.Dispatch(handoff.Job{Class: startDatabase, Args: handoff.Args{"database": model(database)}})
	}
	if len(tags) > 0 {
		if err := apiwritetags.AttachNames(c, &apiwrite.Resource{Record: database}, tags); err != nil {
			return nil, err
		}
	}
	payload := apiwrite.M("uuid", database.UUID())
	if e.Name == "dragonfly" {
		return apiwrite.JSON(201, payload)
	}
	if err := c.Refresh(database); err != nil {
		return nil, err
	}
	if err := c.Audit("api.database.created", apiwrite.M(
		"team_id", c.P.TeamID, "database_uuid", database.UUID(), "database_name", database.Get("name"), "database_type", e.Name,
		"server_uuid", serverUUID, "is_public", e.Public() && apiwrite.Bool(database.Get("is_public")), "instant_deploy", instantDeploy,
	)); err != nil {
		return nil, err
	}
	if e.Bare {
		return apiwrite.JSON(201, payload)
	}
	if err := c.Commit(); err != nil {
		return nil, err
	}
	urls, err := apiview.DatabaseConnectionURLs(c.Ctx, c.DB, c.P, database.UUID())
	if err != nil {
		return nil, err
	}
	if urls != nil {
		payload.Set("internal_db_url", urls.Internal)
		if apiwrite.Bool(database.Get("is_public")) && apiwrite.Bool(database.Get("public_port")) {
			payload.Set("external_db_url", urls.External)
		}
	}
	return apiwrite.JSON(201, payload.Sort())
}

func createRules() []apiwrite.FieldRules {
	shared := databases.SharedRules("numeric|nullable")
	// The rules are in the order of PHP, which is the order of the errors.
	return slices.Concat(shared[:3], []apiwrite.FieldRules{
		apiwrite.F("project_uuid", "string|required"),
		apiwrite.F("environment_name", "string|nullable"),
		apiwrite.F("environment_uuid", "string|nullable"),
		apiwrite.F("server_uuid", "string|required"),
		apiwrite.F("destination_uuid", "string"),
	}, shared[3:], []apiwrite.FieldRules{
		apiwrite.F("tags", "array|nullable"),
		apiwrite.F("tags.*", "string|min:2"),
	})
}

func without(list, remove []string) []string {
	var out []string
	for _, item := range list {
		if !slices.Contains(remove, item) {
			out = append(out, item)
		}
	}
	return out
}

func findEnvironment(c *apiwrite.Call, in apiwrite.Input) (*apiwrite.Resource, error) {
	project, err := c.Find("project", in.Text("project_uuid"))
	if err != nil {
		return nil, err
	}
	for _, by := range []string{"name", "uuid"} {
		value := in.Get("environment_" + by)
		if value == nil {
			continue
		}
		rec, err := c.Load("environment", "project_id=$1 AND "+by+"=$2", project.ID(), apiwrite.String(value))
		if err != nil {
			return nil, err
		}
		if rec != nil {
			// An environment outside the grants gives the same reply as a missing one.
			if environment, err := c.Find("environment", rec.UUID()); err == nil {
				return environment, nil
			}
		}
	}
	return nil, apiwrite.FailMessage(422, "You need to provide a valid environment_name or environment_uuid.")
}

func findDestination(c *apiwrite.Call, in apiwrite.Input) (server *apiwrite.Resource, destination *apiwrite.Record, err error) {
	if server, err = c.Find("server", in.Text("server_uuid")); err != nil {
		return nil, nil, err
	}
	if err := c.Authorize("placeResource", server); err != nil {
		return nil, nil, err
	}
	settings, err := c.ServerSettings(server.ID())
	if err != nil {
		return nil, nil, err
	}
	if settings == nil {
		return nil, nil, errors.New("the server has no settings")
	}
	if role := settings.Raw("server_role"); role == "build" || role == nil && apiwrite.Bool(settings.Get("is_build_server")) {
		return nil, nil, apiwrite.InvalidField("server_uuid", "The specified server is configured as a build server and cannot host resources.")
	}
	var destinations []*apiwrite.Record
	for _, kind := range []string{"standalone_docker", "swarm_docker"} {
		list, err := c.List(kind, "id", "server_id=$1", server.ID())
		if err != nil {
			return nil, nil, err
		}
		destinations = append(destinations, list...)
	}
	switch {
	case len(destinations) == 0:
		return nil, nil, apiwrite.FailMessage(400, "Server has no destinations.")
	case len(destinations) == 1:
		return server, destinations[0], nil
	case !in.Has("destination_uuid"):
		return nil, nil, apiwrite.FailMessage(400, "Server has multiple destinations and you do not set destination_uuid.")
	}
	i := slices.IndexFunc(destinations, func(d *apiwrite.Record) bool { return d.UUID() == in.Text("destination_uuid") })
	if i < 0 {
		return nil, nil, apiwrite.InvalidField("destination_uuid", "Provided destination_uuid does not belong to the specified server.")
	}
	return server, destinations[i], nil
}

// tagNames is validateTagsParameter().
func tagNames(c *apiwrite.Call, in apiwrite.Input) ([]string, error) {
	if !in.Has("tags") {
		return nil, nil
	}
	if in.Get("tags") == nil {
		return nil, errors.New("PHP cannot normalize null tags")
	}
	names := apiwritetags.Normalize(in.Get("tags"), nil)
	if slices.ContainsFunc(names, func(name string) bool { return utf8.RuneCountInString(name) < 2 }) {
		return nil, apiwrite.InvalidField("tags", "Each tag name must be at least 2 characters after sanitization.")
	}
	existing, err := c.List("tag", "id", "team_id=$1 AND name=ANY($2)", c.P.TeamID, names)
	if err != nil {
		return nil, err
	}
	if len(existing) < len(names) {
		if err := c.AuthorizeTeam("write", ""); err != nil {
			return nil, err
		}
	}
	return names, nil
}

const startDatabase = `App\Actions\Database\StartDatabase`

// model is the job argument for a database.
func model(database *apiwrite.Record) handoff.ModelRef {
	return handoff.Model(strings.TrimPrefix(database.Model.Class, `App\Models\`), database.ID())
}
