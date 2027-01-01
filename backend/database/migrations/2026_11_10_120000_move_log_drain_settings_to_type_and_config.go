package migrations

import (
	"context"
	"strings"

	"app/internal/compose/php"
	"app/internal/phpvalue"

	"go.laravel.com/schema"
)

func moveLogDrainSettingsToTypeAndConfig(ctx context.Context) error {
	if err := addMissing(ctx, "server_settings", "logdrain_type", func(table *schema.Blueprint) {
		table.String("logdrain_type").Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "server_settings", "logdrain_config", func(table *schema.Blueprint) {
		table.Text("logdrain_config").Nullable()
	}); err != nil {
		return err
	}
	if has, err := schema.HasColumn(ctx, "server_settings", "is_logdrain_newrelic_enabled"); err != nil {
		return err
	} else if has {
		if err := moveLogDrains(newRun(ctx)); err != nil {
			return err
		}
		if err := schema.Alter(ctx, "server_settings", func(table *schema.Blueprint) {
			table.DropColumn("is_logdrain_newrelic_enabled", "is_logdrain_axiom_enabled", "is_logdrain_custom_enabled", "is_logdrain_cloudwatch_enabled", "logdrain_newrelic_license_key", "logdrain_newrelic_base_uri", "logdrain_axiom_api_key", "logdrain_axiom_dataset_name", "logdrain_axiom_domain", "logdrain_custom_config", "logdrain_custom_config_parser", "logdrain_cloudwatch_region", "logdrain_cloudwatch_group", "logdrain_cloudwatch_stream_prefix")
		}); err != nil {
			return err
		}
	}
	return nil
}

func moveLogDrains(r *run) error {
	drains := []struct {
		kind    string
		columns [][2]string
	}{
		{"newrelic", [][2]string{{"license_key", "logdrain_newrelic_license_key"}, {"base_uri", "logdrain_newrelic_base_uri"}}},
		{"axiom", [][2]string{{"api_key", "logdrain_axiom_api_key"}, {"dataset_name", "logdrain_axiom_dataset_name"}, {"domain", "logdrain_axiom_domain"}}},
		{"custom", [][2]string{{"config", "logdrain_custom_config"}, {"parser_config", "logdrain_custom_config_parser"}}},
		{"cloudwatch", [][2]string{{"region", "logdrain_cloudwatch_region"}, {"group", "logdrain_cloudwatch_group"}, {"stream_prefix", "logdrain_cloudwatch_stream_prefix"}}},
	}
	var columns []string
	for _, drain := range drains {
		columns = append(columns, "is_logdrain_"+drain.kind+"_enabled")
		for _, column := range drain.columns {
			columns = append(columns, column[1])
		}
	}
	return r.change("server_settings", strings.Join(columns, " "), "", func(settings row) changes {
		c, config := changes{"logdrain_type": nil, "logdrain_config": nil}, php.NewArray()
		for _, drain := range drains {
			if c["logdrain_type"] == nil && settings.is("is_logdrain_"+drain.kind+"_enabled") {
				c["logdrain_type"] = drain.kind
			}
			options := php.NewArray()
			for _, column := range drain.columns {
				value := settings.text(column[1])
				if plain, encrypted := r.decrypt(value); encrypted && column[1] == "logdrain_custom_config" {
					value = plain
				}
				if phpvalue.Filled(value) {
					options.Set(column[0], value)
				}
			}
			if options.Len() > 0 {
				config.Set(drain.kind, options)
			}
		}
		if config.Len() > 0 {
			c["logdrain_config"] = r.encrypt(php.EncodeJSON(config))
		}
		return c
	})
}
