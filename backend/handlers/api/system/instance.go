package system

import "app/internal/apiwrite"

// InstanceSwitch changes one instance setting: disable_api(), enable_mcp() and
// disable_mcp() of OtherController.
type InstanceSwitch struct {
	Field        string
	Value        bool
	Event        string // The audit event after a change.
	DeniedEvent  string
	Done, Denied string
}

func (s InstanceSwitch) Handle(c *apiwrite.Call) (*apiwrite.Response, error) {
	// getTeamIdFromToken() is text, and PHP writes it so to the audit metadata.
	team := func() *apiwrite.Map { return apiwrite.M("team_id", apiwrite.String(c.P.TeamID)) }
	if c.P.TeamID != 0 || !c.P.Admin {
		if err := c.Audit(s.DeniedEvent, team(), "warning"); err != nil {
			return nil, err
		}
		return apiwrite.Message(403, s.Denied)
	}
	settings, err := c.Load("instance_settings", "id=0")
	if err != nil {
		return nil, err
	}
	if err := settings.Set(s.Field, s.Value); err != nil {
		return nil, err
	}
	if err := c.Save(settings); err != nil {
		return nil, err
	}
	if err := c.Audit(s.Event, team()); err != nil {
		return nil, err
	}
	return apiwrite.Message(200, s.Done)
}
