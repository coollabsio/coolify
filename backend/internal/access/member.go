package access

import "encoding/json"

// Member is the principal of a user without a token, with the role and the grants of the row in team_user. grants is
// nil for NULL, which gives a member read access to the whole team.
func Member(user, team int64, role string, grants []byte) Principal {
	p := Principal{UserID: user, TeamID: team, Admin: role == "admin" || role == "owner", abilities: []string{"*"}}
	if grants == nil || string(grants) == "null" {
		p.members = []grant{{Scope: "team", Levels: []string{"read"}}}
	} else if json.Unmarshal(grants, &p.members) != nil {
		p.members = nil
	}
	return p
}
