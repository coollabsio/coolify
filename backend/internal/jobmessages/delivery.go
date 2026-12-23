package jobmessages

import (
	"errors"
	"strings"

	"app/internal/notifications"
)

// Scripted responses contain just the fields inspected by the PHP jobs. A
// zero status represents a transport failure. No response text is logged.
type response struct {
	Status                   int
	Description, Token, User string
}

type attempt struct {
	First    response
	Fallback response
}

func (r response) classify(channel string) notifications.Outcome {
	if r.Status == 0 || r.Status == 429 || r.Status >= 500 {
		return notifications.Retry
	}
	if channel == "Ntfy" {
		if r.Status >= 400 {
			return notifications.Retry
		}
		return notifications.Delivered
	}
	if r.Status >= 200 && r.Status < 300 {
		return notifications.Delivered
	}
	denied := r.Status == 401 || r.Status == 403 || r.Status == 404
	var configuration bool
	switch channel {
	case "Discord":
		configuration = denied
	case "Telegram":
		configuration = denied || r.Status == 400 && strings.Contains(strings.ToLower(r.Description), "chat not found")
	case "Gotify", "Webhook":
		configuration = denied || r.Status == 410
	case "Slack":
		configuration = r.Status == 403 || r.Status == 404 || r.Status == 410
	case "Pushover":
		configuration = r.Status >= 400 && r.Status < 500 && (r.Token == "invalid" || r.User == "invalid")
	}
	if configuration {
		return notifications.ConfigurationFailure
	}
	return notifications.Rejected
}

// capture simulates a single job attempt including Telegram's immediate
// second post when its provider rejects an inline keyboard.
func (m message) capture(channel string, auth credentials, script attempt) ([]request, notifications.Outcome, error) {
	out, err := m.render(channel, auth)
	if err != nil || out.URL == "" {
		return nil, notifications.Rejected, err
	}
	result := []request{out}
	r := script.First
	if channel == "Telegram" && len(m.Buttons) > 0 && r.Status == 400 {
		reason := strings.ToLower(r.Description)
		if strings.Contains(reason, "button url") || strings.Contains(reason, "button_url") {
			links := make([]string, 0, len(m.Buttons))
			for _, b := range m.Buttons {
				links = append(links, b.label("Click here")+": "+m.link(b))
			}
			out.Body = m.telegramPayload(m.Body + "\n\n" + strings.Join(links, "\n"))
			result = append(result, out)
			r = script.Fallback
		}
	}
	if r.Status != 0 && (r.Status < 100 || r.Status > 599) {
		return nil, notifications.Rejected, errors.New("invalid response fixture")
	}
	return result, r.classify(channel), nil
}
