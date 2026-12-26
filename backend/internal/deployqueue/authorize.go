package deployqueue

import (
	"database/sql"
	"errors"

	"app/internal/access"
	"app/internal/apiwrite"
)

// BuildServerMessage is the reason of a refusal by Queue. apiwrite.IsDenied tells whether the error is one.
const BuildServerMessage = "This application builds on a build server of the team. You need write access on the whole team to deploy it."

// authorizeBuildServers refuses a user without write access on the whole team when the deployment uses a build server. A
// restart also starts its helper there, and it builds when the image is missing or the configuration changed. Webhooks and
// jobs have no user.
func authorizeBuildServers(u *apiwrite.Unit, app *apiwrite.Record, server int64) error {
	user := u.Principal()
	if user == nil {
		return nil
	}
	team, err := teamOf(u, app)
	if err != nil {
		return err
	}
	// A page can stay open after the user switched to another team, where the role can be higher.
	if user.TeamID != team {
		var role string
		var grants []byte
		err := u.Tx.QueryRowContext(u.Ctx, "SELECT role,access FROM team_user WHERE team_id=$1 AND user_id=$2", team, user.UserID).Scan(&role, &grants)
		if errors.Is(err, sql.ErrNoRows) {
			return apiwrite.Denied("")
		} else if err != nil {
			return err
		}
		member := access.Member(user.UserID, team, role, grants)
		user = &member
	}
	if user.Allows("write", "", "", "") {
		return nil
	}
	builders, err := BuildServers(u, app, server)
	if err != nil || len(builders) == 0 {
		return err
	}
	return apiwrite.Denied(BuildServerMessage)
}
