// Package hooks has the live jobs that follow a webhook of a Git provider or Stripe.
package hooks

import (
	"context"
	"database/sql"

	"app/internal/apiwrite"
	"app/models"
)

func first(list []*apiwrite.Record, err error) (*apiwrite.Record, error) {
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

func settingsOf(u *apiwrite.Unit, application int64) (*models.ApplicationSetting, error) {
	return models.First[models.ApplicationSetting](u.Ctx, "id", "application_id=$1", application)
}

func truthy(text *string) bool { return text != nil && *text != "" && *text != "0" }

func anyText(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func number(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullText(value sql.NullString) any {
	if !value.Valid {
		return nil
	}
	return value.String
}

// member is data_get() for objects.
func member(value any, path ...string) any {
	for _, name := range path {
		m, _ := value.(*apiwrite.Map)
		value = m.Get(name)
	}
	return value
}

// page is the URL path of an application. It is empty without an environment.
func page(ctx context.Context, db querier, app *models.Application) (string, error) {
	var project, environment string
	err := db.QueryRowContext(ctx, "SELECT p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", app.EnvironmentID).Scan(&project, &environment)
	return "/project/" + project + "/environment/" + environment + "/application/" + app.UUID, err
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}
