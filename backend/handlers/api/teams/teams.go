// Package teams serves the API routes of teams, their members and notification settings, and of the email
// settings of the instance.
package teams

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"app/handlers/api/tags"
	"app/internal/access"
	"app/internal/api"
)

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

// Tags lists the tags of the team of the token.
func Tags(c *api.Context) {
	result, err := tags.List(c.R.Context(), c.DB, c.P.TeamID)
	reply(c, result, err)
}

func Index(c *api.Context) {
	current, err := TokenTeam(c.R.Context(), c.DB, c.P)
	// PHP limits even the list endpoint to the team of the token.
	result := []team{current}
	if errors.Is(err, sql.ErrNoRows) {
		result, err = []team{}, nil
	}
	reply(c, result, err)
}

func Current(c *api.Context) {
	current, err := TokenTeam(c.R.Context(), c.DB, c.P)
	reply(c, current, err)
}

func reply(c *api.Context, result any, err error) {
	w := c.W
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
