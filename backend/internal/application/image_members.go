package application

import (
	"database/sql"
	"slices"

	"app/internal/access"
	"app/internal/apiwrite"
	"app/models"
)

// MemberCanReplaceImage tells if memberWhoCanReplaceImageOutsideAccess() finds a user: a member of the team who can
// change this application, but not another resource that runs the image that the application pushes.
func MemberCanReplaceImage(u *apiwrite.Unit, app *apiwrite.Record, team int64) (bool, error) {
	image := app.Text("docker_registry_image_name")
	if !pushesImage(image, app.Text("build_pack")) {
		return false, nil
	}
	others, err := models.ListOwnedRecords[models.Application](u, team, "id", "id<>$2", app.ID())
	if err != nil {
		return false, err
	}
	resources, err := usingImage(u, team, others, registryRepository(image))
	if err != nil || len(resources) == 0 {
		return false, err
	}
	members, err := membersOf(u, team)
	if err != nil {
		return false, err
	}
	for _, member := range members {
		c := &apiwrite.Call{Unit: u, P: member}
		may, err := canUpdate(c, app)
		if err != nil {
			return false, err
		}
		if !may {
			continue
		}
		for _, res := range resources {
			if may, err = canUpdate(c, res); err != nil {
				return false, err
			}
			// Only an admin of the root team can change the database of the instance.
			if !may || res.ID() == 0 && slices.Contains(apiwrite.Databases, res.Model.Type) && !member.Admin {
				return true, nil
			}
		}
	}
	return false, nil
}

func membersOf(u *apiwrite.Unit, team int64) (members []access.Principal, err error) {
	rows, err := u.Tx.QueryContext(u.Ctx, "SELECT user_id,role,access FROM team_user WHERE team_id=$1 ORDER BY id", team)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var user int64
		var role sql.NullString
		var grants []byte
		if err := rows.Scan(&user, &role, &grants); err != nil {
			return nil, err
		}
		members = append(members, access.Member(user, team, role.String, grants))
	}
	return members, rows.Err()
}
