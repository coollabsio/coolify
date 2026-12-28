package accounts

import (
	"errors"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/models"
)

// Refusal has the reasons why an account cannot be deleted.
type Refusal string

func (r Refusal) Error() string { return string(r) }

type membership struct {
	team  int64
	name  string
	role  string
	alone bool
	// owners and admins count the other members with these roles.
	owners, admins int64
	records        int64
	paying         bool
}

func memberships(u *apiwrite.Unit, user int64) ([]membership, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT t.id,t.name,COALESCE(m.role,''),
 NOT EXISTS(SELECT 1 FROM team_user o JOIN users ON users.id=o.user_id WHERE o.team_id=t.id AND o.user_id<>$1),
 (SELECT COUNT(*) FROM team_user o JOIN users ON users.id=o.user_id WHERE o.team_id=t.id AND o.user_id<>$1 AND o.role='owner'),
 (SELECT COUNT(*) FROM team_user o JOIN users ON users.id=o.user_id WHERE o.team_id=t.id AND o.user_id<>$1 AND o.role='admin'),
 (SELECT COUNT(*) FROM projects WHERE team_id=t.id)+(SELECT COUNT(*) FROM servers WHERE team_id=t.id AND deleted_at IS NULL)
 +(SELECT COUNT(*) FROM github_apps WHERE team_id=t.id AND NOT is_system_wide)+(SELECT COUNT(*) FROM gitlab_apps WHERE team_id=t.id AND NOT is_system_wide)
 +(SELECT COUNT(*) FROM gitea_apps WHERE team_id=t.id AND NOT is_system_wide),
 EXISTS(SELECT 1 FROM subscriptions WHERE team_id=t.id AND (stripe_invoice_paid OR stripe_past_due))
 FROM teams t JOIN team_user m ON m.team_id=t.id WHERE m.user_id=$1`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []membership
	for rows.Next() {
		var m membership
		if err := rows.Scan(&m.team, &m.name, &m.role, &m.alone, &m.owners, &m.admins, &m.records, &m.paying); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// removesData tells whether the deletion of the account also removes the data of the team. On Coolify Cloud, the user of a team
// without a plan cannot open its pages to delete the data first. cancelled is the team whose subscription ends together with the
// account, or 0. It does not count as paying.
func (m membership) removesData(cloud bool, cancelled int64) bool {
	return cloud && m.team != 0 && m.role == "owner" && m.alone && (!m.paying || m.team == cancelled) && m.records > 0
}

// Actions is DeleteUserAccount::confirmationActions(): what the user confirms, after the subscriptions that end.
func Actions(u *apiwrite.Unit, user, cancelled int64) ([]string, error) {
	list, err := memberships(u, user)
	var out []string
	for _, m := range list {
		if m.removesData(u.Cloud, cancelled) {
			out = append(out, `The servers, projects, and Git sources of the team "`+m.name+`" will be removed from Coolify. Nothing is stopped on the servers.`)
		}
	}
	return append(out, "Your account will be permanently deleted from Coolify."), err
}

// Blockers is DeleteUserAccount::blockers(): why the user cannot delete the own account.
func Blockers(u *apiwrite.Unit, user, cancelled int64) ([]string, error) {
	if user == 0 {
		return []string{"The root user cannot be deleted."}, nil
	}
	list, err := memberships(u, user)
	return blockers(list, u.Cloud, cancelled), err
}

func blockers(list []membership, cloud bool, cancelled int64) []string {
	out := []string{}
	for _, m := range list {
		switch {
		case m.team == 0:
			if m.alone {
				out = append(out, "You are the only member of the root team.")
			}
		case m.role != "owner":
		case m.alone && m.records > 0 && !m.removesData(cloud, cancelled):
			out = append(out, `Delete all projects, servers, and Git sources of the team "`+m.name+`".`)
		case !m.alone && m.owners+m.admins == 0:
			out = append(out, `Make another member of the team "`+m.name+`" an admin or owner.`)
		}
	}
	return out
}

func deleteTeam(u *apiwrite.Unit, id int64) error {
	team, err := models.Load[models.Team](u.Ctx, "id=$1", id)
	if err != nil || team == nil {
		return err
	}
	return models.Delete(u.Ctx, team)
}

// The steps of DeleteUserAccount and DeleteUserTeams for each team, in their order.

func deleteAlone(u *apiwrite.Unit, m membership, _ int64) (bool, error) {
	if !m.alone || m.role != "owner" {
		return false, nil
	}
	return false, u.InTransaction(func() error {
		_, err := DeleteTeam(u, m.team, true)
		return err
	})
}

func deleteTeamOfOthers(u *apiwrite.Unit, m membership, _ int64) (bool, error) {
	if !m.alone || m.role == "owner" {
		return false, nil
	}
	return false, deleteTeam(u, m.team)
}

func (m membership) onlyOwner() bool { return !m.alone && m.role == "owner" && m.owners == 0 }

func transfer(u *apiwrite.Unit, m membership, user int64) (bool, error) {
	if !m.onlyOwner() {
		return false, nil
	}
	_, err := u.Tx.ExecContext(u.Ctx, `UPDATE team_user SET role='owner' WHERE id=(SELECT o.id FROM team_user o JOIN users ON users.id=o.user_id WHERE o.team_id=$1 AND o.user_id<>$2 AND o.role='admin' LIMIT 1)`, m.team, user)
	return true, err
}

// paysAlone tells that the team has a running subscription, which can be the one of the user.
func paysAlone(u *apiwrite.Unit, team int64) (bool, error) {
	return models.Exists[models.Subscription](u.Ctx, `team_id=$1 AND stripe_customer_id<>'' AND stripe_subscription_id<>'' AND stripe_invoice_paid`, team)
}

func leave(u *apiwrite.Unit, m membership, _ int64) (bool, error) {
	if m.alone || m.onlyOwner() {
		return false, nil
	}
	if m.role != "owner" {
		return true, nil
	}
	paid, err := paysAlone(u, m.team)
	if err == nil && paid {
		err = Refusal("Edge cases detected during execution. This should not happen.")
	}
	return true, err
}

// teamStep tells whether the user still has to leave the team.
type teamStep func(u *apiwrite.Unit, m membership, user int64) (bool, error)

func leaveAfter(u *apiwrite.Unit, teams []membership, step teamStep, user int64) error {
	for _, m := range teams {
		if m.team == 0 {
			continue
		}
		left, err := step(u, m, user)
		if err != nil {
			return err
		}
		if !left {
			continue
		}
		if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM team_user WHERE team_id=$1 AND user_id=$2`, m.team, user); err != nil {
			return err
		}
		if err := RevokeTokens(u, "user_deleted", "tokenable_id=$2 AND team_id=$3", user, apiwrite.String(m.team)); err != nil {
			return err
		}
	}
	return nil
}

// DeleteOwn deletes the user of the session (DeleteUserAccount) and writes the audit event of the page. PHP writes all events
// after the transaction, with the user as it was. teamPurged tells that the session no longer has its team. PHP keeps a team
// that it only deleted, because the team of the session is in the cache.
func DeleteOwn(u *apiwrite.Unit, id, sessionTeam, cancelled int64) (teamPurged bool, err error) {
	var name, email string
	var last int64
	if err := u.Tx.QueryRowContext(u.Ctx, `SELECT name,email,(SELECT COALESCE(MAX(id),0) FROM audit_events) FROM users WHERE id=$1`, id).Scan(&name, &email, &last); err != nil {
		return false, err
	}
	teams, err := memberships(u, id)
	if err != nil {
		return false, err
	}
	teamPurged = slices.ContainsFunc(teams, func(m membership) bool { return m.team == sessionTeam && m.alone && m.role == "owner" })
	if err := u.InTransaction(func() error { return deleteOwn(u, id, cancelled) }); err != nil {
		return false, err
	}
	if err := u.Audit("ui.user.account_deleted", apiwrite.M("resource", "user")); err != nil {
		return false, err
	}
	if teamPurged {
		if _, err := u.Tx.ExecContext(u.Ctx, `UPDATE audit_events SET team_id=NULL WHERE id>$1 AND event='ui.user.account_deleted'`, last); err != nil {
			return false, err
		}
	}
	_, err = u.Tx.ExecContext(u.Ctx, `UPDATE audit_events SET actor_id=$1,actor_name=$2,actor_email=$3 WHERE id>$4 AND actor_type IN ('user','system') AND actor_id IS NULL`, id, name, email, last)
	return teamPurged, err
}

func deleteOwn(u *apiwrite.Unit, id, cancelled int64) error {
	user, err := models.Load[models.User](u.Ctx, "id=$1", id)
	if err != nil {
		return err
	}
	if user == nil {
		return errors.New("the user is gone")
	}
	if reasons, err := Blockers(u, id, cancelled); err != nil {
		return err
	} else if len(reasons) > 0 {
		return Refusal(strings.Join(reasons, " "))
	}
	teams, err := memberships(u, id)
	if err != nil {
		return err
	}
	for _, step := range []teamStep{deleteAlone, deleteTeamOfOthers, transfer, leave} {
		if err := leaveAfter(u, teams, step, id); err != nil {
			return err
		}
	}
	// The team_user table has no foreign keys.
	if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM team_user WHERE user_id=$1`, id); err != nil {
		return err
	}
	if err := models.Refresh(u.Ctx, user); err != nil {
		return err
	}
	return DeleteTeamless(u, user)
}
