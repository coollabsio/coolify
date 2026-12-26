// Package projects serves the API routes of projects and environments.
package projects

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"app/internal/access"
	"app/internal/scopes"
)

type summary struct {
	ID          int64   `json:"id"`
	UUID        string  `json:"uuid"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

type project struct {
	summary
	TeamID          int64            `json:"team_id"`
	CreatedAt       *string          `json:"created_at"`
	UpdatedAt       *string          `json:"updated_at"`
	IconPath        *string          `json:"icon_path"`
	IconStorageType *string          `json:"icon_storage_type"`
	IconS3StorageID *int64           `json:"icon_s3_storage_id"`
	CanvasPosition  *json.RawMessage `json:"canvas_position"`
	Environments    []Environment    `json:"environments"`
}

type Environment struct {
	summary
	ProjectID       int64            `json:"project_id"`
	CreatedAt       *string          `json:"created_at"`
	UpdatedAt       *string          `json:"updated_at"`
	CanvasPositions *json.RawMessage `json:"canvas_positions"`
}

// Grants in a layer add up. The token and the member must each allow
// the parent and, independently, every child returned in the response.
func visible(p access.Principal, projectUUID, environmentUUID string) bool {
	for _, layer := range p.Layers {
		if !slices.ContainsFunc(layer, func(loc scopes.Location) bool {
			return loc.Project == projectUUID && (environmentUUID == "" || loc.Environment == "" || loc.Environment == environmentUUID)
		}) {
			return false
		}
	}
	return true
}

func Serve(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal, uuid string) {
	var result any
	var err error
	if uuid == "" {
		result, err = list(r.Context(), db, p)
	} else {
		result, err = Detail(r.Context(), db, p, uuid)
	}
	writeResponse(w, result, err)
}

func writeResponse(w http.ResponseWriter, result any, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	switch {
	case errors.Is(err, errMissingUUID):
		w.WriteHeader(http.StatusUnprocessableEntity)
		result = map[string]string{"message": "Project UUID is required."}
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusNotFound)
		result = map[string]string{"message": "Project not found."}
	case err != nil:
		w.WriteHeader(http.StatusInternalServerError)
		result = map[string]string{"message": "Server Error"}
	}
	json.NewEncoder(w).Encode(result)
}

func list(ctx context.Context, db *sql.DB, p access.Principal) ([]summary, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, uuid, name, description FROM projects WHERE team_id=$1 ORDER BY id`, p.TeamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []summary{}
	for rows.Next() {
		var s summary
		if err := rows.Scan(&s.ID, &s.UUID, &s.Name, &s.Description); err != nil {
			return nil, err
		}
		if visible(p, s.UUID, "") {
			result = append(result, s)
		}
	}
	return result, rows.Err()
}

// Detail returns the project and the environments visible through all grants.
func Detail(ctx context.Context, db *sql.DB, p access.Principal, uuid string) (*project, error) {
	if !visible(p, uuid, "") {
		return nil, sql.ErrNoRows
	}
	var item project
	err := db.QueryRowContext(ctx, `SELECT id, uuid, name, description, team_id,
        to_char(created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'), to_char(updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
        icon_path, icon_storage_type, icon_s3_storage_id, canvas_position
        FROM projects WHERE team_id=$1 AND uuid=$2`, p.TeamID, uuid).Scan(
		&item.ID, &item.UUID, &item.Name, &item.Description, &item.TeamID, &item.CreatedAt, &item.UpdatedAt,
		&item.IconPath, &item.IconStorageType, &item.IconS3StorageID, &item.CanvasPosition)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT e.id,e.uuid,e.name,e.description,e.project_id,
        to_char(e.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'), to_char(e.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
        e.canvas_positions FROM environments e JOIN projects p ON p.id=e.project_id
        WHERE p.team_id=$1 AND e.project_id=$2 ORDER BY e.id`, p.TeamID, item.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	item.Environments = []Environment{}
	for rows.Next() {
		var env Environment
		if err := rows.Scan(&env.ID, &env.UUID, &env.Name, &env.Description, &env.ProjectID, &env.CreatedAt, &env.UpdatedAt, &env.CanvasPositions); err != nil {
			return nil, err
		}
		if visible(p, item.UUID, env.UUID) {
			item.Environments = append(item.Environments, env)
		}
	}
	return &item, rows.Err()
}
