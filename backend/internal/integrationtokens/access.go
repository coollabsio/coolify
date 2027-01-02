package integrationtokens

import (
	"context"
	"slices"

	"app/internal/apiwrite"
	"app/internal/phpvalue"
	"app/internal/sqltext"
	"app/models"
)

func IsSecretManager(provider string) bool {
	return provider == "doppler" || provider == "infisical" || provider == "vault"
}

// A nil Access leaves the grants unchanged. A nil selection grants all, an empty list grants none.
type Access struct {
	Selected, Loaded []string
	Form             bool
}

// UUIDs preserves null and sorts a validated list for comparison with the stored grants.
func UUIDs(value any) []string {
	if value == nil {
		return nil
	}
	out := []string{}
	for _, v := range phpvalue.Items(value) {
		out = append(out, apiwrite.String(v))
	}
	slices.Sort(out)
	return out
}

func equalAccess(a, b []string) bool { return (a == nil) == (b == nil) && slices.Equal(a, b) }

func AuditAccess(uuids []string) any {
	if uuids == nil {
		return "all"
	}
	return phpvalue.AnyList(uuids)
}

func EnvironmentAccess(ctx context.Context, token *models.IntegrationToken) ([]string, error) {
	if !token.RestrictToEnvironments {
		return nil, nil
	}
	envs, err := models.ListOwned[models.Environment](ctx, token.TeamID, "",
		"id IN (SELECT environment_id FROM environment_integration_token WHERE integration_token_id=$2)", token.ID)
	if err != nil {
		return nil, err
	}
	return environmentUUIDs(envs), nil
}

func environmentUUIDs(envs []*models.Environment) []string {
	uuids := make([]string, len(envs))
	for i, e := range envs {
		uuids[i] = e.UUID
	}
	slices.Sort(uuids)
	return uuids
}

func existing(ctx context.Context, team int64, uuids []string) ([]*models.Environment, error) {
	if len(uuids) == 0 {
		return nil, nil
	}
	params := make([]sqltext.SQL, len(uuids))
	for i := range params {
		params[i] = sqltext.Param(i + 2)
	}
	return models.ListOwned[models.Environment](ctx, team, "", "uuid IN ("+sqltext.Join(params, ",")+")", phpvalue.AnyList(uuids)...)
}

// existingUUIDs drops environments that disappeared while the form was open.
func existingUUIDs(ctx context.Context, team int64, uuids []string) ([]string, error) {
	if uuids == nil {
		return nil, nil
	}
	envs, err := existing(ctx, team, uuids)
	if err != nil {
		return nil, err
	}
	return environmentUUIDs(envs), nil
}

// syncAccess runs after the provider check with the token locked or newly created.
func syncAccess(c *apiwrite.Call, token *models.IntegrationToken, access *Access) (before, after []string, err error) {
	if access == nil || (access.Form && equalAccess(access.Loaded, access.Selected)) {
		return nil, nil, nil
	}
	before, err = EnvironmentAccess(c.Ctx, token)
	if err != nil {
		return nil, nil, err
	}
	if access.Form {
		loaded, err := existingUUIDs(c.Ctx, token.TeamID, access.Loaded)
		if err != nil {
			return nil, nil, err
		}
		if !equalAccess(loaded, before) {
			return nil, nil, apiwrite.InvalidField("environment_uuids", "The environment access of this token changed after you opened this page. The current access is shown now. Make your changes again.")
		}
	}
	envs, err := existing(c.Ctx, token.TeamID, access.Selected)
	if err != nil {
		return nil, nil, err
	}
	if !IsSecretManager(token.Provider) || (!access.Form && len(envs) != len(access.Selected)) {
		return nil, nil, apiwrite.InvalidField("environment_uuids", "Select distinct environments belonging to this team.")
	}
	if access.Selected != nil {
		after = environmentUUIDs(envs)
	}
	if equalAccess(before, after) {
		return before, after, nil
	}
	if err := models.Update(c.Ctx, token, apiwrite.M("restrict_to_environments", after != nil)); err != nil {
		return nil, nil, err
	}
	if _, err := c.Tx.ExecContext(c.Ctx, "DELETE FROM environment_integration_token WHERE integration_token_id=$1", token.ID); err != nil {
		return nil, nil, err
	}
	for _, env := range envs {
		if _, err := c.Tx.ExecContext(c.Ctx, "INSERT INTO environment_integration_token (integration_token_id,environment_id) VALUES ($1,$2)", token.ID, env.ID); err != nil {
			return nil, nil, err
		}
	}
	return before, after, nil
}
