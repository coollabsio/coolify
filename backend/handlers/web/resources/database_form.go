package resources

import (
	"errors"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/databases"
	"app/internal/dbstart"
	"app/internal/dbstart/certs"
	"app/internal/envvars"
	"app/internal/inertia"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/serverstate"
	"app/internal/stopping"
	"app/internal/webauth"
	"app/models"
)

// The actions of the general form of a database.
var (
	SaveDatabase             = databaseAction((*databaseEditor).save)
	SaveDatabasePublicAccess = databaseAction((*databaseEditor).public)
	SaveDatabaseLogDrain     = databaseAction((*databaseEditor).logDrain)
	SaveDatabaseSSL          = databaseAction((*databaseEditor).saveSSL)
	RegenerateDatabaseSSL    = databaseAction((*databaseEditor).regenerateSSL)
)

// databaseEditor changes the settings of a database with the rules of DatabaseGeneralSettings.
type databaseEditor struct {
	*Page
	kind  string
	form  databaseForm
	login *credentials
	in    apiwrite.Input
}

func databaseAction(fn func(*databaseEditor) (*webauth.Response, error)) func(*Page) (*webauth.Response, error) {
	return func(p *Page) (*webauth.Response, error) {
		kind, form, err := p.databaseType()
		if err != nil {
			return nil, err
		}
		login, err := p.credentials(kind)
		if err != nil {
			return nil, err
		}
		return fn(&databaseEditor{Page: p, kind: kind, form: form, login: login, in: p.Form()})
	}
}

// values are the submitted fields. Other fields keep the stored value.
func (e *databaseEditor) values() apiwrite.Input {
	values := apiwrite.Input{Map: apiwrite.M()}
	for _, field := range e.databaseValues(e.kind, e.form, e.login, true) {
		value := field.Value
		if e.in.Has(field.Name) {
			value = e.in.Get(field.Name)
		}
		values.Set(field.Name, value)
	}
	return values
}

// errList is a 500 like in PHP, which cannot write a list as text.
var errList = errors.New("Array to string conversion")

// credentialRules leave the pattern out for a value that did not change, so that an old value stays valid.
func credentialRules(rule fieldRule, changed bool) []any {
	call := "databaseIdentifierRules()"
	switch rule {
	case anything:
		return []any{"nullable"}
	case plainText:
		return []any{"nullable|string"}
	case fileNames:
		return []any{"required", "string", "max:255", `regex:/^[A-Za-z0-9][A-Za-z0-9._-]*(,[A-Za-z0-9][A-Za-z0-9._-]*)*$/`}
	case password:
		call = "databasePasswordRules()"
	}
	rules := apiwrite.RulesOf(call)
	if !changed {
		rules = slices.DeleteFunc(rules, func(rule any) bool { return strings.HasPrefix(rule.(string), "regex:") })
	}
	return rules
}

func credentialMessages(out apiwrite.Messages, field formField) {
	switch field.rule {
	case identifier:
		out[field.name+".regex"] = "The " + field.title + " may only contain letters, digits, and underscores, and must start with a letter or underscore."
	case password:
		out[field.name+".regex"] = "The " + field.title + " may not contain shell-unsafe characters (backtick, $, ;, |, &, <, >, \\, quotes, spaces, or control characters)."
	default:
		return
	}
	out[field.name+".min"] = "The " + field.title + " must be at least :min character."
	out[field.name+".max"] = "The " + field.title + " may not be greater than :max characters."
}

func (e *databaseEditor) validate(values apiwrite.Input) error {
	messages := apiwrite.MessagesOf("combinedMessages()", "portMappingMessages()")
	for key, text := range map[string]string{
		"image.required": "The Docker Image field is required.", "publicPort.required_if": "The Public Port is required when the database is public.",
		"publicPort.integer": "The Public Port must be an integer.", "publicPort.min": "The Public Port must be at least 1.",
		"publicPort.max": "The Public Port must not exceed 65535.", "publicPortTimeout.integer": "The Public Port Timeout must be an integer.",
		"publicPortTimeout.min": "The Public Port Timeout must be at least 1.",
	} {
		messages[key] = text
	}
	fields := e.form.fields
	if e.kind == "sqlite" {
		messages["sqliteDatabases.required"] = "The Database Files field is required."
		messages["sqliteDatabases.regex"] = "The Database Files must be comma-separated file names containing only letters, numbers, dots, dashes and underscores."
		fields = slices.DeleteFunc(slices.Clone(fields), func(field formField) bool { return field.rule != fileNames })
	}
	if e.kind == "redis" {
		fields = append(fields[:len(fields):len(fields)], formField{"redisUsername", "", identifier, "Redis Username", "Redis Username"},
			formField{"redisPassword", "", password, "Redis Password", "Redis Password"})
	}
	if e.form.late {
		messages["image.string"] = "The Docker Image must be a string."
	} else {
		messages["name.required"] = "The Name field is required."
		messages["attributes.customDockerRunOptions"] = e.form.options
		for _, field := range append(commonDatabaseFields[:len(commonDatabaseFields):len(commonDatabaseFields)], fields...) {
			if field.attribute != "" {
				messages["attributes."+field.name] = field.attribute
			}
		}
	}
	rules := []apiwrite.FieldRules{apiwrite.F("name", apiwrite.RulesOf("nameRules()")...), apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...)}
	var login []apiwrite.FieldRules
	for _, field := range fields {
		credentialMessages(messages, field)
		stored := any(nil)
		if field.column != "" {
			stored = e.Record.Get(field.column)
		} else if user, secret := e.login.login(); field.rule == password {
			stored = secret
		} else {
			stored = user
		}
		value := values.Get(field.name)
		rule := apiwrite.F(field.name, credentialRules(field.rule, phpvalue.IsArray(value) || value != stored)...)
		if field.name == "redisUsername" && e.login.user.locked || field.name == "redisPassword" && e.login.password.locked {
			rule = apiwrite.F(field.name, "nullable")
		}
		if field.column == "" {
			login = append(login, rule)
		} else {
			rules = append(rules, rule)
		}
	}
	rules = append(rules, apiwrite.F("image", "required", "string", "max:255", apiwrite.RuleFunc(apiwrite.DockerImageFormat)))
	drain, options := apiwrite.F("isLogDrainEnabled", "nullable|boolean"), apiwrite.F("customDockerRunOptions", "nullable")
	if e.form.late {
		options = apiwrite.F("customDockerRunOptions", "nullable|string")
	}
	if e.form.complete {
		return invalid(values.Validate(messages, append(rules, options, drain)...))
	}
	rules = append(rules,
		apiwrite.F("portsMappings", apiwrite.RulesOf("portMappingRules()")...),
		apiwrite.F("isPublic", "nullable|boolean"),
		apiwrite.F("publicPort", "nullable|required_if:isPublic,true|integer|min:1|max:65535"),
		apiwrite.F("publicPortTimeout", "nullable|integer|min:1"))
	if e.form.late {
		rules = append(rules, options, drain)
	} else {
		rules = append(rules, drain, options)
	}
	return invalid(values.Validate(messages, append(rules, login...)...))
}

// write is DatabaseGeneralSettings::write(). ClickHouse and InfluxDB keep their credentials after the first start.
func (e *databaseEditor) write(values apiwrite.Input) error {
	if e.kind == "keydb" || e.kind == "dragonfly" {
		name := e.kind + "Password"
		if values.Has(name) && values.Get(name) != e.Record.Get(e.kind+"_password") {
			message, err := databases.PasswordOverride(e.Unit, e.Record, values.Text("keydbConf"))
			if err != nil {
				return err
			}
			if message != nil {
				return webauth.FieldMessages(name, []string{*message})
			}
		}
	}
	started := apiwrite.Bool(e.Record.Raw("started_at"))
	for _, field := range e.form.all() {
		if (e.kind == "clickhouse" || e.kind == "influxdb") && started && (field.rule == identifier || field.rule == password) {
			continue
		}
		value := values.Get(field.name)
		if phpvalue.IsArray(value) {
			if err := e.Record.SetList(field.column, value); err != nil {
				return err
			}
			continue
		}
		if (field.name == "publicPort" || field.name == "publicPortTimeout") && !apiwrite.Bool(value) {
			value = nil
		}
		if err := e.set(e.Record, field.column, value); err != nil {
			return err
		}
	}
	// PHP does not catch a value that the database refuses.
	return e.Unit.Save(e.Record)
}

// writeLogin is writeRedisCredentials(). modern is the version of the image before the change.
func (e *databaseEditor) writeLogin(values apiwrite.Input, modern bool) error {
	owner, err := envvars.OwnerOf(e.Unit, e.Record)
	if err != nil {
		return err
	}
	if phpvalue.IsArray(values.Get("redisUsername")) || phpvalue.IsArray(values.Get("redisPassword")) {
		return webauth.Keep(errList) // The other settings are saved.
	}
	if modern && !e.login.user.locked {
		if _, err := owner.UpdateOrCreate("REDIS_USERNAME", false, apiwrite.M("value", values.Get("redisUsername"))); err != nil {
			return err
		}
	}
	if e.login.password.locked {
		return nil
	}
	_, err = owner.UpdateOrCreate("REDIS_PASSWORD", false, apiwrite.M("value", values.Get("redisPassword")))
	return err
}

// summary is the message of a ValidationException.
func summary(err error) (string, bool) {
	wrong, ok := errors.AsType[*webauth.Invalid](err)
	if !ok {
		return "", false
	}
	return wrong.Summary(), true
}

func (e *databaseEditor) save() (*webauth.Response, error) {
	if err := e.Authorize("update"); err != nil {
		return nil, err
	}
	values := e.values()
	for _, name := range []string{"portsMappings", "publicPort", "mongoConf", "sqliteDatabases"} {
		if value := values.Get(name); phpvalue.IsArray(value) && (name != "portsMappings" || !apiwrite.Blank(value)) {
			return nil, errList
		}
	}
	if e.kind == "sqlite" {
		var files []string
		for file := range strings.SplitSeq(values.Text("sqliteDatabases"), ",") {
			if file = phpvalue.Trim(file); file != "" {
				files = append(files, file)
			}
		}
		values.Set("sqliteDatabases", strings.Join(files, ","))
	}
	if ports := values.Get("portsMappings"); !apiwrite.Blank(ports) {
		values.Set("portsMappings", strings.TrimSpace(strings.ReplaceAll(apiwrite.String(ports), " ", "")))
	}
	for _, name := range []string{"publicPort", "mongoConf"} {
		if values.Has(name) && apiwrite.String(values.Get(name)) == "" {
			values.Set(name, nil)
		}
	}
	problem := e.validate(values)
	if _, ok := summary(problem); problem != nil && !ok {
		return nil, problem
	}
	if problem == nil {
		taken, err := e.PortTaken(e.Record, apiwrite.Bool(values.Get("isPublic")), values.Get("publicPort"))
		if err != nil {
			return nil, err
		}
		if taken {
			return Error(e.Context, PortInUse(values.Get("publicPort")))
		}
		modern := e.kind == "redis" && newRedis(e.Record.Text("image"))
		problem = e.write(values)
		if _, ok := summary(problem); problem != nil && !ok {
			return nil, problem
		}
		if problem == nil && e.kind == "redis" {
			err := e.writeLogin(values, modern)
			if refused, ok := errors.AsType[*apiwrite.ValidationError](err); ok {
				return Error(e.Context, phpvalue.EscapeHTML(refused.Message)) // The other settings are saved.
			}
			if err != nil {
				return nil, err
			}
		}
	}
	if e.kind != "redis" && e.Record.Raw("config_hash") == nil {
		if _, err := e.configurationChanged(true); err != nil {
			return nil, err
		}
	}
	if text, ok := summary(problem); ok {
		return Error(e.Context, phpvalue.EscapeHTML(text))
	}
	if err := e.Unit.Refresh(e.Record); err != nil {
		return nil, err
	}
	login, err := e.credentials(e.kind)
	if err != nil {
		return nil, webauth.Keep(err)
	}
	e.login = login
	saved := e.databaseValues(e.kind, e.form, e.login, true)
	for i, field := range saved {
		// A locked login is not saved. The form keeps what the user wrote.
		if (field.Name == "redisUsername" || field.Name == "redisPassword") && field.Value == nil {
			saved[i].Value = values.Get(field.Name)
		}
	}
	return Toasts(e.Context, inertia.P("values", saved), Toast{"success", "Success", "Database updated."})
}

// env are the parts for shared code that runs commands and opens its own transactions.
func (p *Page) env() (*serverstate.Env, error) {
	service := p.Acting()
	cache, err := service.Cache()
	if err != nil {
		return nil, err
	}
	redis, ok := cache.(remote.RedisCache)
	if !ok {
		return nil, errors.New("resources: no Redis cache")
	}
	return &serverstate.Env{DB: p.App.DB, Cache: redis, Remote: service.Remote, Queue: service.Queue, Write: service, Now: p.App.Now, Cloud: service.Cloud}, nil
}

// PortTaken tells whether another database on the server has the public port that a form gives to record. A form that keeps the
// port stays valid, because older versions stored the same port twice.
func (p *Page) PortTaken(record *apiwrite.Record, public bool, port any) (bool, error) {
	if !public || !apiwrite.Bool(port) || apiwrite.Bool(record.Raw("is_public")) && apiwrite.String(record.Raw("public_port")) == apiwrite.String(port) {
		return false, nil
	}
	host, err := p.Host()
	if err != nil || host == nil {
		return false, err
	}
	return databases.PortTaken(p.Unit, host.ID, port, record)
}

func PortInUse(port any) string {
	return phpvalue.EscapeHTML("Public port " + apiwrite.String(port) + " is already in use on the server.")
}

func (e *databaseEditor) public() (*webauth.Response, error) {
	if err := invalid(e.in.Validate(nil, apiwrite.F("isPublic", "required|boolean"))); err != nil {
		return nil, err
	}
	values := e.values()
	public := e.in.Boolean("isPublic", false)
	values.Set("isPublic", public)
	answer := func(shown bool, t Toast) (*webauth.Response, error) {
		return Toasts(e.Context, inertia.P("isPublic", shown), t)
	}
	if e.kind == "sqlite" && public {
		return nil, errors.New(`Undefined array key "publicPort"`)
	}
	if public && !apiwrite.Bool(values.Get("publicPort")) {
		return answer(false, Toast{"error", "Error", "Public port is required."})
	}
	status, err := e.status()
	if err != nil {
		return nil, err
	}
	if public && !strings.HasPrefix(status, "running") {
		return answer(false, Toast{"error", "Error", "Database must be started to be publicly accessible."})
	}
	host, err := e.Host()
	if err != nil {
		return nil, err
	}
	problem := e.validate(values)
	if problem == nil {
		taken, err := e.PortTaken(e.Record, public, values.Get("publicPort"))
		if err != nil {
			return nil, err
		}
		if taken {
			return answer(false, Toast{"error", "Error", PortInUse(values.Get("publicPort"))})
		}
		if err := e.write(values); err != nil {
			return nil, err
		}
		if err := e.Unit.Commit(); err != nil {
			return nil, err
		}
		problem = e.moveProxy(public, host)
	}
	if problem == nil {
		if err := e.Unit.Refresh(e.Record); err != nil {
			return nil, err
		}
		switch {
		case !public:
			return answer(false, Toast{"success", "Success", "Database is no longer publicly accessible."})
		case !apiwrite.Bool(e.Record.Raw("is_public")):
			return answer(false, Toast{"error", "Error", PortInUse(values.Get("publicPort"))})
		}
		return answer(true, Toast{"success", "Success", "Database is now publicly accessible."})
	}
	// The switch goes back and the form is saved again.
	values.Set("isPublic", !public)
	if err := e.validate(values); err != nil {
		return nil, err
	}
	if err := e.write(values); err != nil {
		return nil, err
	}
	if _, ok := summary(problem); ok {
		return nil, webauth.Keep(problem)
	}
	return answer(!public, Toast{"error", "Error", phpvalue.EscapeHTML(problem.Error())})
}

func (e *databaseEditor) moveProxy(public bool, server *Host) error {
	// PHP shows the text of a TypeError in both cases.
	if e.kind == "sqlite" {
		return errors.New("The database has no proxy.")
	}
	if server == nil {
		return errors.New("The database has no server.")
	}
	env, err := e.env()
	if err != nil {
		return err
	}
	if public {
		deps := dbstart.Deps{Env: env}
		database, err := dbstart.Load(e.Unit.Ctx, deps, strings.TrimPrefix(e.Record.Model.Class, `App\Models\`), e.Record.ID())
		if err != nil {
			return err
		}
		return deps.StartProxy(e.Unit.Ctx, database.Public())
	}
	host, err := stopping.LoadServer(e.Unit.Ctx, e.App.DB, server.ID, false)
	if err != nil {
		return err
	}
	return stopping.Deps{Env: env}.DatabaseProxy(e.Unit.Ctx, e.Record.UUID(), host)
}

func (e *databaseEditor) logDrain() (*webauth.Response, error) {
	if err := invalid(e.in.Validate(nil, apiwrite.F("isLogDrainEnabled", "required|boolean"))); err != nil {
		return nil, err
	}
	answer := func(shown bool, toasts ...Toast) (*webauth.Response, error) {
		return Toasts(e.Context, inertia.P("isLogDrainEnabled", shown), toasts...)
	}
	host, err := e.Host()
	if err != nil {
		return nil, err
	}
	drained := false
	if host != nil {
		if drained, err = models.Exists[models.ServerSetting](e.Unit.Ctx, "server_id=$1 AND logdrain_type IS NOT NULL", host.ID); err != nil {
			return nil, err
		}
	}
	if !drained {
		return answer(false, Toast{"error", "Error", "Log drain is not enabled on the server. Please enable it first."})
	}
	values := e.values()
	on := e.in.Boolean("isLogDrainEnabled", false)
	values.Set("isLogDrainEnabled", on)
	if err := e.validate(values); err != nil {
		if text, ok := summary(err); ok {
			return answer(on, Toast{"error", "Error", phpvalue.EscapeHTML(text)})
		}
		return nil, err
	}
	if err := e.write(values); err != nil {
		return nil, err
	}
	return answer(on, Toast{"success", "Success", "Database updated."}, Toast{"success", "Success", "You need to restart the service for the changes to take effect."})
}

func (e *databaseEditor) saveSSL() (*webauth.Response, error) {
	if !e.form.ssl {
		return nil, webauth.NotFound
	}
	mode := apiwrite.F("sslMode", "nullable")
	if e.form.modes != nil {
		mode = apiwrite.F("sslMode", databases.SSLModeRule(e.form.modes))
	}
	if err := invalid(e.in.Validate(nil, apiwrite.F("enableSsl", "required|boolean"), mode)); err != nil {
		return nil, err
	}
	if err := e.set(e.Record, "enable_ssl", e.in.Boolean("enableSsl", false)); err != nil {
		return nil, err
	}
	if e.form.modes != nil && e.in.Has("sslMode") {
		if err := e.set(e.Record, "ssl_mode", e.in.Get("sslMode")); err != nil {
			return nil, err
		}
	}
	// The column has no empty mode. PHP does not catch the error.
	if err := e.Unit.Save(e.Record); err != nil {
		return nil, err
	}
	return Success(e.Context, "SSL configuration updated.")
}

func (e *databaseEditor) authority(server int64) (*models.SslCertificate, error) {
	return models.First[models.SslCertificate](e.Unit.Ctx, "id", "server_id=$1 AND is_ca_certificate", server)
}

// regenerateSSL is RegenerateDatabaseSslCertificate.
func (e *databaseEditor) regenerateSSL() (*webauth.Response, error) {
	if !e.form.ssl {
		return nil, webauth.NotFound
	}
	certificate, err := models.First[models.SslCertificate](e.Unit.Ctx, "id", "resource_type=$1 AND resource_id=$2", e.Record.Model.Class, e.Record.ID())
	if err != nil {
		return nil, err
	}
	if certificate == nil {
		return Error(e.Context, "No existing SSL certificate found for this database.")
	}
	host, err := e.Host()
	if err != nil {
		return nil, err
	}
	if host == nil {
		text, err := e.missingServer("sslCertificates")
		if err != nil {
			return nil, err
		}
		return Error(e.Context, phpvalue.EscapeHTML(text))
	}
	authority, err := e.authority(host.ID)
	if err != nil {
		return nil, err
	}
	if authority == nil {
		// generateCaCertificate() runs commands on the server.
		env, err := e.env()
		if err != nil {
			return nil, err
		}
		if err := e.Unit.Commit(); err != nil {
			return nil, err
		}
		server, err := remote.LoadServer(e.Unit.Ctx, e.App.DB, host.ID)
		if err != nil {
			return nil, err
		}
		if _, err := certs.EnsureCA(e.Unit.Ctx, env, server); err != nil {
			return Error(e.Context, phpvalue.EscapeHTML(err.Error()))
		}
		if authority, err = e.authority(host.ID); err != nil {
			return nil, err
		}
	}
	server, err := remote.LoadServer(e.Unit.Ctx, e.Unit.Tx, certificate.ServerID)
	if err != nil {
		return nil, err
	}
	owner := certs.Database{Class: e.Record.Model.Class, ID: e.Record.ID(), Name: certificate.CommonName, Directory: phpvalue.OrEmpty(certificate.ConfigurationDir),
		Mount: phpvalue.OrEmpty(certificate.MountPath), PEM: e.kind == "mongodb"}
	names, _ := certificate.SubjectAlternativeNames.Decode().([]any)
	for _, name := range names {
		owner.Names = append(owner.Names, apiwrite.String(name))
	}
	if err := owner.Create(e.Unit, server, &certs.Pair{Certificate: authority.SSLCertificate.Text(e.Unit.Crypt), Key: authority.SSLPrivateKey.Text(e.Unit.Crypt)}); err != nil {
		return Error(e.Context, phpvalue.EscapeHTML(err.Error()))
	}
	uuid, err := e.serverUUID(host.ID)
	if err != nil {
		return nil, err
	}
	if err := e.Unit.Audit("ui.database.ssl_certificate_regenerated", apiwrite.M("team_id", e.TeamID, "database_uuid", e.Record.UUID(), "database_name", e.Record.Get("name"),
		"database_type", "standalone-"+e.kind, "server_uuid", uuid)); err != nil {
		return nil, err
	}
	return Success(e.Context, "SSL certificates regenerated. Restart database to apply changes.")
}
