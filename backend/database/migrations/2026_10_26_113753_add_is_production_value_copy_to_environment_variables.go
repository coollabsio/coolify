package migrations

import (
	"context"
	"strings"

	"app/internal/phpvalue"

	"go.laravel.com/schema"
)

func addIsProductionValueCopyToEnvironmentVariables(ctx context.Context) error {
	if err := schema.Alter(ctx, "environment_variables", func(table *schema.Blueprint) {
		table.Boolean("is_production_value_copy").Default(false)
	}); err != nil {
		return err
	}
	return markProductionCopies(newRun(ctx))
}

// markProductionCopies finds the preview variables with the production value, so that they stay copies when it changes.
func markProductionCopies(r *run) error {
	const application = `resourceable_type = 'App\Models\Application'`
	// value is the accessor of EnvironmentVariable, which removes the line breaks around a single line.
	value := func(variable row) (string, bool) {
		plain, ok := r.variable(variable.text("value"))
		if trimmed := strings.Trim(plain, "\r\n"); !strings.Contains(trimmed, "\n") {
			plain = trimmed
		}
		return plain, ok && phpvalue.Filled(plain)
	}
	return r.each("environment_variables", "resourceable_id key value", application+" AND is_preview = true", func(previews []row) error {
		ids, keys := make([]string, len(previews)), make([]string, len(previews))
		for i, preview := range previews {
			ids[i], keys[i] = preview.text("resourceable_id"), preview.text("key")
		}
		list, err := r.rows("SELECT resourceable_id, key, value FROM environment_variables WHERE "+application+" AND is_preview = false AND resourceable_id::text = ANY($1) AND key = ANY($2) ORDER BY id", ids, keys)
		if err != nil {
			return err
		}
		production := map[[2]string]string{}
		for _, variable := range list {
			production[[2]string{variable.text("resourceable_id"), variable.text("key")}], _ = value(variable)
		}
		for _, preview := range previews {
			text, filled := value(preview)
			if filled && production[[2]string{preview.text("resourceable_id"), preview.text("key")}] == text {
				if err := r.save("environment_variables", preview.text("id"), changes{"is_production_value_copy": true}); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
