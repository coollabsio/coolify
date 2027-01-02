// Package accounts changes the membership of users in teams and deletes accounts, for the pages and the jobs.
package accounts

import (
	"errors"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/servers"
	"app/internal/sqltext"
	// The model events of a deleted team.
	_ "app/internal/teamrecords"
	"app/models"
)

// ErrLastRootMember is the exception for the only user of the root team.
var ErrLastRootMember = errors.New("User is alone in the root team, cannot delete")

// InvitationLifetime is constants.invitation.link.expiration_days.
const InvitationLifetime = 3 * 24 * time.Hour

func init() {
	apiwrite.RegisterHook("user", "deleting", func(u *apiwrite.Unit, user *apiwrite.Record) error {
		return u.InTransaction(func() error { return leaveTeams(u, user) })
	})
	apiwrite.RegisterHook("user", "deleted", anonymize)
}

// RevokeTokens is App\Actions\User\RevokeUserTeamTokens. where starts at $2.
func RevokeTokens(u *apiwrite.Unit, reason string, where sqltext.SQL, args ...any) error {
	tokens, err := models.List[models.PersonalAccessToken](u.Ctx, "id", "tokenable_type=$1 AND "+where, append([]any{apiwrite.ModelOf("user").Class}, args...)...)
	if err != nil {
		return err
	}
	for _, token := range tokens {
		if err := models.Delete(u.Ctx, token); err != nil {
			return err
		}
	}
	for _, token := range tokens {
		if err := u.Audit("system.api_token.revoked", apiwrite.M("team_id", apiwrite.Int(token.TeamID), "api_token_name", token.Name,
			"token_owner_id", token.TokenableID, "reason", reason)); err != nil {
			return err
		}
	}
	return nil
}

// ForgetTeam is User::clearStoredTeamIfMatches().
func ForgetTeam(u *apiwrite.Unit, user, team int64) error {
	_, err := u.Tx.ExecContext(u.Ctx, `UPDATE users SET current_team_id=NULL,updated_at=$3 WHERE id=$1 AND current_team_id=$2`, user, team, stamp(u))
	return err
}

// ForgetTeamOfMembers is ForgetTeam for every member of a team that is deleted next.
func ForgetTeamOfMembers(u *apiwrite.Unit, team int64) error {
	_, err := u.Tx.ExecContext(u.Ctx, `UPDATE users SET current_team_id=NULL,updated_at=$2
 WHERE current_team_id=$1 AND id IN (SELECT user_id FROM team_user WHERE team_id=$1)`, team, stamp(u))
	return err
}

func stamp(u *apiwrite.Unit) string { return u.Now().UTC().Format(time.DateTime) }

type member struct {
	id   int64
	role string
}

func members(u *apiwrite.Unit, team int64) ([]member, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT users.id,team_user.role FROM users INNER JOIN team_user ON users.id=team_user.user_id WHERE team_user.team_id=$1`, team)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []member
	for rows.Next() {
		var m member
		if err := rows.Scan(&m.id, &m.role); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// leaveTeams is the deleting event of User. A team without another user is deleted. Another owner or admin, or else the
// first member, takes over a team.
func leaveTeams(u *apiwrite.Unit, user *apiwrite.Record) error {
	id := user.ID()
	if err := RevokeTokens(u, "user_deleted", "tokenable_id=$2", id); err != nil {
		return err
	}
	teams, err := models.List[models.Team](u.Ctx, "id", "id IN (SELECT team_id FROM team_user WHERE user_id=$1)", id)
	if err != nil {
		return err
	}
	for _, team := range teams {
		list, err := members(u, team.ID)
		if err != nil {
			return err
		}
		self := slices.IndexFunc(list, func(m member) bool { return m.id == id })
		alone := len(list) == 1
		if alone && team.ID == 0 {
			return ErrLastRootMember
		}
		if alone {
			if err := deleteRecords(u, team.ID); err != nil {
				return err
			}
		}
		if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM team_user WHERE team_id=$1 AND user_id=$2`, team.ID, id); err != nil {
			return err
		}
		if alone {
			if err := models.Delete(u.Ctx, team); err != nil {
				return err
			}
			if _, err := models.DeleteWhere[models.TeamInvitation](u.Ctx, "email=$1", user.Raw("email")); err != nil {
				return err
			}
			continue
		}
		role := list[self].role
		others := slices.Delete(list, self, self+1)
		if role != "owner" || slices.ContainsFunc(others, func(m member) bool { return m.role == "owner" || m.role == "admin" }) {
			continue
		}
		if _, err := u.Tx.ExecContext(u.Ctx, `UPDATE team_user SET role='owner' WHERE team_id=$1 AND user_id=$2`, team.ID, others[0].id); err != nil {
			return err
		}
	}
	return nil
}

// deleteRecords deletes the servers with their resources, and the projects, of a team that is deleted next. Nothing runs on
// the servers.
func deleteRecords(u *apiwrite.Unit, team int64) error {
	list, err := models.ListOwned[models.Server](u.Ctx, team, "id", "true")
	if err != nil {
		return err
	}
	for _, server := range list {
		resources, err := servers.Resources(u, server.ID, u.Principal())
		if err != nil {
			return err
		}
		for _, r := range resources {
			// An application can be on the server two times.
			rec, err := u.Load(r.Kind, "id=$1", r.ID)
			if err != nil {
				return err
			}
			if rec == nil {
				continue
			}
			if err := u.ForceDelete(rec); err != nil {
				return err
			}
		}
		if err := models.ForceDelete(u.Ctx, server); err != nil {
			return err
		}
	}
	projects, err := models.ListOwned[models.Project](u.Ctx, team, "id", "true")
	if err != nil {
		return err
	}
	for _, project := range projects {
		if err := models.Delete(u.Ctx, project); err != nil {
			return err
		}
	}
	return nil
}

const gone = "[deleted user]"

// anonymize is AuditEvent::anonymizeUser().
func anonymize(u *apiwrite.Unit, user *apiwrite.Record) error {
	id := user.ID()
	if _, err := u.Tx.ExecContext(u.Ctx, `UPDATE audit_events SET actor_name=$2,actor_email=NULL,ip_address=NULL,user_agent=NULL WHERE actor_type='user' AND actor_id=$1`, id, gone); err != nil {
		return err
	}
	var personal []string
	for _, field := range []string{"email", "name"} {
		if text := strings.ToLower(user.Text(field)); text != "" && text != "0" {
			personal = append(personal, text)
		}
	}
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT id,resource_name,description,metadata::text FROM audit_events WHERE actor_type='user' AND actor_id=$1
 OR (metadata::jsonb->'member_id' @> to_jsonb($1::bigint) OR metadata::jsonb->'target_user_id' @> to_jsonb($1::bigint) OR metadata::jsonb->'deleted_user_id' @> to_jsonb($1::bigint)) ORDER BY id`, id)
	if err != nil {
		return err
	}
	type event struct {
		id                          int64
		name, description, metadata *string
	}
	var events []event
	for rows.Next() {
		var e event
		if err := rows.Scan(&e.id, &e.name, &e.description, &e.metadata); err != nil {
			rows.Close()
			return err
		}
		events = append(events, e)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, e := range events {
		changed := false
		if e.name != nil && slices.Contains(personal, strings.ToLower(*e.name)) {
			if e.description != nil {
				text := gone + (*e.description)[min(len(*e.name), len(*e.description)):]
				e.description = &text
			}
			text := gone
			e.name, changed = &text, true
		}
		if e.metadata != nil {
			value, err := apiwrite.Decode([]byte(*e.metadata))
			if err != nil {
				return err
			}
			if value, replaced := withoutPersonal(value, personal); replaced {
				raw, err := apiwrite.Encode(value)
				if err != nil {
					return err
				}
				text := string(raw)
				e.metadata, changed = &text, true
			}
		}
		if !changed {
			continue
		}
		if _, err := u.Tx.ExecContext(u.Ctx, `UPDATE audit_events SET resource_name=$2,description=$3,metadata=$4::json WHERE id=$1`, e.id, e.name, e.description, e.metadata); err != nil {
			return err
		}
	}
	return nil
}

func withoutPersonal(value any, personal []string) (any, bool) {
	changed := false
	switch v := value.(type) {
	case string:
		if slices.Contains(personal, strings.ToLower(v)) {
			return gone, true
		}
	case []any:
		for i := range v {
			next, replaced := withoutPersonal(v[i], personal)
			v[i], changed = next, changed || replaced
		}
	case *apiwrite.Map:
		for _, key := range v.Keys() {
			next, replaced := withoutPersonal(v.Get(key), personal)
			v.Set(key, next)
			changed = changed || replaced
		}
	}
	return value, changed
}

// neverUsed is User::needsInitialInvitationLogin() for the user in the row users.
const neverUsed = `users.email_verified_at IS NULL AND users.force_password_reset AND NOT EXISTS(SELECT 1 FROM team_user m JOIN teams t ON t.id=m.team_id
 WHERE m.user_id=users.id AND (NOT t.personal_team OR EXISTS(SELECT 1 FROM team_user o WHERE o.team_id=t.id AND o.user_id<>users.id)))`

// NeedsInvitationLogin is User::canReceiveInvitationLoginFrom(): nobody uses the account, and no other team has a valid
// invitation for it.
func NeedsInvitationLogin(u *apiwrite.Unit, user, team int64) (bool, error) {
	return models.Exists[models.User](u.Ctx, `id=$1 AND `+neverUsed+` AND NOT EXISTS(SELECT 1 FROM team_invitations i WHERE i.email=users.email AND i.team_id<>$2 AND i.created_at>=$3::timestamp)`, user, team, u.Now().UTC().Add(-InvitationLifetime).Format(time.DateTime))
}

// DeleteUnused deletes the account of an email address that only an invitation made and that nobody used, when no other
// invitation needs it.
func DeleteUnused(u *apiwrite.Unit, email string) error {
	user, err := models.Load[models.User](u.Ctx, "email=$1 AND "+neverUsed+" AND NOT EXISTS(SELECT 1 FROM team_invitations i WHERE i.email=users.email)", email)
	if err != nil || user == nil {
		return err
	}
	return models.Delete(u.Ctx, user)
}
