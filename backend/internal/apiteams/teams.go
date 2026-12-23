// Package apiteams serves team membership and resource tag reads.
package apiteams

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"app/internal/access"
	"app/internal/metadata"
)

func reply(w http.ResponseWriter, value any, err error, missing string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache, private")
	switch {
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusNotFound)
		value = map[string]string{"message": missing}
	case err != nil:
		w.WriteHeader(http.StatusInternalServerError)
		value = map[string]string{"message": "Server Error"}
	}
	json.NewEncoder(w).Encode(value)
}

func teamIDMatches(id string, p access.Principal) bool {
	team, err := strconv.ParseInt(id, 10, 64)
	return err == nil && team == p.TeamID
}

func Team(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal) {
	if !teamIDMatches(r.PathValue("id"), p) {
		reply(w, nil, sql.ErrNoRows, "Team not found.")
		return
	}
	team, err := metadata.TokenTeam(r.Context(), db, p)
	reply(w, team, err, "Team not found.")
}

func Members(w http.ResponseWriter, r *http.Request, db *sql.DB, p access.Principal) {
	if id := r.PathValue("id"); id != "" && !teamIDMatches(id, p) {
		reply(w, nil, sql.ErrNoRows, "Team not found.")
		return
	}
	// Recheck the caller's role and membership in the same statement as the
	// list. A role on a different team cannot grant access to security fields.
	var members json.RawMessage
	err := db.QueryRowContext(r.Context(), `
 SELECT jsonb_agg(jsonb_build_object(
   'id',u.id,'name',u.name,'email',u.email,'marketing_emails',u.marketing_emails,
   'email_verified_at',to_char(u.email_verified_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
   'created_at',to_char(u.created_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
   'updated_at',to_char(u.updated_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))
   || CASE WHEN actor.role IN ('owner','admin') THEN jsonb_build_object(
      'two_factor_confirmed_at',u.two_factor_confirmed_at::text,'force_password_reset',u.force_password_reset)
      ELSE '{}'::jsonb END ORDER BY m.id)
 FROM team_user actor JOIN team_user m ON m.team_id=actor.team_id
 JOIN users u ON u.id=m.user_id
 WHERE actor.team_id=$1 AND actor.user_id=$2
 GROUP BY actor.team_id`, p.TeamID, p.UserID).Scan(&members)
	reply(w, members, err, "Team not found.")
}
