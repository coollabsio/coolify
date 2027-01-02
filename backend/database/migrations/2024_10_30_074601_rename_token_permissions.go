package migrations

import (
	"context"
	"slices"

	"app/internal/compose/php"
)

func renameTokenPermissions(ctx context.Context) error {
	return renameAbilities(newRun(ctx))
}

func renameAbilities(r *run) error {
	return r.change("personal_access_tokens", "abilities", "", func(token row) changes {
		old, _ := php.DecodeJSON(token.text("abilities")).(*php.Array)
		has := func(name string) bool { return old != nil && slices.Contains(old.Values(), any(name)) }
		abilities := php.NewArray()
		if has("*") {
			abilities.Append("root")
		}
		if has("read-only") || has("view:sensitive") {
			abilities.Append("read")
		}
		if has("view:sensitive") {
			abilities.Append("read:sensitive")
		}
		if text := php.EncodeJSON(abilities); text != token.text("abilities") {
			return changes{"abilities": text, "updated_at": touch}
		}
		return nil
	})
}
