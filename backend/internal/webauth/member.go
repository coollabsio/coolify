package webauth

import (
	"context"
	"database/sql"
	"errors"

	"app/internal/sqltext"
)

// MemberAccess is the access of any user in a team, for work without a browser session. It is nil for a user who is
// not a member.
func MemberAccess(ctx context.Context, db *sqltext.DB, user, teamID int64) (access *Access, admin bool, err error) {
	team := &Team{ID: teamID}
	err = db.QueryRowContext(ctx, "SELECT role, access FROM team_user WHERE user_id=$1 AND team_id=$2 ORDER BY id LIMIT 1", user, teamID).Scan(&team.Role, &team.access)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	access, err = resolveAccess(ctx, db, team)
	return access, team.Admin(), err
}
