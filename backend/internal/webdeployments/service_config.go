package webdeployments

import (
	"context"
	"errors"
	"strings"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/apiwriteservices"
	"app/internal/compose"
	"app/internal/composestore"
	"app/internal/dockerconf"
	"app/internal/inertia"
	"app/internal/redaction"
	"app/internal/remote"
	"app/internal/servicefiles"
	"app/internal/webauth"
	"app/internal/webresource"
)

func init() {
	webresource.AddSection(webresource.Section{Routes: []string{"project.service.configuration"}, Component: "ServiceConfiguration", Props: serviceConfigurationProps})
	webresource.AddAction(onlyService, "configuration.save", webresource.Action("update", saveService))
	webresource.AddAction(onlyService, "configuration.network", webresource.Action("update", serviceSwitch("connectToDockerNetwork", "connect_to_docker_network", "Service settings saved.")))
	webresource.AddAction(onlyService, "configuration.label-escape", webresource.Action("update", serviceSwitch("isContainerLabelEscapeEnabled", "is_container_label_escape_enabled", "Service updated successfully")))
	webresource.AddAction(onlyService, "configuration.compose.validate", webresource.Action("update", validateCompose))
}

func serviceConfigurationProps(p *webresource.Page) (inertia.Props, error) {
	update, err := p.Can("update")
	if err != nil {
		return nil, err
	}
	link, err := p.ConfigLink()
	if err != nil {
		return nil, err
	}
	reveal, err := p.Can("manageEnvironment")
	if err != nil {
		return nil, err
	}
	list, err := serviceFields(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	fields := []inertia.Props{}
	for _, field := range list {
		var value any
		if field.value != nil && !field.locked && reveal {
			value = *field.value
		}
		fields = append(fields, inertia.P("key", field.key, "serviceName", field.service, "name", field.name, "value", value, "isPassword", field.password,
			"required", strings.Contains(field.rules, "required"), "customHelper", textOrNull(field.helper), "isLocked", field.locked))
	}
	source, err := composeProps(p)
	if err != nil {
		return nil, err
	}
	details, err := serviceDetails(p)
	if err != nil {
		return nil, err
	}
	documentation, err := documentationURL(p)
	if err != nil {
		return nil, err
	}
	parts, err := partsProps(p)
	if err != nil {
		return nil, err
	}
	version := any(nil)
	if dockerconf.Dev() {
		version = p.Record.Text("compose_parsing_version")
	}
	return inertia.P("canUpdate", update, "configLink", link, "isPasswordHiddenForMember", !reveal, "parserVersion", version,
		"form", inertia.P("name", p.Record.Text("name"), "description", p.Record.Get("description"), "connectToDockerNetwork", apiwrite.Bool(p.Record.Get("connect_to_docker_network"))),
		"fields", fields, "compose", source, "details", details, "documentationUrl", documentation, "resources", parts,
		"urls", inertia.P("save", p.Link("configuration.save"), "network", p.Link("configuration.network"), "validateCompose", p.Link("configuration.compose.validate"),
			"labelEscape", p.Link("configuration.label-escape"))), nil
}

// composeProps gives the Compose files to users who can change the service, without the locked values.
func composeProps(p *webresource.Page) (any, error) {
	if !p.CanIgnoringFile() {
		return nil, nil
	}
	reader := access.Principal{}
	if principal := p.Unit.Principal(); principal != nil {
		reader = *principal
	}
	owner, err := redaction.Load(p.Unit.Ctx, p.Unit.Tx, p.Record.Model.Class, p.Record.ID())
	if err != nil {
		return nil, err
	}
	var generated *string
	if p.Record.Raw("docker_compose") != nil {
		generated = new(p.Record.Text("docker_compose"))
	}
	if generated, err = owner.Compose(reader, generated); err != nil {
		return nil, err
	}
	return inertia.P("raw", p.Record.Get("docker_compose_raw"), "generated", generated, "isContainerLabelEscapeEnabled", apiwrite.Bool(p.Record.Get("is_container_label_escape_enabled")),
		"canValidate", apiwrite.Blank(p.Record.Get("service_type"))), nil
}

func serviceParts(p *webresource.Page) (applications, databases []*apiwrite.Record, err error) {
	if applications, err = p.Unit.List("service_application", "id", "service_id=$1", p.Record.ID()); err != nil {
		return nil, nil, err
	}
	databases, err = p.Unit.List("service_database", "id", "service_id=$1", p.Record.ID())
	return applications, databases, err
}

func serviceDetails(p *webresource.Page) (inertia.Props, error) {
	server, err := of(p).server(p.Unit)
	if err != nil {
		return nil, err
	}
	var on any
	if server != nil {
		on = inertia.P("name", server.Text("name"), "uuid", server.UUID())
	}
	applications, databases, err := serviceParts(p)
	if err != nil {
		return nil, err
	}
	names := func(parts []*apiwrite.Record) []inertia.Props {
		list := []inertia.Props{}
		for _, part := range parts {
			name := part.Text("name")
			if apiwrite.Bool(part.Get("human_name")) {
				name = part.Text("human_name")
			}
			list = append(list, inertia.P("name", name, "uuid", part.UUID()))
		}
		return list
	}
	return inertia.P("name", p.Record.Text("name"), "uuid", p.Record.UUID(), "environment", inertia.P("name", p.Environment.Name, "uuid", p.Environment.UUID),
		"project", inertia.P("name", p.Project.Name, "uuid", p.Project.UUID), "server", on, "stackApplications", names(applications), "stackDatabases", names(databases)), nil
}

// documentationURL is Service::documentation().
func documentationURL(p *webresource.Page) (any, error) {
	entries, err := composestore.Catalog(p.Unit)
	if err != nil {
		return nil, err
	}
	names := []string{composestore.TypeOf("", p.Record.Text("name"))}
	if names[0] == "denoKV" {
		names = append(names, "deno-kv")
	}
	for _, name := range names {
		for _, entry := range entries {
			if entry.Key == name && entry.Data.Has("documentation") {
				return entry.Data.Get("documentation"), nil
			}
		}
	}
	return "https://coolify.io/docs", nil
}

func serviceSwitch(field, column, message string) func(*webresource.Page) (*webauth.Response, error) {
	return func(p *webresource.Page) (*webauth.Response, error) {
		in, err := validate(p.Context, apiwrite.F(field, "required|boolean"))
		if err != nil {
			return nil, err
		}
		if err := p.Record.Set(column, in.Boolean(field, false)); err != nil {
			return nil, err
		}
		if err := p.Unit.Save(p.Record); err != nil {
			return nil, err
		}
		return webresource.Success(p.Context, message)
	}
}

// serviceServer is $service->server.
func serviceServer(p *webresource.Page) (*remote.Server, error) {
	return remote.LoadServer(p.Unit.Ctx, p.Unit.Tx, apiwrite.Int(p.Record.Raw("server_id")))
}

func validateCompose(p *webresource.Page) (*webauth.Response, error) {
	in, err := validate(p.Context, apiwrite.F("dockerComposeRaw", "nullable|string"))
	if err != nil {
		return nil, err
	}
	server, err := serviceServer(p)
	if err != nil {
		return nil, err
	}
	refused := func(message string) (*webauth.Response, error) {
		return webresource.Error(p.Context, "Invalid docker-compose file.\n"+e(message))
	}
	// PHP answers the TypeError of a missing file, with the path of its source file.
	if apiwrite.Blank(in.Get("dockerComposeRaw")) {
		return refused("The Compose file is empty.")
	}
	text, err := compose.FileForCheck(in.Text("dockerComposeRaw"))
	if err != nil {
		return refused(err.Error())
	}
	command := "docker compose --project-directory " + remote.Quote(composestore.Workdir(p.Record)) + " -f - config --no-interpolate --no-path-resolution -q"
	if server.IsNonRoot() {
		command = "sudo " + command
	}
	err = p.Unit.Remote.RunWithInput(p.Unit.Ctx, server, command, text, remote.Opts{})
	if failed, ok := errors.AsType[*remote.Error](err); ok {
		return refused(failed.Message)
	}
	if err != nil {
		return nil, err
	}
	return webresource.Success(p.Context, "Docker compose is valid.")
}

// refusal is the text of an exception that a page of a service shows in a toast. Other errors are internal.
func refusal(err error) (string, bool) {
	if refused, ok := errors.AsType[*compose.Error](err); ok {
		return refused.Message, true
	}
	if message, ok := apiwriteservices.Rejected(err); ok {
		return message, true
	}
	// The queue refuses a preview that does not exist.
	if message := `No query results for model [App\Models\ApplicationPreview].`; err.Error() == message {
		return message, true
	}
	return shown(err)
}

func scalarText(value any) *string {
	switch value.(type) {
	case nil, []any, *apiwrite.Map:
		return nil
	}
	return new(apiwrite.String(value))
}

// saveService saves the form, the settings of the known images and the Compose file of the service.
func saveService(p *webresource.Page) (*webauth.Response, error) {
	fields, err := serviceFields(p.Unit, p.Record)
	if err != nil {
		return nil, err
	}
	environment, err := p.Can("manageEnvironment")
	if err != nil {
		return nil, err
	}
	err = submitService(p, fields, environment)
	message, known := "", true
	if err != nil {
		if message, known = refusal(err); !known {
			return nil, err
		}
		// The hash below saves the record, and must not save the refused form with it.
		if err := p.Unit.Refresh(p.Record); err != nil {
			return nil, err
		}
	}
	if p.Record.Raw("config_hash") == nil {
		if _, err := servicefiles.Changed(p.Unit, p.Record, true); err != nil {
			return nil, err
		}
	}
	if err != nil {
		return webresource.Error(p.Context, e(message))
	}
	return webresource.Success(p.Context, "Service saved.")
}

func submitService(p *webresource.Page, fields []serviceField, environment bool) error {
	in := p.Form()
	submitted, _ := in.Get("fields").(*apiwrite.Map)
	values := apiwrite.M()
	if submitted != nil {
		for _, key := range submitted.Keys() {
			values.Set(key, apiwrite.M("value", submitted.Get(key)))
		}
	}
	form := apiwrite.Input{Map: apiwrite.M("name", in.Get("name"), "description", in.Get("description"), "dockerComposeRaw", in.Get("dockerComposeRaw"),
		"connectToDockerNetwork", in.Get("connectToDockerNetwork"), "fields", values)}
	messages := apiwrite.Messages{"name.required": "The Name field is required.", "dockerComposeRaw.required": "The Docker Compose Raw field is required."}
	for key, message := range apiwrite.MessagesOf("combinedMessages()") {
		messages[key] = message
	}
	rules := []apiwrite.FieldRules{apiwrite.F("dockerComposeRaw", "required"), apiwrite.F("name", apiwrite.RulesOf("nameRules()")...),
		apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...), apiwrite.F("connectToDockerNetwork", "nullable")}
	for _, field := range fields {
		name := "fields." + field.key + ".value"
		messages["attributes."+name] = field.name
		if !field.locked {
			rules = append(rules, apiwrite.F(name, field.rules))
		}
	}
	if errs := form.Validate(messages, rules...); errs.Any() {
		return webauth.Errors(errs)
	}
	network := booleanOrNull(form.Get("connectToDockerNetwork"))
	source := form.Text("dockerComposeRaw")
	for _, pair := range [][2]any{{"name", form.Text("name")}, {"description", form.Get("description")}, {"docker_compose_raw", source},
		{"connect_to_docker_network", network}} {
		if pair[0] == "connect_to_docker_network" && network == nil {
			continue
		}
		if err := p.Record.Set(pair[0].(string), pair[1]); err != nil {
			return err
		}
	}
	changed := p.Record.Raw("docker_compose_raw") != p.Record.OriginalRaw("docker_compose_raw")
	if err := compose.Validate(source); err != nil {
		return err
	}
	// PHP answers the error of the database, with its statement.
	if network == nil {
		return &webauth.Abort{Status: 422, Message: "The connect to docker network field must be true or false."}
	}
	var editable []serviceField
	for _, field := range fields {
		if !field.locked && submitted != nil && submitted.Has(field.key) {
			field.value = scalarText(submitted.Get(field.key))
			editable = append(editable, field)
		}
	}
	err := inTransaction(p, func() error {
		if err := p.Unit.Save(p.Record); err != nil {
			return err
		}
		if environment {
			if err := saveServiceFields(p.Unit, p.Record, editable); err != nil {
				return err
			}
		}
		if _, err := composestore.ParseService(p.Unit, p.Record); err != nil || !changed {
			return err
		}
		return apiwriteservices.EnsureAccepted(callOf(p), p.Record)
	})
	if err != nil {
		return err
	}
	return writeServiceFiles(p)
}

// booleanOrNull is filter_var($value, FILTER_VALIDATE_BOOLEAN, FILTER_NULL_ON_FAILURE).
func booleanOrNull(value any) any {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case []any, *apiwrite.Map:
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(apiwrite.String(value))) {
	case "1", "true", "on", "yes":
		return true
	case "0", "false", "off", "no", "":
		return false
	}
	return nil
}

// writeServiceFiles is saveComposeConfigs(). It commits first, because the saved form stays when the server refuses a file.
func writeServiceFiles(p *webresource.Page) error {
	if err := p.Unit.Commit(); err != nil {
		return err
	}
	if err := p.Unit.Refresh(p.Record); err != nil {
		return err
	}
	server, err := serviceServer(p)
	if err != nil {
		return err
	}
	files, err := servicefiles.ReadForEdit(p.Unit, p.Record, server)
	if err != nil {
		return err
	}
	return files.Save(context.Context(p))
}
