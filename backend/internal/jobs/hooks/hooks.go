// Package hooks has the live jobs that follow a webhook of a Git provider or Stripe.
package hooks

import (
	"context"
	"database/sql"

	"app/internal/apiwrite"
	"app/internal/sqltext"
	"app/models"
)

func settingsOf(u *apiwrite.Unit, application int64) (*models.ApplicationSetting, error) {
	return models.First[models.ApplicationSetting](u.Ctx, "id", "application_id=$1", application)
}

// page is the URL path of an application. It is empty without an environment.
func page(ctx context.Context, db querier, app *models.Application) (string, error) {
	var project, environment string
	err := db.QueryRowContext(ctx, "SELECT p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", app.EnvironmentID).Scan(&project, &environment)
	return "/project/" + project + "/environment/" + environment + "/application/" + app.UUID, err
}

type querier interface {
	QueryRowContext(ctx context.Context, query sqltext.SQL, args ...any) *sql.Row
}
