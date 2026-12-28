package webauth

import (
	"strconv"

	"app/internal/apiwrite"
	"app/internal/identity"
	"app/models"
)

// SwitchTeam is App\Actions\Team\SwitchCurrentTeam. It is false for a team that the user is not a member of.
func (c *Context) SwitchTeam(id int64) (bool, error) {
	team := c.User.Membership(id)
	if team == nil {
		return false, nil
	}
	return true, c.OpenTeam(team)
}

// RefreshTeam is refreshSession(): the session team has its current name. The list of teams keeps the names from the start
// of the request, as in PHP.
func (c *Context) RefreshTeam() error {
	name, err := models.Value[models.Team, string](c, "name", "id=$1", c.Team.ID)
	if err != nil {
		return err
	}
	fresh := *c.Team
	fresh.Name = name
	return c.OpenTeam(&fresh)
}

// LeaveDeletedTeam opens the next team after the session team, or the team of an open page, was deleted. Without a clear
// choice the session has no team, and the user selects one.
func (c *Context) LeaveDeletedTeam(id int64) error {
	fresh, err := LoadUser(c, c.App.DB, "id=$1", c.User.ID)
	if err != nil || fresh == nil {
		return err
	}
	c.User.teams, c.User.currentTeam = fresh.teams, fresh.currentTeam
	user := strconv.FormatInt(c.User.ID, 10)
	if err := c.App.Forget(c, "user:"+user+":team:"+strconv.FormatInt(id, 10)); err != nil {
		return err
	}
	next := c.User.ResolveStoredTeam()
	if next == nil && c.Team.ID != id {
		next = c.User.Membership(c.Team.ID)
	}
	if next != nil {
		return c.OpenTeam(next)
	}
	c.Session.Forget("currentTeam")
	return c.App.Forget(c, "team:"+user)
}

// Summary is the message of a ValidationException.
func Summary(e *Invalid) string {
	text := e.Errors[0].Message
	switch more := len(e.Errors) - 1; {
	case more == 1:
		text += " (and 1 more error)"
	case more > 1:
		text += " (and " + strconv.Itoa(more) + " more errors)"
	}
	return text
}

// CreateTeam is App\Actions\Team\CreateTeam: the user owns the new team, and the session opens it.
func (c *Context) CreateTeam() error {
	var id int64
	err := c.Write(func(u *apiwrite.Unit) error {
		form := c.Form()
		if errs := form.Validate(apiwrite.MessagesOf("combinedMessages()"), apiwrite.F("name", apiwrite.RulesOf("nameRules()")...),
			apiwrite.F("description", apiwrite.RulesOf("descriptionRules()")...)); errs.Any() {
			return Errors(errs)
		}
		team, err := models.Create[models.Team](u.Ctx, apiwrite.M("name", form.Get("name"), "description", form.Get("description"), "personal_team", false, "is_mcp_server_enabled", true))
		if err != nil {
			return err
		}
		id = team.ID
		return identity.JoinTeam(u, c.User.ID, id, "owner", nil)
	})
	if err != nil {
		return err
	}
	fresh, err := LoadUser(c, c.App.DB, "id=$1", c.User.ID)
	if err != nil {
		return err
	}
	c.User.teams = fresh.teams
	_, err = c.SwitchTeam(id)
	return err
}

// RenderAt sets the address of the page that a form action shows. It ignores the query of the page before.
func (c *Context) RenderAt(address string) { c.shownAs = address }
