package migrations

import (
	"context"
	"slices"

	"app/internal/phpvalue"
)

func removeDuplicateEnvironmentVariables(ctx context.Context) error {
	return removeDuplicateVariables(newRun(ctx))
}

// removeDuplicateVariables keeps the newest variable with a value, or else the newest one.
func removeDuplicateVariables(r *run) error {
	list, err := r.rows(`SELECT id, value, dense_rank() OVER (ORDER BY resourceable_type, resourceable_id, is_preview, key) AS variable FROM (
			SELECT *, count(*) OVER (PARTITION BY resourceable_type, resourceable_id, is_preview, key) AS copies FROM environment_variables
			WHERE resourceable_type IS NOT NULL AND resourceable_id IS NOT NULL
		) AS counted WHERE copies > 1 ORDER BY variable, updated_at DESC, id DESC`)
	if err != nil {
		return err
	}
	for len(list) > 0 {
		end := slices.IndexFunc(list, func(item row) bool { return item.text("variable") != list[0].text("variable") })
		if end < 0 {
			end = len(list)
		}
		copies := list[:end]
		list = list[end:]
		kept := max(0, slices.IndexFunc(copies, func(item row) bool {
			plain, readable := r.variable(item.text("value"))
			// A value that this key cannot read is not known to be empty.
			return item.text("value") != "" && (!readable || phpvalue.Filled(plain))
		}))
		for i, item := range copies {
			if i == kept {
				continue
			}
			if err := r.exec("DELETE FROM environment_variables WHERE id = $1::bigint", item.text("id")); err != nil {
				return err
			}
		}
	}
	return nil
}
