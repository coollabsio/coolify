// Package metadata serves team-wide read routes after the API scope check.
package metadata

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"app/internal/access"
)

type tag struct {
	UUID      string  `json:"uuid"`
	Name      string  `json:"name"`
	CreatedAt *string `json:"created_at"`
	UpdatedAt *string `json:"updated_at"`
}

type team struct {
	ID                  int64   `json:"id"`
	Name                string  `json:"name"`
	Description         *string `json:"description"`
	Personal            bool    `json:"personal_team"`
	ShowBoarding        bool    `json:"show_boarding"`
	MCPEnabled          bool    `json:"is_mcp_server_enabled"`
	TerminalAPIEnabled  bool    `json:"is_terminal_api_enabled"`
	BuildServerFallback bool    `json:"is_build_server_fallback_enabled"`
	TwoFactorRequired   bool    `json:"is_two_factor_required"`
	ScanImages          bool    `json:"scan_images_on_new_servers"`
	AvatarPath          *string `json:"avatar_path"`
	AvatarStorageType   *string `json:"avatar_storage_type"`
	AvatarS3StorageID   *int64  `json:"avatar_s3_storage_id"`
	CreatedAt           *string `json:"created_at"`
	UpdatedAt           *string `json:"updated_at"`
}

func Serve(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal) {
	var result any
	var err error
	switch r.URL.Path {
	case "/api/v1/tags":
		result, err = tags(r.Context(), db, p.TeamID)
	case "/api/v1/teams", "/api/v1/team", "/api/v1/teams/current":
		var current team
		current, err = TokenTeam(r.Context(), db, p)
		result = current
		if r.URL.Path == "/api/v1/teams" {
			// PHP limits even the list endpoint to the team of the token.
			result = []team{current}
			if errors.Is(err, sql.ErrNoRows) {
				result, err = []team{}, nil
			}
		}
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	switch {
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusNotFound)
		result = map[string]string{"message": "Team not found."}
	case err != nil:
		w.WriteHeader(http.StatusInternalServerError)
		result = map[string]string{"message": "Server Error"}
	}
	json.NewEncoder(w).Encode(result)
}

func tags(ctx context.Context, db *sql.DB, teamID int64) ([]tag, error) {
	rows, err := db.QueryContext(ctx, `SELECT uuid, name,
        to_char(created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'), to_char(updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')
        FROM tags WHERE team_id=$1 ORDER BY name,id`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []tag{}
	for rows.Next() {
		var t tag
		if err := rows.Scan(&t.UUID, &t.Name, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, t)
	}
	return result, rows.Err()
}

// TokenTeam rechecks membership and returns the public fields of the token team.
func TokenTeam(ctx context.Context, db interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, p access.Principal) (team, error) {
	var t team
	err := db.QueryRowContext(ctx, `SELECT t.id,t.name,t.description,t.personal_team,t.show_boarding,
        t.is_mcp_server_enabled,t.is_terminal_api_enabled,t.is_build_server_fallback_enabled,
        t.is_two_factor_required,t.scan_images_on_new_servers,t.avatar_path,t.avatar_storage_type,t.avatar_s3_storage_id,
        to_char(t.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'), to_char(t.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')
        FROM teams t JOIN team_user m ON m.team_id=t.id WHERE t.id=$1 AND m.user_id=$2`, p.TeamID, p.UserID).Scan(
		&t.ID, &t.Name, &t.Description, &t.Personal, &t.ShowBoarding, &t.MCPEnabled, &t.TerminalAPIEnabled,
		&t.BuildServerFallback, &t.TwoFactorRequired, &t.ScanImages, &t.AvatarPath, &t.AvatarStorageType,
		&t.AvatarS3StorageID, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}
