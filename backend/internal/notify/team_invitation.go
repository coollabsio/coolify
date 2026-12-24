package notify

// TeamInvitation is the email of an invitation to a team.
func TeamInvitation(team, link string) Mail {
	return email("You have been invited to "+team+" on "+AppName()+".", "invitation-link", "team", markdownEscape(team), "app", AppName(), "invitation_link", link)
}
