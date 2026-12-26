// Package projects serves a single project environment and its resources.
package projects

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"app/internal/access"
	"app/internal/apiview"
)

type environmentDetails struct {
	Environment
	Applications []map[string]any `json:"applications"`
	PostgreSQLs  []map[string]any `json:"postgresqls"`
	Redis        []map[string]any `json:"redis"`
	MongoDBs     []map[string]any `json:"mongodbs"`
	MySQLs       []map[string]any `json:"mysqls"`
	MariaDBs     []map[string]any `json:"mariadbs"`
	Services     []map[string]any `json:"services"`
}

// Only match visible environments. A name can equal another environment's
// UUID, so a matching name must never take precedence over a matching UUID.
func findEnvironment(environments []Environment, key string) *Environment {
	var byName *Environment
	for i := range environments {
		env := &environments[i]
		if env.UUID == key {
			return env
		}
		if byName == nil && env.Name == key {
			byName = env
		}
	}
	return byName
}

func ShowEnvironment(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	fail := func(code int, msg string) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]string{"message": msg})
	}
	uuid, key := r.PathValue("uuid"), r.PathValue("environment_name_or_uuid")
	if uuid == "" || uuid == "0" {
		fail(422, "UUID is required.")
		return
	}
	if key == "" || key == "0" {
		fail(422, "Environment name or UUID is required.")
		return
	}
	project, err := Detail(r.Context(), db, p, uuid)
	if errors.Is(err, sql.ErrNoRows) {
		fail(404, "Project not found.")
		return
	}
	if err != nil {
		fail(500, "Server Error")
		return
	}
	env := findEnvironment(project.Environments, key)
	if env == nil {
		fail(404, "Environment not found.")
		return
	}
	result, err := loadEnvironment(r.Context(), db, p, *env)
	if err != nil {
		fail(500, "Server Error")
		return
	}
	json.NewEncoder(w).Encode(result)
}

func loadEnvironment(ctx context.Context, db *sql.DB, p access.Principal, env Environment) (*environmentDetails, error) {
	apps, err := apiview.ApplicationList(ctx, db, p, env.UUID)
	if err != nil {
		return nil, err
	}
	services, err := apiview.EnvironmentServices(ctx, db, p, env.UUID)
	if err != nil {
		return nil, err
	}
	databases, err := apiview.EnvironmentDatabases(ctx, db, p, env.ID)
	if err != nil {
		return nil, err
	}
	out := &environmentDetails{
		Environment: env, Applications: apps, Services: services,
		PostgreSQLs: []map[string]any{}, Redis: []map[string]any{}, MongoDBs: []map[string]any{},
		MySQLs: []map[string]any{}, MariaDBs: []map[string]any{},
	}
	// ProjectController exposes only these five engines. Runtime variables
	// are used to calculate connection URLs, never returned as a relation.
	for _, row := range databases {
		delete(row, "runtime_environment_variables")
		switch row["database_type"] {
		case "standalone-postgresql":
			out.PostgreSQLs = append(out.PostgreSQLs, row)
		case "standalone-redis":
			out.Redis = append(out.Redis, row)
		case "standalone-mongodb":
			out.MongoDBs = append(out.MongoDBs, row)
		case "standalone-mysql":
			out.MySQLs = append(out.MySQLs, row)
		case "standalone-mariadb":
			out.MariaDBs = append(out.MariaDBs, row)
		}
	}
	return out, nil
}
