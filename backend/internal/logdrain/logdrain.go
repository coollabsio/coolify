// Package logdrain describes the log drains of a server. It ports the field
// definitions of App\Services\LogDrain for the settings API.
package logdrain

import (
	"app/internal/apiwrite"
)

// Type is a value of App\Enums\LogDrainType.
type Type string

const (
	NewRelic   Type = "newrelic"
	Axiom      Type = "axiom"
	Cloudwatch Type = "cloudwatch"
	Custom     Type = "custom"
)

func (t Type) Label() string {
	return map[Type]string{NewRelic: "New Relic", Axiom: "Axiom", Cloudwatch: "Amazon CloudWatch Logs", Custom: "Custom Fluent Bit"}[t]
}

// Field is one flat API field of LegacyLogDrainFields::FIELDS.
type Field struct {
	Name     string
	Type     Type
	Key      string // The key in logdrain_config.
	Label    string
	Required bool
	Rules    []any
}

// Flag turns one log drain on or off.
type Flag struct {
	Name string
	Type Type
}

var Flags = []Flag{
	{"is_logdrain_newrelic_enabled", NewRelic}, {"is_logdrain_axiom_enabled", Axiom},
	{"is_logdrain_custom_enabled", Custom}, {"is_logdrain_cloudwatch_enabled", Cloudwatch},
}

var Fields = []Field{
	{"logdrain_newrelic_license_key", NewRelic, "license_key", "License key", true, []any{"string", `regex:/^[a-zA-Z0-9_\-\.]+$/`}},
	{"logdrain_newrelic_base_uri", NewRelic, "base_uri", "Endpoint", true, []any{"string", "url"}},
	{"logdrain_axiom_dataset_name", Axiom, "dataset_name", "Dataset name", true, []any{"string", `regex:/^[a-zA-Z0-9_\-\.]+$/`}},
	{"logdrain_axiom_api_key", Axiom, "api_key", "API key", true, []any{"string", `regex:/^[a-zA-Z0-9_\-\.]+$/`}},
	{"logdrain_axiom_domain", Axiom, "domain", "Edge domain", false, []any{"string", apiwrite.RuleFunc(apiwrite.ValidHostname)}},
	{"logdrain_custom_config", Custom, "config", "Fluent Bit configuration", true, []any{"string", fluentBitRule(false)}},
	{"logdrain_custom_config_parser", Custom, "parser_config", "Parser configuration", false, []any{"string", fluentBitRule(true)}},
	{"logdrain_cloudwatch_region", Cloudwatch, "region", "Region", true, []any{"string", "max:64", `regex:/^[a-z]{2}(-[a-z]+)+-\d+$/`}},
	{"logdrain_cloudwatch_group", Cloudwatch, "group", "Log group", true, []any{"string", `regex:/^[\.\-_\/#A-Za-z0-9]{1,512}$/`}},
	{"logdrain_cloudwatch_stream_prefix", Cloudwatch, "stream_prefix", "Log stream prefix", false, []any{"string", "max:256", `regex:/^[A-Za-z0-9_\-\.\/#]*$/`}},
}

func fluentBitRule(parsersOnly bool) apiwrite.RuleFunc {
	return func(_ *apiwrite.Validation, _ string, value any) []string {
		if reason := CheckFluentBit(value, parsersOnly); reason != "" {
			return []string{"The :attribute is not allowed: " + reason}
		}
		return nil
	}
}
