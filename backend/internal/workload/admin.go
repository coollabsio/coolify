package workload

import (
	"app/internal/apiwrite"
	"app/internal/isolation"
	"app/models"
)

// SocketRefusal is the text for a user who is not an admin of the team.
func SocketRefusal(subject string) string {
	return subject + " mounts the Docker socket, which controls every container on its server. Only a team admin or owner can create, change, or deploy it."
}

// mayDeploy refuses a user who is not an admin of the team when the container gets control of its server. A deployment without a user, for
// example after a push, is allowed: an admin created the source.
func mayDeploy(u *apiwrite.Unit, workload *models.NodeWorkload, configuration *apiwrite.Map, requester *int64) error {
	subject := "This application"
	if workload.StackService != nil {
		subject = "The service " + *workload.StackService
	}
	reason := isolation.Refusal(child(configuration, "runtime_options"), subject)
	if !apiwrite.Blank(configuration.Get("container_socket_paths")) {
		reason = SocketRefusal(subject)
	}
	if reason == "" || requester == nil {
		return nil
	}
	if admin, err := isAdmin(u, *requester, workload.TeamID); err != nil || admin {
		return err
	}
	return &Refusal{Message: reason, Denied: true}
}

func isAdmin(u *apiwrite.Unit, user, team int64) (bool, error) {
	rows, err := models.Select[string](u.Ctx, "SELECT role FROM team_user WHERE user_id=$1 AND team_id=$2 AND role IN ('admin', 'owner')", user, team)
	return len(rows) > 0, err
}
