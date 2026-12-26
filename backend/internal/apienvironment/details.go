// Package apienvironment serves a single project environment and its resources.
package apienvironment

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"app/internal/access"
	"app/internal/apidatabases"
	"app/internal/apiservices"
	"app/internal/apiview"
	"app/internal/projects"
)

type details struct {
	projects.Environment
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
func find(environments []projects.Environment, key string) *projects.Environment {
	var byName *projects.Environment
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

func Serve(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal) {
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
	project, err := projects.Detail(r.Context(), db, p, uuid)
	if errors.Is(err, sql.ErrNoRows) {
		fail(404, "Project not found.")
		return
	}
	if err != nil {
		fail(500, "Server Error")
		return
	}
	env := find(project.Environments, key)
	if env == nil {
		fail(404, "Environment not found.")
		return
	}
	result, err := load(r.Context(), db, p, *env)
	if err != nil {
		fail(500, "Server Error")
		return
	}
	json.NewEncoder(w).Encode(result)
}

func load(ctx context.Context, db *sql.DB, p access.Principal, env projects.Environment) (*details, error) {
	apps, err := apiview.ApplicationList(ctx, db, p, env.UUID)
	if err != nil {
		return nil, err
	}
	services, err := apiservices.Environment(ctx, db, p, env.UUID)
	if err != nil {
		return nil, err
	}
	databases, err := apidatabases.Environment(ctx, db, p, env.ID)
	if err != nil {
		return nil, err
	}
	out := &details{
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
