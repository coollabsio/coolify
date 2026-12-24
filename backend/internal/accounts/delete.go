package accounts

import (
	"errors"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/pictures"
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
}

func memberships(u *apiwrite.Unit, user int64) ([]membership, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT t.id,t.name,COALESCE(m.role,''),
 NOT EXISTS(SELECT 1 FROM team_user o JOIN users ON users.id=o.user_id WHERE o.team_id=t.id AND o.user_id<>$1),
 (SELECT COUNT(*) FROM team_user o JOIN users ON users.id=o.user_id WHERE o.team_id=t.id AND o.user_id<>$1 AND o.role='owner'),
 (SELECT COUNT(*) FROM team_user o JOIN users ON users.id=o.user_id WHERE o.team_id=t.id AND o.user_id<>$1 AND o.role='admin'),
 (SELECT COUNT(*) FROM projects WHERE team_id=t.id)+(SELECT COUNT(*) FROM servers WHERE team_id=t.id AND deleted_at IS NULL)
 +(SELECT COUNT(*) FROM github_apps WHERE team_id=t.id AND NOT is_system_wide)+(SELECT COUNT(*) FROM gitlab_apps WHERE team_id=t.id AND NOT is_system_wide)
 +(SELECT COUNT(*) FROM gitea_apps WHERE team_id=t.id AND NOT is_system_wide)
 FROM teams t JOIN team_user m ON m.team_id=t.id WHERE m.user_id=$1`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []membership
	for rows.Next() {
		var m membership
		if err := rows.Scan(&m.team, &m.name, &m.role, &m.alone, &m.owners, &m.admins, &m.records); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Blockers is DeleteUserAccount::blockers() of a self-hosted instance: why the user cannot delete the own account.
func Blockers(u *apiwrite.Unit, user int64) ([]string, error) {
	if user == 0 {
		return []string{"The root user cannot be deleted."}, nil
	}
	list, err := memberships(u, user)
	return blockers(list), err
}

func blockers(list []membership) []string {
	out := []string{}
	for _, m := range list {
		switch {
		case m.team == 0:
			if m.alone {
				out = append(out, "You are the only member of the root team.")
			}
		case m.role != "owner":
		case m.alone && m.records > 0:
			out = append(out, `Delete all projects, servers, and Git sources of the team "`+m.name+`".`)
		case !m.alone && m.owners+m.admins == 0:
			out = append(out, `Make another member of the team "`+m.name+`" an admin or owner.`)
		}
	}
	return out
}

// Rows of an empty team that PHP deletes with queries, before the events of the team.
var teamRows = []string{
	`DELETE FROM github_runner_executions WHERE github_app_id IN (SELECT id FROM github_apps WHERE team_id=$1 AND NOT is_system_wide)`,
	`DELETE FROM github_runner_configs WHERE github_app_id IN (SELECT id FROM github_apps WHERE team_id=$1 AND NOT is_system_wide)`,
	`DELETE FROM scheduled_database_backup_executions WHERE scheduled_database_backup_id IN (SELECT id FROM scheduled_database_backups WHERE team_id=$1)`,
	`DELETE FROM scheduled_database_backups WHERE team_id=$1`,
	`DELETE FROM scheduled_task_executions WHERE scheduled_task_id IN (SELECT id FROM scheduled_tasks WHERE team_id=$1)`,
	`DELETE FROM scheduled_tasks WHERE team_id=$1`,
	`DELETE FROM secret_manager_links WHERE integration_token_id IN (SELECT id FROM integration_tokens WHERE team_id=$1)`,
	`DELETE FROM managed_dns_records WHERE team_id=$1`,
	`DELETE FROM dns_provider_zones WHERE integration_token_id IN (SELECT id FROM integration_tokens WHERE team_id=$1)`,
	`DELETE FROM integration_tokens WHERE team_id=$1`,
	`DELETE FROM scheduled_volume_backup_executions WHERE scheduled_volume_backup_id IN (SELECT id FROM scheduled_volume_backups WHERE team_id=$1)`,
	`DELETE FROM scheduled_volume_backups WHERE team_id=$1`,
	`DELETE FROM cloud_provider_tokens WHERE team_id=$1`,
	`DELETE FROM cloud_init_scripts WHERE team_id=$1`,
	`DELETE FROM shared_environment_variables WHERE team_id=$1`,
	`DELETE FROM team_invitations WHERE team_id=$1`,
	`DELETE FROM subscriptions WHERE team_id=$1`,
	`DELETE FROM email_notification_settings WHERE team_id=$1`,
	`DELETE FROM discord_notification_settings WHERE team_id=$1`,
	`DELETE FROM slack_notification_settings WHERE team_id=$1`,
	`DELETE FROM telegram_notification_settings WHERE team_id=$1`,
	`DELETE FROM pushover_notification_settings WHERE team_id=$1`,
	`DELETE FROM gotify_notification_settings WHERE team_id=$1`,
	`DELETE FROM webhook_notification_settings WHERE team_id=$1`,
	`DELETE FROM ntfy_notification_settings WHERE team_id=$1`,
}

// Rows of the deleted servers of the team.
var serverRows = []string{
	`DELETE FROM github_runner_executions WHERE server_id IN (SELECT id FROM servers WHERE team_id=$1)`,
	`DELETE FROM github_runner_configs WHERE server_id IN (SELECT id FROM servers WHERE team_id=$1)`,
	`DELETE FROM application_deployment_queues WHERE server_id IN (SELECT id FROM servers WHERE team_id=$1)`,
	`DELETE FROM docker_cleanup_executions WHERE server_id IN (SELECT id FROM servers WHERE team_id=$1)`,
}

// deleteTeamData is App\Actions\Team\DeleteTeamData for a team without projects, git sources, and servers in use. Deleted
// servers can still have rows.
func deleteTeamData(u *apiwrite.Unit, team int64) error {
	for _, query := range serverRows {
		if _, err := u.Tx.ExecContext(u.Ctx, query, team); err != nil {
			return err
		}
	}
	archived, err := u.ListTrashed("server", "id", "team_id=$1", team)
	if err != nil {
		return err
	}
	for _, server := range archived {
		if err := u.ForceDelete(server); err != nil {
			return err
		}
	}
	for _, query := range teamRows {
		if _, err := u.Tx.ExecContext(u.Ctx, query, team); err != nil {
			return err
		}
	}
	if err := ForgetTeamOfMembers(u, team); err != nil {
		return err
	}
	for _, query := range []string{`DELETE FROM sessions WHERE user_id IN (SELECT user_id FROM team_user WHERE team_id=$1)`, `DELETE FROM team_user WHERE team_id=$1`} {
		if _, err := u.Tx.ExecContext(u.Ctx, query, team); err != nil {
			return err
		}
	}
	record, err := u.Load("team", "id=$1", team)
	if err != nil || record == nil {
		return err
	}
	// The query of PHP counts the members, and the audit event has every attribute.
	record.WithCount("members", 1)
	return u.Delete(record)
}

func deleteTeam(u *apiwrite.Unit, id int64) error {
	team, err := u.Load("team", "id=$1", id)
	if err != nil || team == nil {
		return err
	}
	return u.Delete(team)
}

// The steps of DeleteUserAccount and DeleteUserTeams for each team, in their order. They tell whether the user still has to
// leave the team.

func deleteAlone(u *apiwrite.Unit, m membership, _ int64) (bool, error) {
	if !m.alone || m.role != "owner" {
		return false, nil
	}
	return false, u.InTransaction(func() error { return deleteTeamData(u, m.team) })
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

func leave(u *apiwrite.Unit, m membership, _ int64) (bool, error) {
	if m.alone || m.onlyOwner() {
		return false, nil
	}
	if m.role != "owner" {
		return true, nil
	}
	paid, err := u.Exists(`subscriptions WHERE team_id=$1 AND stripe_customer_id<>'' AND stripe_subscription_id<>'' AND stripe_invoice_paid`, m.team)
	if err == nil && paid {
		err = Refusal("Edge cases detected during execution. This should not happen.")
	}
	return true, err
}

// DeleteOwn deletes the user of the session (DeleteUserAccount) and writes the audit event of the page. PHP writes all events
// after the transaction, with the user as it was. teamPurged tells that the session no longer has its team. PHP keeps a team
// that it only deleted, because the team of the session is in the cache.
func DeleteOwn(u *apiwrite.Unit, id, sessionTeam int64) (teamPurged bool, err error) {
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
	if err := u.InTransaction(func() error { return deleteOwn(u, id) }); err != nil {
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

func deleteOwn(u *apiwrite.Unit, id int64) error {
	user, err := u.Load("user", "id=$1", id)
	if err != nil {
		return err
	}
	if user == nil {
		return errors.New("the user is gone")
	}
	if reasons, err := Blockers(u, id); err != nil {
		return err
	} else if len(reasons) > 0 {
		return Refusal(strings.Join(reasons, " "))
	}
	teams, err := memberships(u, id)
	if err != nil {
		return err
	}
	for _, step := range []func(*apiwrite.Unit, membership, int64) (bool, error){deleteAlone, deleteTeamOfOthers, transfer, leave} {
		for _, m := range teams {
			if m.team == 0 {
				continue
			}
			left, err := step(u, m, id)
			if err != nil {
				return err
			}
			if !left {
				continue
			}
			if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM team_user WHERE team_id=$1 AND user_id=$2`, m.team, id); err != nil {
				return err
			}
			if err := RevokeTokens(u, "user_deleted", "tokenable_id=$2 AND team_id=$3", id, apiwrite.String(m.team)); err != nil {
				return err
			}
		}
	}
	// The team_user table has no foreign keys.
	if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM team_user WHERE user_id=$1`, id); err != nil {
		return err
	}
	if err := u.Refresh(user); err != nil {
		return err
	}
	// PHP deletes the account also when the picture stays.
	_ = pictures.Delete(u, user, "avatar", true)
	for _, query := range []string{`DELETE FROM oauth_identities WHERE user_id=$1`, `DELETE FROM user_changelog_reads WHERE user_id=$1`,
		`DELETE FROM password_reset_tokens WHERE email=(SELECT email FROM users WHERE id=$1)`} {
		if _, err := u.Tx.ExecContext(u.Ctx, query, id); err != nil {
			return err
		}
	}
	if err := u.Delete(user); err != nil {
		return err
	}
	_, err = u.Tx.ExecContext(u.Ctx, `DELETE FROM sessions WHERE user_id=$1`, id)
	return err
}
