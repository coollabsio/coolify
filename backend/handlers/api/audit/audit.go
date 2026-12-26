// Package audit lists the audit log of the API token's team.
package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"app/internal/api"
	"app/internal/cryptreader"
	"go.laravel.com/crypt"
)

type event struct {
	ID           int64   `json:"id"`
	TeamID       int64   `json:"team_id"`
	Event        string  `json:"event"`
	Source       string  `json:"source"`
	Action       string  `json:"action"`
	Level        string  `json:"level"`
	ActorType    string  `json:"actor_type"`
	ActorID      *int64  `json:"actor_id"`
	ActorName    *string `json:"actor_name"`
	ResourceType *string `json:"resource_type"`
	ResourceUUID *string `json:"resource_uuid"`
	ResourceName *string `json:"resource_name"`
	Description  string  `json:"description"`
	CreatedAt    string  `json:"created_at"`
	*details
}

// A privileged response includes null values. Other responses omit all seven keys.
type details struct {
	ActorEmail     *string         `json:"actor_email"`
	ActorTokenID   *int64          `json:"actor_token_id"`
	ActorTokenName *string         `json:"actor_token_name"`
	Metadata       json.RawMessage `json:"metadata"`
	Changes        json.RawMessage `json:"changes"`
	IPAddress      *string         `json:"ip_address"`
	UserAgent      *string         `json:"user_agent"`
}

// Index lists the events that match the filters of the request.
func Index(c *api.Context) {
	w := c.W
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	out := json.NewEncoder(w)
	// The API middleware already rejects limited token scopes. Team members
	// with read access to every project still cannot view audit events.
	if !c.P.Admin {
		w.WriteHeader(http.StatusForbidden)
		out.Encode(map[string]string{"message": "Only team admins and owners can view audit logs."})
		return
	}
	query, errs := parseQuery(c.R.URL.RawQuery)
	if len(errs) != 0 {
		w.WriteHeader(http.StatusUnprocessableEntity)
		out.Encode(map[string]any{"message": "Validation failed.", "errors": errs})
		return
	}
	rows, total, err := query.list(c.R.Context(), c.DB, c.P.TeamID, c.P.Sensitive)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		out.Encode(map[string]string{"message": "Server Error"})
		return
	}
	w.Header().Set("X-Total-Count", strconv.FormatInt(total, 10))
	out.Encode(rows)
}

func (q filters) list(ctx context.Context, db *sql.DB, teamID int64, sensitive bool) ([]event, int64, error) {
	columns := `id,team_id,event,source,action,level,actor_type,actor_id,actor_name,
		resource_type,resource_uuid,resource_name,description,to_char(created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`
	if sensitive {
		columns += ",actor_email,actor_token_id,actor_token_name,metadata,changes,ip_address,user_agent"
	}
	// Neither the query nor the count may inspect private fields for an
	// ordinary read token. PHP uses case-sensitive SQL LIKE here.
	where := ` FROM audit_events WHERE team_id=$1
		AND ($2::text='all' OR action=$2) AND ($3::text='all' OR source=$3)`
	args := []any{teamID, q.action, q.source}
	if q.search != "" {
		where += " AND (event LIKE $4 OR description LIKE $4 OR resource_name LIKE $4 OR actor_name LIKE $4"
		if sensitive {
			where += " OR actor_email LIKE $4"
		}
		where += ")"
		args = append(args, "%"+q.search+"%")
	}
	var total int64
	if err := db.QueryRowContext(ctx, "SELECT count(*)"+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	result := []event{}
	if q.offset >= total {
		return result, total, nil
	}
	order := fmt.Sprintf(" ORDER BY created_at DESC,id DESC LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2)
	args = append(args, q.limit, q.offset)
	rows, err := db.QueryContext(ctx, "SELECT "+columns+where+order, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var reader *crypt.Encrypter
	for rows.Next() {
		var e event
		dest := []any{&e.ID, &e.TeamID, &e.Event, &e.Source, &e.Action, &e.Level, &e.ActorType, &e.ActorID, &e.ActorName,
			&e.ResourceType, &e.ResourceUUID, &e.ResourceName, &e.Description, &e.CreatedAt}
		var payload *string
		var metadata []byte
		if sensitive {
			e.details = &details{}
			dest = append(dest, &e.ActorEmail, &e.ActorTokenID, &e.ActorTokenName, &metadata, &payload, &e.IPAddress, &e.UserAgent)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, 0, err
		}
		if sensitive {
			e.Metadata = metadata
		}
		if payload != nil {
			if reader == nil {
				reader, err = cryptreader.New()
				if err != nil {
					return nil, 0, err
				}
			}
			e.Changes, err = reader.Decrypt[json.RawMessage](*payload)
			if err != nil {
				return nil, 0, err
			}
		}
		result = append(result, e)
	}
	return result, total, rows.Err()
}
