package migrations

import (
	"context"
	"slices"

	"app/internal/compose/php"

	"go.laravel.com/schema"
)

func addAccessGrantsToTeamMembersAndTokens(ctx context.Context) error {
	if err := addMissing(ctx, "team_user", "access", func(table *schema.Blueprint) {
		table.JSON("access").Nullable()
	}); err != nil {
		return err
	}
	if err := addMissing(ctx, "personal_access_tokens", "scopes", func(table *schema.Blueprint) {
		table.JSON("scopes").Nullable()
	}); err != nil {
		return err
	}
	return addDeleteAbility(newRun(ctx))
}

// addDeleteAbility keeps what a token could do before "delete" became an ability of its own.
func addDeleteAbility(r *run) error {
	return r.change("personal_access_tokens", "abilities", "", func(token row) changes {
		abilities, _ := php.DecodeJSON(token.text("abilities")).(*php.Array)
		if abilities == nil || !slices.Contains(abilities.Values(), any("write")) || slices.Contains(abilities.Values(), any("delete")) {
			return nil
		}
		abilities.Append("delete")
		return changes{"abilities": php.EncodeJSON(abilities)}
	})
}
