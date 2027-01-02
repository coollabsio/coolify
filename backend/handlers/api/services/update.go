package services

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/compose"
	"app/internal/composestore"
	"app/internal/dns"
	"app/internal/services"
	"app/models"
)

var updateFields = []string{"name", "description", "instant_deploy", "docker_compose_raw", "connect_to_docker_network", "urls", "force_domain_override",
	"is_container_label_escape_enabled", "redact_all_env_values_in_logs", "include_coolify_default_variables"}

func Update(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, err := c.Body()
	if err != nil {
		return nil, err
	}
	service, err := c.FindRouted("service")
	if err != nil {
		return nil, err
	}
	if err := c.Authorize("update", service); err != nil {
		return nil, err
	}
	if in.Has("redact_all_env_values_in_logs") || in.Has("include_coolify_default_variables") {
		if err := c.Authorize("manageEnvironment", service); err != nil {
			return nil, err
		}
	}
	if in.Boolean("instant_deploy", false) {
		if !c.P.HasAbility("deploy") {
			return nil, apiwrite.FailMessage(403, missingDeploy)
		}
		if err := c.Authorize("deploy", service); err != nil {
			return nil, err
		}
	}
	rules := slices.Concat([]apiwrite.FieldRules{
		apiwrite.F("name", apiwrite.RulesOf("nameRules(required: false, nullable: false)")...),
		apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...),
		apiwrite.F("instant_deploy", "boolean"),
		apiwrite.F("connect_to_docker_network", "boolean"),
		apiwrite.F("docker_compose_raw", "string|nullable"),
	}, urlRules(), []apiwrite.FieldRules{
		apiwrite.F("force_domain_override", "boolean"),
		apiwrite.F("is_container_label_escape_enabled", "boolean"),
		apiwrite.F("redact_all_env_values_in_logs", "boolean"),
		apiwrite.F("include_coolify_default_variables", "boolean"),
	})
	if errs := in.Validate(messages(), rules...).Extra(in, updateFields...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}
	if in.Has("docker_compose_raw") {
		if err := setCompose(c, service.Record, in.Get("docker_compose_raw")); err != nil {
			return nil, err
		}
	}
	for _, field := range []string{"name", "description", "connect_to_docker_network"} {
		if in.Has(field) {
			if err := service.Set(field, in.Get(field)); err != nil {
				return nil, err
			}
		}
	}
	if err := setFlags(service.Record, in, "is_container_label_escape_enabled", "redact_all_env_values_in_logs", "include_coolify_default_variables"); err != nil {
		return nil, err
	}

	records := dns.Of(c, service.Record)
	hostnames, err := records.HostnamesByModel()
	if err != nil {
		return nil, err
	}
	changed := slices.Contains(service.Dirty(), "docker_compose_raw")
	var store *composestore.Service
	err = c.InTransaction(func() error {
		if err := c.Save(service.Record); err != nil {
			return err
		}
		store, err = composestore.LoadService(c.Unit, service.Record)
		if err != nil {
			return err
		}
		if _, err := store.ParseRows(); err != nil || !changed {
			return err
		}
		parsed, err := models.Of[models.Service](service.Record)
		if err != nil {
			return err
		}
		return services.EnsureAccepted(c, parsed)
	})
	if err != nil {
		return rejection(c, err)
	}
	refused, err := applyURLs(c, service.Record, in)
	if err != nil {
		return nil, err
	}
	if refused != nil {
		if err := c.Restart(); err != nil {
			return nil, err
		}
		return apiwrite.JSON(refused.reply())
	}
	if err := records.QueueChanges(hostnames); err != nil {
		return nil, err
	}
	if apiwrite.Bool(in.Get("instant_deploy")) {
		start(c, service.Record)
	}
	fields := slices.DeleteFunc(slices.Clone(updateFields), func(field string) bool { return !in.Has(field) })
	if err := audit(c, "updated", service.Record, "changed_fields", fields); err != nil {
		return nil, err
	}
	// A rollback cannot undo a write on the server.
	if err := store.SaveLegacyFiles(); err != nil {
		return nil, err
	}
	return reply(c, 200, service.Record)
}

func setCompose(c *apiwrite.Call, service *apiwrite.Record, value any) error {
	source, err := decodeCompose(value)
	if err != nil {
		return err
	}
	if !c.P.HasAbility("deploy") {
		store, err := composestore.LoadService(c.Unit, service)
		if err != nil {
			return err
		}
		writes, err := compose.HasNewFileContent(store.State, source)
		if err != nil {
			return err
		}
		if writes {
			return apiwrite.FailMessage(403, missingDeploy+". Coolify writes the file content on the server immediately, so it needs a token with the deploy permission.")
		}
	}
	return service.Set("docker_compose_raw", source)
}
