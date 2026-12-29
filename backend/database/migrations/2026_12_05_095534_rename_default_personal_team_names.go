package migrations

import (
	"context"
	"strings"

	"app/internal/identity"
)

func renameDefaultPersonalTeamNames(ctx context.Context) error {
	return renamePersonalTeams(newRun(ctx))
}

func renamePersonalTeams(r *run) error {
	return r.change("teams", "name", "personal_team = true", func(team row) changes {
		user, old := strings.CutSuffix(team.text("name"), "'s Team")
		if !old {
			return nil
		}
		return changes{"name": identity.PersonalTeamName(user), "updated_at": touch}
	})
}
