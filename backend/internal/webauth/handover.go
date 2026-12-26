package webauth

import (
	"strconv"
	"time"

	"app/internal/apiwrite"
)

// RemovedAccess is what HandOverAccountToEmailOwner does after its transaction.
type RemovedAccess struct {
	audits []*apiwrite.Map
	forget []string
}

// handOver removes every way into an account that an earlier holder could have set up: passkeys, two-factor
// authentication, remember-me cookies, API tokens, and the invitations and other members of the personal team.
func handOver(c *Context, u *apiwrite.Unit, user int64, reason string) (*RemovedAccess, error) {
	return RemoveAccess(u, user, reason, c.App.timestamp())
}

// HandOver does the same outside a request, and ends the sessions of the user.
func HandOver(u *apiwrite.Unit, user int64, reason string) error {
	out, err := RemoveAccess(u, user, reason, u.Now().UTC().Format(time.DateTime))
	if err != nil {
		return err
	}
	for _, context := range out.audits {
		if err := u.Audit("system.api_token.revoked", context); err != nil {
			return err
		}
	}
	for _, key := range out.forget {
		u.ForgetCache(key)
	}
	_, err = u.Tx.ExecContext(u.Ctx, `DELETE FROM sessions WHERE user_id=$1`, user)
	return err
}

func RemoveAccess(u *apiwrite.Unit, user int64, reason, now string) (*RemovedAccess, error) {
	out := &RemovedAccess{}
	if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM passkeys WHERE user_id=$1`, user); err != nil {
		return nil, err
	}
	if _, err := u.Tx.ExecContext(u.Ctx, `UPDATE users SET remember_token=$2,two_factor_secret=NULL,two_factor_recovery_codes=NULL,two_factor_confirmed_at=NULL,updated_at=$3 WHERE id=$1`,
		user, newRememberToken(), now); err != nil {
		return nil, err
	}
	if err := out.revoke(u, reason, `tokenable_id=$1`, user); err != nil {
		return nil, err
	}
	// The root team is a personal team too, but it belongs to the instance.
	teams, err := ids(u, `SELECT teams.id FROM teams JOIN team_user ON team_user.team_id=teams.id WHERE team_user.user_id=$1 AND teams.personal_team
 AND teams.id<>0 AND team_user.role='owner'`, user)
	if err != nil {
		return nil, err
	}
	for _, team := range teams {
		if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM team_invitations WHERE team_id=$1`, team); err != nil {
			return nil, err
		}
		members, err := ids(u, `SELECT user_id FROM team_user WHERE team_id=$1 AND user_id<>$2 ORDER BY user_id`, team, user)
		if err != nil {
			return nil, err
		}
		for _, member := range members {
			if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM team_user WHERE team_id=$1 AND user_id=$2`, team, member); err != nil {
				return nil, err
			}
			if err := out.revoke(u, reason, `tokenable_id=$1 AND team_id=$2`, member, strconv.FormatInt(team, 10)); err != nil {
				return nil, err
			}
			if _, err := u.Tx.ExecContext(u.Ctx, `UPDATE users SET current_team_id=NULL,updated_at=$3 WHERE id=$1 AND current_team_id=$2`, member, team, now); err != nil {
				return nil, err
			}
			id := strconv.FormatInt(member, 10)
			out.forget = append(out.forget, "team:"+id, "user:"+id+":team:"+strconv.FormatInt(team, 10))
		}
	}
	return out, nil
}

func ids(u *apiwrite.Unit, query string, args ...any) ([]int64, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// revoke is RevokeUserTeamTokens.
func (h *RemovedAccess) revoke(u *apiwrite.Unit, reason, where string, args ...any) error {
	rows, err := u.Tx.QueryContext(u.Ctx, `DELETE FROM personal_access_tokens WHERE tokenable_type='App\Models\User' AND `+where+` RETURNING name,team_id,tokenable_id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var team *string
		var owner int64
		if err := rows.Scan(&name, &team, &owner); err != nil {
			return err
		}
		var teamID any
		if team != nil {
			teamID = atoi(*team)
		}
		h.audits = append(h.audits, apiwrite.M("team_id", teamID, "api_token_name", name, "token_owner_id", owner, "reason", reason))
	}
	return rows.Err()
}

func finishHandover(c *Context, h *RemovedAccess) error {
	if h == nil {
		return nil
	}
	for _, context := range h.audits {
		c.Audit("system.api_token.revoked", "info", context)
	}
	if len(h.forget) == 0 {
		return nil
	}
	return c.App.forget(c, h.forget...)
}
