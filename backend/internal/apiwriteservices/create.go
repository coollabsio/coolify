package apiwriteservices

import (
	"crypto/rand"
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/apiwritetags"
	"app/internal/compose"
	"app/internal/composestore"
)

var (
	needsPredefinedNetwork = []string{"pgadmin", "databasus", "redis-insight"}
	withoutGzip            = map[string][]string{"beszel": {"beszel"}}
	withoutStripPrefix     = map[string][]string{"appwrite": {"appwrite", "appwrite-console", "appwrite-realtime"}, "rybbit": {"rybbit_backend"}}
)

func Create(c *apiwrite.Call) (*apiwrite.Response, error) {
	if fields, err := c.All(); err == nil && fields.Boolean("instant_deploy", false) && !canDeploy(c) {
		return nil, apiwrite.FailMessage(403, missingDeploy)
	}
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	rules := slices.Concat([]apiwrite.FieldRules{
		apiwrite.F("type", "string|required_without:docker_compose_raw"),
		apiwrite.F("docker_compose_raw", "string|required_without:type"),
		apiwrite.F("project_uuid", "string|required"),
		apiwrite.F("environment_name", "string|nullable"),
		apiwrite.F("environment_uuid", "string|nullable"),
		apiwrite.F("server_uuid", "string|required"),
		apiwrite.F("destination_uuid", "string|nullable"),
		apiwrite.F("name", apiwrite.RulesOf("nameRules(required: false, nullable: false)")...),
		apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...),
		apiwrite.F("instant_deploy", "boolean"),
		apiwrite.F("connect_to_docker_network", "boolean"),
	}, urlRules(), []apiwrite.FieldRules{
		apiwrite.F("force_domain_override", "boolean"),
		apiwrite.F("is_container_label_escape_enabled", "boolean"),
		apiwrite.F("redact_all_env_values_in_logs", "boolean"),
		apiwrite.F("tags", "array|nullable"),
		apiwrite.F("tags.*", "string|min:2"),
	})
	errs := in.Validate(messages(), rules...).Extra(in, "type", "name", "description", "project_uuid", "environment_name", "environment_uuid", "server_uuid",
		"destination_uuid", "instant_deploy", "docker_compose_raw", "connect_to_docker_network", "urls", "force_domain_override",
		"is_container_label_escape_enabled", "redact_all_env_values_in_logs", "tags")
	if errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	tags, err := tagNames(c, in)
	if err != nil {
		return nil, err
	}
	custom := in.Filled("docker_compose_raw")
	if in.Filled("type") && custom {
		return nil, apiwrite.FailMessage(422, "You cannot provide both service type and docker_compose_raw. Use one or the other.")
	}
	at, err := findPlace(c, in)
	if err != nil {
		return nil, err
	}
	// Unlock the server: the first command on it saves its host key on another connection.
	if err := c.Commit(); err != nil {
		return nil, err
	}

	var service *apiwrite.Record
	kind := "docker_compose"
	create := func() (*apiwrite.Record, error) { return createCustom(c, in, at) }
	if !custom {
		template, err := findTemplate(c, in.Text("type"))
		if err != nil {
			return nil, err
		}
		kind = template.Key
		create = func() (*apiwrite.Record, error) { return createFromTemplate(c, in, at, template) }
	}
	var refused *refusal
	err = c.InTransaction(func() (err error) {
		if service, err = create(); err != nil {
			return err
		}
		if refused, err = applyURLs(c, service, in); err == nil && refused != nil {
			err = errRefused
		}
		return err
	})
	if errors.Is(err, errRefused) {
		if err := c.Restart(); err != nil {
			return nil, err
		}
		c.ClearSearchCache(c.P.TeamID)
		return apiwrite.JSON(refused.reply())
	}
	if err != nil {
		return rejection(c, err)
	}
	if len(tags) > 0 {
		if err := apiwritetags.AttachNames(c, &apiwrite.Resource{Record: service}, tags); err != nil {
			return nil, err
		}
	}
	if _, err := dnsOf(c, service).QueueAutomatic(nil); err != nil {
		return nil, err
	}
	instantDeploy := apiwrite.Bool(in.Get("instant_deploy"))
	if instantDeploy {
		start(c, service)
	}
	if err := audit(c, "created", service, "service_type", kind, "instant_deploy", instantDeploy); err != nil {
		return nil, err
	}
	return reply(c, 201, service)
}

var errRefused = errors.New("the domains are refused")

func findTemplate(c *apiwrite.Call, name string) (*composestore.Template, error) {
	template, err := composestore.FindTemplate(c.Unit, name)
	if err != nil {
		return nil, err
	}
	if template != nil && template.Compose != "" {
		return template, validate(template.Compose)
	}
	message := "Invalid service type."
	if template != nil {
		message = "Service not found."
	}
	all, err := composestore.Templates(c.Unit)
	if err != nil {
		return nil, err
	}
	return nil, apiwrite.Fail(404, apiwrite.M("message", message, "valid_service_types", slices.Sorted(maps.Keys(all))))
}

func (at place) attributes(source string) *apiwrite.Map {
	return apiwrite.M("docker_compose_raw", source, "environment_id", at.environment.ID(), "server_id", at.server.ID(),
		"destination_id", at.destination.ID(), "destination_type", at.destination.Model.Class)
}

func setFlags(service *apiwrite.Record, in apiwrite.Input, fields ...string) error {
	for _, field := range fields {
		if in.Has(field) {
			if err := service.Set(field, in.Boolean(field, false)); err != nil {
				return err
			}
		}
	}
	return nil
}

func createCustom(c *apiwrite.Call, in apiwrite.Input, at place) (*apiwrite.Record, error) {
	// The second validation of PHP has other rules for this field only.
	if errs := in.Validate(messages(), apiwrite.F("destination_uuid", "string")); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	source, err := decodeCompose(in.Get("docker_compose_raw"))
	if err != nil {
		return nil, err
	}
	name := in.Get("name")
	if name == nil {
		name = "service-" + randomText(10)
	}
	service := c.New("service")
	attributes := at.attributes(source)
	attributes.Set("name", name)
	attributes.Set("description", in.Get("description"))
	connect := in.Get("connect_to_docker_network")
	if connect == nil {
		connect = false
	}
	attributes.Set("connect_to_docker_network", connect)
	for _, field := range attributes.Keys() {
		if err := service.Set(field, attributes.Get(field)); err != nil {
			return nil, err
		}
	}
	if err := setFlags(service, in, "is_container_label_escape_enabled", "redact_all_env_values_in_logs"); err != nil {
		return nil, err
	}
	if err := c.Save(service); err != nil {
		return nil, err
	}
	if _, err := composestore.ParseService(c.Unit, service); err != nil {
		return nil, err
	}
	return service, ensureAccepted(c, service)
}

// createFromTemplate is CreateServiceFromCompose with a one-click template.
func createFromTemplate(c *apiwrite.Call, in apiwrite.Input, at place, template *composestore.Template) (*apiwrite.Record, error) {
	if template.HasEnvs {
		return nil, errors.New("the environment lines of a service template are not ported")
	}
	attributes := at.attributes(template.Compose)
	attributes.Set("name", template.Key+"-"+randomText(10))
	attributes.Set("service_type", template.Key)
	attributes.Set("template_reference_hash", compose.Fingerprint(template.Compose))
	if in.Boolean("connect_to_docker_network", false) || slices.Contains(needsPredefinedNetwork, template.Key) {
		attributes.Set("connect_to_docker_network", true)
	}
	service, err := c.Create("service", attributes)
	if err != nil {
		return nil, err
	}
	name := in.Get("name")
	if name == nil {
		name = template.Key + "-" + service.UUID()
	}
	if err := service.Set("name", name); err != nil {
		return nil, err
	}
	if err := service.Set("description", in.Get("description")); err != nil {
		return nil, err
	}
	if err := setFlags(service, in, "is_container_label_escape_enabled", "redact_all_env_values_in_logs"); err != nil {
		return nil, err
	}
	if err := c.Save(service); err != nil {
		return nil, err
	}
	if _, err := composestore.ParseService(c.Unit, service); err != nil {
		return nil, err
	}
	return service, applyPrerequisites(c, service)
}

// applyPrerequisites is applyServiceApplicationPrerequisites(). PHP takes the
// template from the name of the service.
func applyPrerequisites(c *apiwrite.Call, service *apiwrite.Record) error {
	name := service.Text("name")
	if i := strings.LastIndex(name, "-"); i >= 0 {
		name = name[:i]
	}
	for field, names := range map[string][]string{"is_gzip_enabled": withoutGzip[name], "is_stripprefix_enabled": withoutStripPrefix[name]} {
		for _, name := range names {
			part, err := c.Load("service_application", "service_id=$1 AND name=$2", service.ID(), name)
			if err != nil {
				return err
			}
			if part == nil {
				continue
			}
			if err := part.Set(field, false); err != nil {
				return err
			}
			if err := c.Save(part); err != nil {
				return err
			}
		}
	}
	return nil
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

// randomText is str()->random($length).
func randomText(length int) string {
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	var out []byte
	for len(out) < length {
		var random [32]byte
		rand.Read(random[:])
		for _, b := range random {
			if len(out) < length && int(b) < 256/len(letters)*len(letters) {
				out = append(out, letters[int(b)%len(letters)])
			}
		}
	}
	return string(out)
}
