package notify

import "app/internal/markdown"

// Feedback is the email of SendFeedback to the Coolify team.
func Feedback(subject, description string) Mail {
	return Mail{"[HELP]: " + subject, e(description) + "\n\n" + markdown.Render("---") + "\n\n\n"}
}
