package teams

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"

	"app/internal/accounts"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/internal/webshell"
	"app/models"
)

func DangerZone(c *webauth.Context) (*webauth.Response, error) {
	if c.Team.Role != "owner" {
		return nil, webauth.Forbidden
	}
	return dangerPage(c)
}

func RefreshDangerZone(c *webauth.Context) (*webauth.Response, error) {
	team, err := formTeam(c)
	if err != nil {
		return nil, err
	}
	if team.Role != "owner" {
		return nil, webauth.Forbidden
	}
	if _, err := c.SwitchTeam(team.ID); err != nil {
		return nil, err
	}
	c.RenderAs(c.Path("team.danger-zone"))
	return dangerPage(c)
}

// blockers are the records that a team must not have when it is deleted. Deleted servers do not count.
var blockers = []struct{ label, count, route string }{
	{"project", `SELECT COUNT(*) FROM projects WHERE team_id=$1`, "project.index"},
	{"server", `SELECT COUNT(*) FROM servers WHERE team_id=$1 AND deleted_at IS NULL`, "server.index"},
	{"Git source", `SELECT (SELECT COUNT(*) FROM github_apps WHERE team_id=$1 AND NOT is_system_wide)+(SELECT COUNT(*) FROM gitlab_apps WHERE team_id=$1 AND NOT is_system_wide)
 +(SELECT COUNT(*) FROM gitea_apps WHERE team_id=$1 AND NOT is_system_wide)`, "source.all"},
}

func dangerPage(c *webauth.Context) (*webauth.Response, error) {
	team := c.Team
	list := []inertia.Props{}
	for _, blocker := range blockers {
		var count int
		if err := c.App.DB.QueryRowContext(c, blocker.count, team.ID).Scan(&count); err != nil {
			return nil, err
		}
		if count == 0 {
			continue
		}
		label := strconv.Itoa(count) + " " + blocker.label
		if count > 1 {
			label += "s"
		}
		list = append(list, inertia.P("label", label, "href", c.Path(blocker.route)))
	}
	var personal, subscribed bool
	if err := c.App.DB.QueryRowContext(c, `SELECT personal_team,EXISTS(SELECT 1 FROM subscriptions WHERE team_id=teams.id) FROM teams WHERE id=$1`, team.ID).Scan(&personal, &subscribed); err != nil {
		return nil, err
	}
	state := "blocked"
	switch {
	case team.ID == 0:
		state = "defaultTeam"
	case len(c.User.Teams()) == 1 || personal:
		state = "lastOrPersonal"
	case subscribed:
		state = "subscription"
	case len(list) == 0:
		state = "deletable"
	}
	resources := []inertia.Props{}
	err := webshell.Rows(c, `SELECT 'Project',name,uuid FROM projects WHERE team_id=$1 UNION ALL SELECT 'Server',name,uuid FROM servers WHERE team_id=$1 AND deleted_at IS NULL`, func(rows *sql.Rows) error {
		var kind, name, uuid string
		err := rows.Scan(&kind, &name, &uuid)
		route := strings.ToLower(kind)
		resources = append(resources, inertia.P("type", kind, "name", name, "href", c.Path(route+".show", route+"_uuid", uuid)))
		return err
	}, team.ID)
	if err != nil {
		return nil, err
	}
	var shown any
	if team.ID != 0 && !subscribed && len(resources) > 0 {
		shown = resources
	}
	layout, err := teamLayout(c, team)
	if err != nil {
		return nil, err
	}
	return c.Render("Team/DangerZone", inertia.P("title", "Team Danger Zone | Coolify", "teamLayout", layout, "team", inertia.P("id", team.ID, "name", team.Name), "deletionState", state,
		"subscriptionUrl", c.Path("subscription.show"), "blockers", list, "canDelete", true, "resources", shown))
}

func Destroy(c *webauth.Context) (*webauth.Response, error) {
	team, err := formTeam(c)
	if err != nil {
		return nil, err
	}
	err = webauth.Forbidden
	if team.Role == "owner" {
		err = c.Write(func(u *apiwrite.Unit) error { return DeleteEmptyTeam(u, team.ID, c.User.ID) })
	}
	if err != nil {
		return webaction.AnswerError(c, err)
	}
	if err := c.LeaveDeletedTeam(team.ID); err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("team.index")))
}

// DeleteEmptyTeam is App\Actions\Team\DeleteTeam.
func DeleteEmptyTeam(u *apiwrite.Unit, id, user int64) error {
	team, err := models.Load[models.Team](u.Ctx, "id=$1", id)
	if err != nil {
		return err
	}
	if team == nil {
		return webauth.Missing("Team")
	}
	if owner, err := u.Exists(`team_user WHERE team_id=$1 AND user_id=$2 AND role='owner'`, id, user); err != nil {
		return err
	} else if !owner {
		return webaction.Refusal("Only team owners can delete a team.")
	}
	applications, err := models.List[models.Application](u.Ctx, "id", `environment_id IN (SELECT e.id FROM environments e JOIN projects p ON p.id=e.project_id WHERE p.team_id=$1) AND deleted_at IS NULL`, id)
	if err != nil {
		return err
	}
	for _, app := range applications {
		status, err := models.Get(u.Ctx, app, "status")
		if err != nil {
			return err
		}
		if strings.HasPrefix(apiwrite.String(status), "running") {
			return webaction.Refusal("Stop all running applications before deleting this team.")
		}
	}
	if servers, err := models.Exists[models.Server](u.Ctx, "team_id=$1", id); err != nil {
		return err
	} else if servers {
		return webaction.Refusal("Delete all team servers before deleting this team.")
	}
	for _, blocker := range blockers {
		var count int
		if err := u.Tx.QueryRowContext(u.Ctx, blocker.count, id).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			return webaction.Refusal("Delete all team resources before deleting this team.")
		}
	}
	if err := u.EndSessions(`SELECT user_id FROM team_user WHERE team_id=$1 AND user_id<>$2`, id, user); err != nil {
		return err
	}
	if err := accounts.ForgetTeamOfMembers(u, id); err != nil {
		return err
	}
	if _, err := u.Tx.ExecContext(u.Ctx, `DELETE FROM team_user WHERE team_id=$1 AND user_id<>$2`, id, user); err != nil {
		return err
	}
	return models.Delete(u.Ctx, team)
}
