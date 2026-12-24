package webauth

// SwitchTeam is App\Actions\Team\SwitchCurrentTeam. It is false for a team that the user is not a member of.
func (c *Context) SwitchTeam(id int64) (bool, error) {
	team := c.User.TeamByID(id)
	if team == nil {
		return false, nil
	}
	return true, c.openTeam(team)
}
