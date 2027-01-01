package servers

import (
	"slices"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/logdrain"
	"app/internal/phpvalue"
	"app/models"
)

func UpdateLogDrains(c *apiwrite.Call) (*apiwrite.Response, error) {
	in, server, settings, err := open(c)
	if err != nil {
		return nil, err
	}
	var allowed []string
	var rules []apiwrite.FieldRules
	for _, flag := range logdrain.Flags {
		allowed = append(allowed, flag.Name)
		rules = append(rules, apiwrite.F(flag.Name, "boolean"))
	}
	for _, field := range logdrain.Fields {
		allowed = append(allowed, field.Name)
		rules = append(rules, apiwrite.F(field.Name, append([]any{"nullable"}, field.Rules...)...))
	}
	if errs := in.Validate(apiwrite.APIMessages(nil), rules...).Extra(in, allowed...); errs.Any() {
		return nil, apiwrite.Invalid(errs)
	}

	saved, err := models.Get(c.Ctx, settings, "logdrain_config")
	if err != nil {
		return nil, err
	}
	stored, _ := saved.(*apiwrite.Map)
	config := apiwrite.M()
	for _, kind := range stored.Keys() {
		if values, ok := stored.Get(kind).(*apiwrite.Map); ok {
			config.Set(kind, values)
		}
	}
	for _, field := range logdrain.Fields {
		kind := string(field.Type)
		switch {
		case in.Filled(field.Name):
			if config.Child(kind) == nil {
				config.Set(kind, apiwrite.M())
			}
			config.Child(kind).Set(field.Key, in.Get(field.Name))
		case in.Has(field.Name) && config.Child(kind) != nil:
			config.Child(kind).Delete(field.Key)
		}
	}
	for _, kind := range slices.Clone(config.Keys()) {
		if config.Child(kind).Len() == 0 {
			config.Delete(kind)
		}
	}

	kind := logdrain.Type(phpvalue.OrEmpty(settings.LogdrainType))
	var enabled []logdrain.Flag
	for _, flag := range logdrain.Flags {
		if in.Has(flag.Name) && in.Boolean(flag.Name, false) {
			enabled = append(enabled, flag)
		} else if in.Has(flag.Name) && kind == flag.Type {
			kind = ""
		}
	}
	errs := apiwrite.NewErrors()
	if len(enabled) > 1 {
		for _, flag := range enabled {
			errs.Add(flag.Name, "Only one log drain can be enabled at a time.")
		}
		return nil, apiwrite.Invalid(errs)
	}
	if len(enabled) == 1 {
		if kind != "" && kind != enabled[0].Type {
			return nil, apiwrite.InvalidField(enabled[0].Name, enabled[0].Type.Label()+" cannot be enabled together with another log drain.")
		}
		kind = enabled[0].Type
	}
	if kind != "" {
		values := apiwrite.M()
		var used []apiwrite.FieldRules
		for i, field := range logdrain.Fields {
			if field.Type != kind {
				continue
			}
			value := config.Child(string(kind)).Get(field.Key)
			if field.Required && apiwrite.Blank(value) {
				errs.Add(field.Name, field.Label+" is required when the "+kind.Label()+" log drain is enabled.")
			}
			values.Set(field.Name, value)
			used = append(used, rules[len(logdrain.Flags)+i])
		}
		// The request can turn a drain on without its other fields, so check the stored values too.
		if !errs.Any() {
			errs = apiwrite.Input{Map: values}.Validate(apiwrite.APIMessages(nil), used...)
		}
		if errs.Any() {
			return nil, apiwrite.Invalid(errs)
		}
	}
	var newType, newConfig any
	if kind != "" {
		newType = string(kind)
	}
	if config.Len() > 0 {
		newConfig = config
	}
	if err := models.Update(c.Ctx, settings, apiwrite.M("logdrain_type", newType, "logdrain_config", newConfig)); err != nil {
		return nil, err
	}
	if _, ok, err := functional(c, server); err != nil {
		return nil, err
	} else if ok {
		action := `App\Actions\Server\StopLogDrain`
		if kind != "" {
			action = `App\Actions\Server\StartLogDrain`
		}
		c.Dispatch(handoff.Job{Class: action, Args: handoff.Args{"server": handoff.Model("Server", server.ID())}})
	}
	if err := c.Audit("api.server.log_drains.updated", auditContext(c, server, "changed_fields", changed(in, allowed))); err != nil {
		return nil, err
	}
	return reply(c, server, "log-drains")
}
