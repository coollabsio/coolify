package webauth

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"app/internal/sqltext"
)

// OpenTeam is refreshSession($team): the team of the session, the PHP caches and the stored choice of the user.
func (c *Context) OpenTeam(team *Team) error {
	c.Session.SetTeamID(team.ID)
	c.Team = team
	user := strconv.FormatInt(c.User.ID, 10)
	if err := c.App.Forget(c, "team:"+user, "user:"+user+":team:"+strconv.FormatInt(team.ID, 10)); err != nil {
		return err
	}
	if c.Session.Get("impersonating").Truthy() || c.User.currentTeam != nil && *c.User.currentTeam == team.ID {
		return nil
	}
	_, err := c.App.DB.ExecContext(c, `UPDATE users SET current_team_id=$2,updated_at=$3 WHERE id=$1`, c.User.ID, team.ID, c.App.Timestamp())
	c.User.currentTeam = &team.ID
	return err
}

func (c *Context) checkForcePasswordReset() (*Response, error) {
	switch c.path {
	case "force-password-reset", "two-factor-challenge", "livewire/update", "logout":
		return nil, nil
	}
	if c.User != nil && c.User.ForcePasswordReset {
		return c.Redirect(c.Path("auth.force-password-reset")), nil
	}
	return nil, nil
}

// Tables of the records whose team a direct link opens. The order is the order in SwitchToResourceTeam.
var teamRecords = []struct {
	parameter string
	query     sqltext.SQL
}{
	{"project_uuid", `SELECT team_id FROM projects WHERE uuid=$1`},
	{"server_uuid", `SELECT team_id FROM servers WHERE uuid=$1 AND deleted_at IS NULL`},
	{"storage_uuid", `SELECT team_id FROM s3_storages WHERE uuid=$1`},
	{"private_key_uuid", `SELECT team_id FROM private_keys WHERE uuid=$1`},
	{"cloud_token_uuid", `SELECT team_id FROM cloud_provider_tokens WHERE uuid=$1`},
	{"cloud_init_script_uuid", `SELECT team_id FROM cloud_init_scripts WHERE uuid=$1`},
	{"github_app_uuid", `SELECT team_id FROM github_apps WHERE uuid=$1 AND NOT is_system_wide`},
	{"gitlab_app_uuid", `SELECT team_id FROM gitlab_apps WHERE uuid=$1 AND NOT is_system_wide`},
	{"gitea_app_uuid", `SELECT team_id FROM gitea_apps WHERE uuid=$1 AND NOT is_system_wide`},
	{"destination_uuid", `SELECT s.team_id FROM (SELECT server_id,uuid,0 AS o FROM standalone_dockers UNION ALL SELECT server_id,uuid,1 FROM swarm_dockers) d
 JOIN servers s ON s.id=d.server_id AND s.deleted_at IS NULL WHERE d.uuid=$1 ORDER BY d.o LIMIT 1`},
}

func (c *Context) teamOfRecord() (*int64, error) {
	for _, record := range teamRecords {
		uuid := c.Params[record.parameter]
		if uuid == "" {
			continue
		}
		var team sql.NullInt64
		err := c.App.DB.QueryRowContext(c, record.query, uuid).Scan(&team)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !team.Valid {
			return nil, nil
		}
		return &team.Int64, err
	}
	return nil, nil
}

// switchToResourceTeam opens a direct link to a record of another team of the user. It never opens a team that the
// user is not a member of. An Inertia partial reload uses the team of the resource for this request only, because the
// page of another tab can have a different session team.
func (c *Context) switchToResourceTeam() (*Response, error) {
	if c.User == nil || c.R.Method != http.MethodGet {
		return nil, nil
	}
	id, err := c.teamOfRecord()
	if err != nil || id == nil {
		return nil, err
	}
	team := c.User.TeamByID(*id)
	if team == nil {
		return nil, nil
	}
	if c.partialReload() {
		c.Team = team
		c.partialTeam = team
		return nil, nil
	}
	if current, ok := c.Session.TeamID(); ok && current == *id {
		return nil, nil
	}
	if c.R.Header.Get("Purpose") == "prefetch" {
		location := c.FullURL()
		if c.PreferredUI() != "svelte" {
			query := c.R.URL.Query()
			query.Set("ui", "svelte")
			location = c.Root() + strings.TrimRight(c.R.URL.EscapedPath(), "/") + "?" + normalizeQuery(query.Encode())
		}
		return c.Location(location), nil
	}
	return nil, c.OpenTeam(team)
}

// partialReload reports an Inertia partial reload: the client names props of the current component.
func (c *Context) partialReload() bool {
	return c.R.Header.Get("X-Inertia-Partial-Data") != "" && c.R.Header.Get("X-Inertia-Partial-Component") != ""
}

// decideWhatToDo sets c.Team, or sends the user to the team selection or the onboarding.
func (c *Context) decideWhatToDo() (*Response, error) {
	if c.User == nil {
		return nil, nil
	}
	if len(c.User.teams) == 0 {
		if err := c.RecreatePersonalTeam(c.User); err != nil {
			return nil, err
		}
	}
	if c.partialTeam == nil {
		var team *Team
		if id, ok := c.Session.TeamID(); ok {
			if team = c.User.TeamByID(id); team == nil {
				c.Session.Forget("currentTeam")
			}
		}
		switch {
		case team != nil:
			if err := c.OpenTeam(team); err != nil {
				return nil, err
			}
			if c.Route.Name == "team.select" {
				return c.Redirect(c.Path("dashboard")), nil
			}
		case c.User.ResolveStoredTeam() != nil:
			if err := c.OpenTeam(c.User.ResolveStoredTeam()); err != nil {
				return nil, err
			}
		case c.Route.Name == "team.select" || c.Route.Name == "team.select.store":
			return nil, nil
		default:
			return c.Redirect(c.Path("team.select")), nil
		}
	}
	if c.Cloud() {
		if response, done, err := c.decideOnCloud(); done || err != nil {
			return response, err
		}
	}
	if c.App.Env != "local" && c.Team.Role != "member" && c.Team.ShowBoarding && !c.PathIs(c.App.Table.BoardingPaths...) && !strings.HasPrefix(c.path, "onboarding/") {
		if c.Cloud() && strings.HasPrefix(c.path, "invitations") {
			return nil, nil
		}
		return c.Redirect(c.Path("onboarding")), nil
	}
	if c.Cloud() {
		plan, err := c.Plan()
		if err != nil || c.path == "verify" || plan.Active && c.Route.Name == "subscription.index" {
			return c.Redirect("/"), err
		}
	}
	return nil, nil
}

const twoFactorMessage = "Your team requires two-factor authentication. Configure it to continue."

// requireTeamTwoFactor closes each team that requires more than the user has: an action can name a record of a team that
// is not the one of the session. PHP checks only the team of the session.
func (c *Context) requireTeamTwoFactor() (*Response, error) {
	if c.User == nil || c.User.TwoFactor || c.User.ForcePasswordReset {
		return nil, nil
	}
	for _, team := range c.User.teams {
		team.closed = team.TwoFactorRequired
	}
	if c.Team == nil || !c.Team.TwoFactorRequired {
		return nil, nil
	}
	for _, path := range c.App.Table.TwoFactorPaths {
		if path == c.path {
			return nil, nil
		}
	}
	if c.expectsJSON() {
		return c.fail(&Abort{Status: http.StatusForbidden, Message: twoFactorMessage})
	}
	return c.Redirect(c.Path("two-factor.required")), nil
}

// ensureTeamWide checks the team of the canvas token or the session, and the team of the record in the URL.
func (c *Context) ensureTeamWide() error {
	var teams []*Team
	if c.tokenTeam != nil {
		teams = append(teams, c.tokenTeam)
	} else if c.Team != nil {
		teams = append(teams, c.Team)
	}
	id, err := c.teamOfRecord()
	if err != nil {
		return err
	}
	if id != nil {
		if team := c.User.TeamByID(*id); team != nil {
			teams = append(teams, team)
		}
	}
	for _, team := range teams {
		a, err := resolveAccess(c, c.App.DB, team)
		if err != nil {
			return err
		}
		if !a.WholeTeam() {
			return &Abort{Status: http.StatusForbidden, Message: "Your access in this team is limited to some projects."}
		}
	}
	return nil
}
