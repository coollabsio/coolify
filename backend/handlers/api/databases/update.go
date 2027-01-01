package databases

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/databaseops"
	"app/internal/databases"
	"app/internal/envvars"
	"app/internal/handoff"
	"app/internal/lifecycle"
	"app/models"
)

var healthChecks = []string{"health_check_enabled", "health_check_interval", "health_check_timeout", "health_check_retries", "health_check_start_period"}

// flags are columns that removeUnnecessaryFieldsFromRequest() drops, so the
// action saves them on their own.
var flags = []string{"redact_all_env_values_in_logs", "is_log_drain_enabled", "include_coolify_default_variables"}

// Update is update_by_uuid().
func Update(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	rules := append(databases.SharedRules("numeric|nullable|between:1024,65535"),
		apiwrite.F(flags[0], "boolean"), apiwrite.F(flags[2], "boolean"), apiwrite.F(flags[1], "boolean"))
	if errs := in.Validate(apiwrite.APIMessages(apiwrite.MessagesOf("combinedMessages()")), rules...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	instantDeploy := in.Boolean("instant_deploy", false)
	settings := apiwrite.M()
	for _, flag := range flags {
		if in.Has(flag) {
			settings.Set(flag, in.Boolean(flag, false))
		}
	}
	removeUnnecessaryFields(in)
	database, err := c.FindRouted("database")
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("update", database); err != nil {
		return nil, err
	}
	if instantDeploy {
		if !c.P.HasAbility("deploy") {
			return nil, apiwrite.FailMessage(403, missingDeploy)
		}
		if err := c.Authorize("deploy", database); err != nil {
			return nil, err
		}
	}
	if settings.Has(flags[0]) || settings.Has(flags[2]) {
		if err := c.Authorize("manageEnvironment", database); err != nil {
			return nil, err
		}
	}
	server, err := databaseops.ServerID(c.Unit, database.Record)
	if err != nil {
		return nil, err
	}
	if settings.Get("is_log_drain_enabled") == true {
		found, err := models.Exists[models.ServerSetting](c.Ctx, "server_id=$1 AND logdrain_type IS NOT NULL", server)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, apiwrite.InvalidField("is_log_drain_enabled", "Log drain is not enabled on the server. Enable it on the server first.")
		}
	}
	if err := checkPublicAccess(c, in, database, server); err != nil {
		return nil, err
	}

	e := databases.EngineOf(database.Record)
	errs := in.Validate(apiwrite.APIMessages(nil), append(e.Rules(),
		apiwrite.F("health_check_enabled", "boolean"),
		apiwrite.F("health_check_interval", "integer|min:1"),
		apiwrite.F("health_check_timeout", "integer|min:1"),
		apiwrite.F("health_check_retries", "integer|min:1"),
		apiwrite.F("health_check_start_period", "integer|min:0"),
	)...)
	// PHP replies with this error alone, also when other fields are wrong.
	if err := e.DecodeConfig(in); err != nil {
		return nil, err
	}
	if e.Name == "influxdb" && apiwrite.Bool(database.Raw("started_at")) {
		for _, name := range e.FieldNames() {
			if in.Has(name) {
				errs.Add(name, "This value can only be changed before the first start.")
			}
		}
	}
	allowed := slices.Concat(e.Columns()[:len(e.Columns())-len(databases.LimitColumns)], []string{"instant_deploy"}, databases.LimitColumns, e.FieldNames(), healthChecks)
	if errs.Extra(in, allowed...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}

	token := ""
	if instantDeploy {
		if token, err = lifecycle.ReserveDatabase(c.Unit, database.Record); err != nil {
			return refused(err)
		}
	}
	proxy := proxyChange(in, database.Record)
	changes := only(in, allowed)
	changed := changes.Keys()
	redisPassword := changes.Get("redis_password")
	changes.Delete("redis_password")
	for _, values := range []*apiwrite.Map{settings, changes} {
		if err := database.Fill(values); err != nil {
			return nil, err
		}
	}
	if err := c.Save(database.Record); err != nil {
		return nil, err
	}
	if e.Name == "redis" && !apiwrite.Blank(redisPassword) {
		if err := saveRedisPassword(c.Unit, database.Record, redisPassword); err != nil {
			return nil, err
		}
	}
	if proxy != "" {
		c.Dispatch(handoff.Job{Class: proxy, Args: handoff.Args{"database": database.Record.Ref()}})
	}
	if token != "" {
		lifecycle.RestartReserved(c.Unit, database.Record, token)
	}
	if err := audit(c, "api.database.updated", database, "changed_fields", append(changed, settings.Keys()...)); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, "Database updated.")
}

func checkPublicAccess(c *apiwrite.Call, in apiwrite.Input, database *apiwrite.Resource, server int64) error {
	was := apiwrite.Bool(database.Get("is_public"))
	public, port := was, database.Get("public_port")
	if in.Has("is_public") {
		public = apiwrite.Bool(in.Get("is_public"))
	}
	if in.Has("public_port") {
		port = in.Get("public_port")
	}
	if proxyChange(in, database.Record) != "" && !c.P.HasAbility("deploy") {
		return databases.ProxyForbidden(missingDeploy, public != was)
	}
	// A database that an older version made public without a port stays editable.
	if !in.Has("is_public") && !in.Has("public_port") || !public {
		return nil
	}
	if !apiwrite.Bool(port) {
		return apiwrite.InvalidField("public_port", "A public port is required when the database is public.")
	}
	return databases.CheckPublicPort(c, server, port, database.Record)
}

// proxyChange is the proxy job that the request needs, or "" when it needs none.
func proxyChange(in apiwrite.Input, database *apiwrite.Record) string {
	was := apiwrite.Bool(database.Get("is_public"))
	public := was
	if in.Has("is_public") {
		public = apiwrite.Bool(in.Get("is_public"))
	}
	if public != was {
		if public {
			return `App\Actions\Database\StartDatabaseProxy`
		}
		return `App\Actions\Database\StopDatabaseProxy`
	}
	if public && (databases.PublicValueChanged(in, database, "public_port") || databases.PublicValueChanged(in, database, "public_port_timeout")) {
		return `App\Actions\Database\StartDatabaseProxy`
	}
	return ""
}

// saveRedisPassword is runtime_environment_variables()->updateOrCreate().
func saveRedisPassword(u *apiwrite.Unit, database *apiwrite.Record, password any) error {
	owner, err := envvars.OwnerOf(u, database)
	if err != nil {
		return err
	}
	variable, created, err := owner.FirstOrCreate("REDIS_PASSWORD", false, apiwrite.M("value", password))
	if err != nil || created {
		return err
	}
	if err := variable.Set("value", password); err != nil {
		return err
	}
	return u.Save(variable)
}
