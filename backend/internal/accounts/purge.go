package accounts

import (
	"errors"

	"app/internal/apiwrite"
	"app/internal/pictures"
	"app/internal/teamrecords"
	"app/models"
)

// Purged counts the records that Purge deleted.
type Purged struct{ Servers, Resources, Projects int }

// Rows of the team, its servers ($2), its resources with their parts ($3 has the classes, $4 the IDs), and its applications
// ($5) and services ($6). PHP deletes them with queries before the records with model events.
var purgedFirst = []string{
	`DELETE FROM github_runner_executions WHERE server_id=ANY($2) OR github_app_id IN (SELECT id FROM github_apps WHERE team_id=$1 AND NOT is_system_wide)`,
	`DELETE FROM github_runner_configs WHERE server_id=ANY($2) OR github_app_id IN (SELECT id FROM github_apps WHERE team_id=$1 AND NOT is_system_wide)`,
	`DELETE FROM scheduled_database_backup_executions WHERE scheduled_database_backup_id IN (SELECT id FROM scheduled_database_backups WHERE team_id=$1 OR ` + owned("database") + `)`,
	`DELETE FROM scheduled_database_backups WHERE team_id=$1 OR ` + owned("database"),
	`DELETE FROM scheduled_task_executions WHERE scheduled_task_id IN (SELECT id FROM scheduled_tasks WHERE team_id=$1 OR application_id=ANY($5) OR service_id=ANY($6))`,
	`DELETE FROM scheduled_tasks WHERE team_id=$1 OR application_id=ANY($5) OR service_id=ANY($6)`,
	`DELETE FROM application_previews WHERE application_id=ANY($5)`,
	`DELETE FROM application_deployment_queues WHERE application_id=ANY($5::bigint[]::text[]) OR server_id=ANY($2)`,
	`DELETE FROM managed_dns_record_references WHERE ` + owned("resource"),
	`DELETE FROM local_persistent_volumes WHERE ` + owned("resource"),
	`DELETE FROM local_file_volumes WHERE ` + owned("resource"),
}

// Rows that the deleted resources leave behind.
var purgedAfterResources = []string{
	`DELETE FROM service_applications WHERE service_id=ANY($6)`,
	`DELETE FROM service_databases WHERE service_id=ANY($6) OR application_id=ANY($5)`,
	`DELETE FROM environment_variables WHERE ` + owned("resourceable"),
	`DELETE FROM secret_manager_links WHERE ` + owned("resourceable"),
	`DELETE FROM ssl_certificates WHERE ` + owned("resource"),
	`DELETE FROM taggables WHERE ` + owned("taggable"),
	`DELETE FROM docker_cleanup_executions WHERE server_id=ANY($2)`,
}

// Rows of the team itself.
var purgedLast = []string{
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

func owned(morph string) string {
	return `(` + morph + `_type,` + morph + `_id) IN (SELECT * FROM unnest($3::text[],$4::bigint[]))`
}

// Purge is DeleteTeamData::purge(): it deletes every record of a team, also records that are in the trash. Nothing runs on
// the servers. The team keeps its members and gets new notification settings.
func Purge(u *apiwrite.Unit, team int64) (Purged, error) {
	count, err := purge(u, team)
	if err != nil {
		return count, err
	}
	record, err := u.Load("team", "id=$1", team)
	if err != nil || record == nil {
		return count, err
	}
	return count, u.DefaultNotificationSettings(record)
}

func purge(u *apiwrite.Unit, team int64) (count Purged, err error) {
	if team == 0 {
		return count, errors.New("The root team (id 0) is never deleted or purged.")
	}
	servers, err := u.ListTrashed("server", "id", "team_id=$1", team)
	if err != nil {
		return count, err
	}
	projects, err := models.ListOwnedRecords[models.Project](u, team, "id", "true")
	if err != nil {
		return count, err
	}
	var resources, owners []*apiwrite.Record
	for _, kind := range append([]string{"application", "service"}, apiwrite.Databases...) {
		list, err := u.ListTrashed(kind, "id", "environment_id IN (SELECT id FROM environments WHERE project_id IN (SELECT id FROM projects WHERE team_id=$1))", team)
		if err != nil {
			return count, err
		}
		resources = append(resources, list...)
	}
	applications, services := idsOf(resources, "application"), idsOf(resources, "service")
	owners = append(owners, resources...)
	for _, part := range []struct {
		kind, where string
		args        []any
	}{{"service_application", "service_id=ANY($1)", []any{services}}, {"service_database", "service_id=ANY($1) OR application_id=ANY($2)", []any{services, applications}},
		{"application_preview", "application_id=ANY($1)", []any{applications}}} {
		list, err := u.ListTrashed(part.kind, "id", part.where, part.args...)
		if err != nil {
			return count, err
		}
		owners = append(owners, list...)
	}
	// The services of a cluster stack are cluster applications too.
	workloads, err := models.ListOwnedRecords[models.NodeWorkload](u, team, "id", "true")
	if err != nil {
		return count, err
	}
	owners = append(owners, workloads...)
	classes, ids := make([]string, len(owners)), make([]int64, len(owners))
	for i, owner := range owners {
		classes[i], ids[i] = owner.Model.Class, owner.ID()
	}
	run := func(queries []string) error {
		for _, query := range queries {
			// A query can only have the parameters that it uses, and PostgreSQL needs a type for each of them.
			all := `WITH parameters AS (SELECT $1::bigint,$2::bigint[],$3::text[],$4::bigint[],$5::bigint[],$6::bigint[]) ` + query
			if _, err := u.Tx.ExecContext(u.Ctx, all, team, idsOf(servers, "server"), classes, ids, applications, services); err != nil {
				return err
			}
		}
		return nil
	}
	if err := run(purgedFirst); err != nil {
		return count, err
	}
	for _, resource := range resources {
		if err := deleteResource(u, resource); err != nil {
			return count, err
		}
	}
	if err := run(purgedAfterResources); err != nil {
		return count, err
	}
	for _, server := range servers {
		if err := u.ForceDelete(server); err != nil {
			return count, err
		}
	}
	for _, project := range projects {
		if err := pictures.Delete(u, project, "icon", true); err != nil {
			return count, err
		}
		if err := u.Delete(project); err != nil {
			return count, err
		}
	}
	// Sentinel and its data stay on the servers. Coolify refuses the connection of a server without a row.
	for _, rows := range []string{"node_workloads WHERE preview_of_id IS NOT NULL AND", "node_workloads WHERE", "node_stacks WHERE", "nodes WHERE", "node_clusters WHERE",
		"registry_credentials WHERE"} {
		if _, err := u.Tx.ExecContext(u.Ctx, "DELETE FROM "+rows+" team_id=$1", team); err != nil {
			return count, err
		}
	}
	if err := run(purgedLast); err != nil {
		return count, err
	}
	if err := teamrecords.DeleteOwned(u, team); err != nil {
		return count, err
	}
	members, err := members(u, team)
	for _, m := range members {
		u.ForgetCache("user:" + apiwrite.String(m.id) + ":team:" + apiwrite.String(team))
	}
	return Purged{Servers: len(servers), Resources: len(resources), Projects: len(projects)}, err
}

func idsOf(records []*apiwrite.Record, kind string) []int64 {
	ids := []int64{}
	for _, record := range records {
		if record.Model.Type == kind {
			ids = append(ids, record.ID())
		}
	}
	return ids
}

// deleteResource deletes a service with its parts, or another resource.
func deleteResource(u *apiwrite.Unit, resource *apiwrite.Record) error {
	if resource.Model.Type == "service" {
		for _, kind := range []string{"service_application", "service_database"} {
			parts, err := u.List(kind, "id", "service_id=$1", resource.ID())
			if err != nil {
				return err
			}
			for _, part := range parts {
				if err := u.ForceDelete(part); err != nil {
					return err
				}
			}
		}
	}
	return u.ForceDelete(resource)
}

// DeleteTeam is DeleteTeamData::handle(): Purge, and the team with its memberships. counted tells that the query of PHP
// counted the members, because the audit event has every attribute.
func DeleteTeam(u *apiwrite.Unit, team int64, counted bool) (Purged, error) {
	count, err := purge(u, team)
	if err != nil {
		return count, err
	}
	if err := ForgetTeamOfMembers(u, team); err != nil {
		return count, err
	}
	if err := u.EndSessions(`SELECT user_id FROM team_user WHERE team_id=$1`, team); err != nil {
		return count, err
	}
	if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM team_user WHERE team_id=$1`, team); err != nil {
		return count, err
	}
	record, err := u.Load("team", "id=$1", team)
	if err != nil || record == nil {
		return count, err
	}
	if counted {
		record.WithCount("members", 1)
	}
	return count, u.Delete(record)
}

// DeleteTeamless is DeleteTeamlessUser: the account with its picture, sign-in identities, sessions, and password resets.
func DeleteTeamless(u *apiwrite.Unit, user *models.User) error {
	id := user.ID
	record, err := models.Record(u.Ctx, user)
	if err != nil {
		return err
	}
	// PHP deletes the account also when the picture stays.
	_ = pictures.Delete(u, record, "avatar", true)
	for _, query := range []string{`DELETE FROM oauth_identities WHERE user_id=$1`, `DELETE FROM user_changelog_reads WHERE user_id=$1`,
		`DELETE FROM password_reset_tokens WHERE email=(SELECT email FROM users WHERE id=$1)`} {
		if _, err := u.Tx.ExecContext(u.Ctx, query, id); err != nil {
			return err
		}
	}
	if err := u.Delete(record); err != nil {
		return err
	}
	return u.EndSessions(`SELECT $1::bigint`, id)
}
