package envvars

import (
	"context"

	"app/internal/apiwrite"
	"app/internal/compose"

	"app/models"
)

// RequiredMessage refuses an empty value for a required variable.
const RequiredMessage = "Required environment variables cannot be empty."

// LacksValue tells whether value leaves a required variable empty.
func LacksValue(required bool, value any) bool {
	return required && compose.WithoutEdgeLineBreaks(apiwrite.String(value)) == ""
}

// HasDuplicate tells whether another variable of the same resource and preview scope has the key.
func HasDuplicate(ctx context.Context, resource *apiwrite.Record, variable *models.EnvironmentVariable, key string) (bool, error) {
	return models.Exists[models.EnvironmentVariable](ctx, "resourceable_type=$1 AND resourceable_id=$2 AND is_preview=$3 AND key=$4 AND id<>$5", resource.Model.Class, resource.ID(), variable.IsPreview, key, variable.ID)
}

// NeededByCompose tells whether the Compose file of an application or service needs this row. An extra copy can go.
func NeededByCompose(ctx context.Context, resource *apiwrite.Record, variable *models.EnvironmentVariable) (bool, error) {
	if !compose.UsesVariable(resource.Text("docker_compose"), variable.Key) {
		return false, nil
	}
	duplicate, err := HasDuplicate(ctx, resource, variable, variable.Key)
	return !duplicate, err
}
