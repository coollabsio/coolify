package deployqueue

import (
	"database/sql"
	"errors"
	"slices"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/internal/application"
	"app/internal/phpvalue"
	"app/models"
)

const (
	// BuildServerMessage is the reason of a refusal by Queue. apiwrite.IsDenied tells whether the error is one.
	BuildServerMessage = "This application builds on a build server of the team. You need write access on the whole team to deploy it."
	// UseBuildServersMessage is the reason of a refusal by AuthorizeBuildPlan.
	UseBuildServersMessage = "You need write access on the whole team to build on the build servers of the team."
	// UnapprovedBuildMessage is the reason when UnapprovedBuild stops a webhook deployment.
	UnapprovedBuildMessage = "This application builds on a build server of the team, and no deployment there has used its current build settings yet. A user with write access on the whole team must deploy it once."
	// ChangedBuildMessage is the reason when RefuseBuild stops the deployment of a user.
	ChangedBuildMessage = "This application builds on a build server of the team, and its build settings changed while the deployment waited in the queue. A user with write access on the whole team must deploy it again."
)

// authorizeBuildServers refuses a user without write access on the whole team when the deployment uses a build server. A
// restart also starts its helper there, and it builds when the image is missing or the configuration changed. Webhooks and
// jobs have no user, see UnapprovedBuild.
func authorizeBuildServers(u *apiwrite.Unit, app *models.Application, server int64) error {
	user := u.Principal()
	if user == nil {
		return nil
	}
	if wide, err := writesTeam(u, user, app.EnvironmentID); err != nil || wide {
		return err
	}
	builders, err := buildServers(u, app, server, false)
	if err != nil || len(builders) == 0 {
		return err
	}
	return apiwrite.Denied(BuildServerMessage)
}

// writesTeam tells whether the user has write access on the whole team of an environment. A page can stay open after the
// user switched to another team, where the role can be higher.
func writesTeam(u *apiwrite.Unit, user *access.Principal, environment any) (bool, error) {
	var team int64
	if err := u.Tx.QueryRowContext(u.Ctx, "SELECT p.team_id FROM environments e JOIN projects p ON p.id=e.project_id WHERE e.id=$1", environment).Scan(&team); err != nil {
		return false, err
	}
	if user.TeamID != team {
		var role string
		var grants []byte
		err := u.Tx.QueryRowContext(u.Ctx, "SELECT role,access FROM team_user WHERE team_id=$1 AND user_id=$2", team, user.UserID).Scan(&role, &grants)
		if errors.Is(err, sql.ErrNoRows) {
			return false, apiwrite.Denied("")
		} else if err != nil {
			return false, err
		}
		member := access.Member(user.UserID, team, role, grants)
		user = &member
	}
	return user.Allows("write", "", "", ""), nil
}

// BuildPlan is what decides whether an application builds on a build server.
type BuildPlan struct {
	Pack, Image string  // build_pack and docker_registry_image_name
	BuildServer bool    // is_build_server_enabled
	Servers     []int64 // The main server first, then the additional ones.
}

// BuildPlanOf reads the plan of a stored application.
func BuildPlanOf(u *apiwrite.Unit, app *models.Application) (BuildPlan, error) {
	plan := BuildPlan{Pack: app.BuildPack, Image: phpvalue.OrEmpty(app.DockerRegistryImageName)}
	destination, err := destinationOf(u, app)
	if err != nil {
		return plan, err
	}
	plan.Servers = []int64{apiwrite.Int(destination.Raw("server_id"))}
	if plan.BuildServer, err = buildServerEnabled(u, app); err != nil {
		return plan, err
	}
	rows, err := u.Tx.QueryContext(u.Ctx, "SELECT d.server_id FROM additional_destinations d JOIN servers s ON s.id=d.server_id AND s.deleted_at IS NULL WHERE d.application_id=$1 ORDER BY d.id", app.ID)
	if err != nil {
		return plan, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return plan, err
		}
		plan.Servers = append(plan.Servers, id)
	}
	return plan, rows.Err()
}

// needs tells whether a deployment of the plan uses a build server, also one that is not reachable now.
func (p BuildPlan) needs(u *apiwrite.Unit, environment any) (bool, error) {
	if !buildsOnServer(p.Pack) {
		return false, nil
	}
	for i, server := range p.Servers {
		if i > 0 && p.Image != "" {
			break // Additional servers pull the image.
		}
		if found, err := teamBuildServers(u, environment, server, p.BuildServer, false); err != nil || len(found) > 0 {
			return err == nil, err
		}
	}
	return false, nil
}

// AuthorizeBuildPlan refuses a change by a user without write access on the whole team, when the application needs a build
// server only after the change. before is the zero value for a new application. A job has no user.
func AuthorizeBuildPlan(u *apiwrite.Unit, user *access.Principal, environment any, before, after BuildPlan) error {
	if user == nil || before.Pack == after.Pack && before.Image == after.Image && before.BuildServer == after.BuildServer && slices.Equal(before.Servers, after.Servers) {
		return nil
	}
	if wide, err := writesTeam(u, user, environment); err != nil || wide {
		return err
	}
	if needs, err := after.needs(u, environment); err != nil || !needs {
		return err
	}
	if needed, err := before.needs(u, environment); err != nil || needed {
		return err
	}
	return apiwrite.Denied(UseBuildServersMessage)
}

// UnapprovedBuild tells whether a webhook deployment on server must wait for a user with write access on the whole team:
// it builds on a build server, a member can change the application but not the whole team, and the build settings differ
// from those of the last deployment on a build server.
func UnapprovedBuild(u *apiwrite.Unit, app *models.Application, server int64) (bool, error) {
	builders, err := BuildServers(u, app, server)
	if err != nil || len(builders) == 0 {
		return false, err
	}
	if limited, err := HasLimitedWriter(u, app); err != nil || !limited {
		return false, err
	}
	rec, err := models.Record(u.Ctx, app)
	if err != nil {
		return false, err
	}
	current, err := application.Snapshot(u, rec)
	if err != nil {
		return false, err
	}
	built, err := application.BuiltWithCurrentSettings(u, app, current)
	return !built, err
}

// queuedConfiguration is the configuration that a user with write access on the whole team deploys on a build server. The
// deployment stores it for RefuseBuild. It is nil when no member can change the application but not the whole team, or
// when the deployment uses no build server. It is empty for a user without that access: the server can start to need a
// build server while the deployment waits.
func queuedConfiguration(u *apiwrite.Unit, app *models.Application, server int64) (*apiwrite.Map, error) {
	user := u.Principal()
	if user == nil {
		return nil, nil
	}
	if wide, err := writesTeam(u, user, app.EnvironmentID); err != nil {
		return nil, err
	} else if !wide {
		return apiwrite.M(), nil
	}
	if builders, err := buildServers(u, app, server, false); err != nil || len(builders) == 0 {
		return nil, err
	}
	if limited, err := HasLimitedWriter(u, app); err != nil || !limited {
		return nil, err
	}
	// The job compares with the stored application, so unsaved values of the caller must not count here.
	stored, err := u.List("application", "id", "id=$1", app.ID)
	if err != nil || len(stored) == 0 {
		return nil, err
	}
	return application.Snapshot(u, stored[0])
}

// RefuseBuild gives the reason when a deployment must not start its build on a build server, or "". The deployment of a
// user builds only with the build settings that the application had when the user queued it. current is the Snapshot that
// the caller keeps for the build, and limited is the result of HasLimitedWriter.
func RefuseBuild(u *apiwrite.Unit, app *models.Application, deployment *models.ApplicationDeploymentQueue, current *apiwrite.Map, limited bool) (string, error) {
	if deployment.ConfigurationSnapshot != nil {
		queued := application.StoredSnapshot(u, deployment)
		if queued == nil {
			return BuildServerMessage, nil // Queued by a user without write access on the whole team.
		}
		if same, err := application.HasBuildSettings(app, current, queued); err != nil || !same {
			return ChangedBuildMessage, err
		}
		return "", nil
	}
	if !limited || !deployment.IsWebhook {
		return "", nil
	}
	if built, err := application.BuiltWithCurrentSettings(u, app, current); err != nil || !built {
		return UnapprovedBuildMessage, err
	}
	return "", nil
}

// HasLimitedWriter tells whether a member of the team can change the application but not the whole team.
func HasLimitedWriter(u *apiwrite.Unit, app *models.Application) (bool, error) {
	rows, err := u.Tx.QueryContext(u.Ctx, `SELECT m.user_id,m.team_id,m.role,m.access,p.uuid,e.uuid FROM environments e JOIN projects p ON p.id=e.project_id
 JOIN team_user m ON m.team_id=p.team_id WHERE e.id=$1 AND m.role NOT IN ('admin','owner') AND m.access IS NOT NULL`, app.EnvironmentID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var user, team int64
		var role, project, environment string
		var grants []byte
		if err := rows.Scan(&user, &team, &role, &grants, &project, &environment); err != nil {
			return false, err
		}
		member := access.Member(user, team, role, grants)
		if member.Allows("write", project, environment, app.UUID) && !member.Allows("write", "", "", "") {
			return true, nil
		}
	}
	return false, rows.Err()
}

// refuseWebhook stores a webhook deployment as failed with the reason, because the reply of a webhook reaches only the
// Git provider.
func refuseWebhook(u *apiwrite.Unit, app *models.Application, deployment *models.ApplicationDeploymentQueue, reason string) (Result, error) {
	if err := models.Update(u.Ctx, deployment, apiwrite.M("status", Failed)); err != nil {
		return Result{}, err
	}
	if err := LogOf(deployment).Add(u, Entry{Text: reason, Error: true}); err != nil {
		return Result{}, err
	}
	if err := notifyFailure(u, app, deployment); err != nil {
		return Result{}, err
	}
	return Result{StatusSkipped, reason, deployment.DeploymentUUID}, u.Commit()
}
