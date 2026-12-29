package teams

import (
	"database/sql"
	"encoding/json"
	"strconv"

	"app/internal/access"
	"app/internal/api"
	"app/internal/apipage"
)

func teamIDMatches(id string, p access.Principal) bool {
	team, err := strconv.ParseInt(id, 10, 64)
	return err == nil && team == p.TeamID
}

// Show returns the team of the token. The id of another team is unknown.
func Show(c *api.Context) {
	if !teamIDMatches(c.R.PathValue("id"), c.P) {
		apipage.Reply(c.W, nil, sql.ErrNoRows, "Team not found.")
		return
	}
	team, err := TokenTeam(c.R.Context(), c.DB, c.P)
	apipage.Reply(c.W, team, err, "Team not found.")
}

func Members(c *api.Context) {
	if !teamIDMatches(c.R.PathValue("id"), c.P) {
		apipage.Reply(c.W, nil, sql.ErrNoRows, "Team not found.")
		return
	}
	CurrentMembers(c)
}

// CurrentMembers lists the members of the team of the token.
func CurrentMembers(c *api.Context) {
	// Recheck the caller's role and membership in the same statement as the
	// list. A role on a different team cannot grant access to security fields.
	var members json.RawMessage
	err := c.DB.QueryRowContext(c.R.Context(), `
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
 GROUP BY actor.team_id`, c.P.TeamID, c.P.UserID).Scan(&members)
	apipage.Reply(c.W, members, err, "Team not found.")
}
