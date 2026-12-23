// Package notify renders and sends the notifications of app/Notifications.
package notify

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"app/internal/apiwrite"
	"app/internal/live"
)

// Colors of App\Notifications\Dto\DiscordMessage and SlackMessage.
const (
	DiscordSuccess = 0xa1ffa5
	DiscordWarning = 0xffa743
	DiscordError   = 0xff705f
	DiscordInfo    = 0x4f545c

	SlackInfo    = "#0099ff"
	SlackError   = "#ff0000"
	SlackSuccess = "#00ff00"
	SlackWarning = "#ffa500"
)

// Field is one field of a Discord embed.
type Field struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline"`
}

// Discord is App\Notifications\Dto\DiscordMessage.
type Discord struct {
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Color       int     `json:"color"`
	Critical    bool    `json:"isCritical"`
	Ping        string  `json:"pingText"`
	Fields      []Field `json:"fields"`
}

// Payload is toPayload().
func (m Discord) Payload(d *live.Deps) *apiwrite.Map {
	var fields []any
	for _, f := range append(m.Fields[:len(m.Fields):len(m.Fields)], Field{"Time", fmt.Sprintf("<t:%d:R>", d.Now().Unix()), true}) {
		fields = append(fields, apiwrite.M("name", f.Name, "value", f.Value, "inline", f.Inline))
	}
	footer := "Coolify v" + d.Instance.Version
	if d.Instance.Cloud {
		footer = "Coolify Cloud"
	}
	payload := apiwrite.M("embeds", []any{apiwrite.M(
		"title", m.Title, "description", m.Description, "color", m.Color,
		"fields", fields, "footer", apiwrite.M("text", footer),
	)})
	if m.Critical {
		payload.Set("content", m.Ping)
	}
	return payload
}

// Slack is App\Notifications\Dto\SlackMessage.
type Slack struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Color       string `json:"color"`
}

// Payload is the body for Slack, or for Mattermost and other servers with the same API.
func (m Slack) Payload(slack bool) *apiwrite.Map {
	if !slack {
		return apiwrite.M("username", AppName(), "attachments", []any{apiwrite.M(
			"title", m.Title, "color", m.Color, "text", m.Description, "footer", AppName(),
		)})
	}
	block := func(kind, textType, text string) any {
		return apiwrite.M("type", kind, "text", apiwrite.M("type", textType, "text", text))
	}
	return apiwrite.M(
		"text", m.Title,
		"blocks", []any{block("section", "plain_text", "Coolify Notification")},
		"attachments", []any{apiwrite.M("color", m.Color, "blocks", []any{
			block("header", "plain_text", m.Title), block("section", "mrkdwn", m.Description),
		})},
	)
}

// Button is a link below a message. A nil value is null in PHP.
type Button struct {
	Text *string `json:"text,omitempty"`
	URL  *string `json:"url"`
}

func (b Button) url() string {
	if b.URL == nil {
		return ""
	}
	return strings.ReplaceAll(*b.URL, "http://localhost", AppURL())
}

func (b Button) text(fallback string) string {
	if b.Text == nil {
		return fallback
	}
	return *b.Text
}

// Card is the message of Pushover, ntfy and Gotify.
type Card struct {
	Title    string   `json:"title"`
	Message  string   `json:"message"`
	Buttons  []Button `json:"buttons"`
	Level    string   `json:"level"`
	Priority *int     `json:"customPriority,omitempty"` // Only ntfy.
}

func (m Card) level() string {
	if m.Level == "" {
		return "info"
	}
	return m.Level
}

// Pushover is PushoverMessage::toPayload().
func (m Card) Pushover(token, user string) *apiwrite.Map {
	icon := map[string]string{"info": "ℹ️", "error": "❌", "success": "✅ ", "warning": "⚠️"}[m.level()]
	message := m.Message
	for _, b := range m.Buttons {
		message += "&nbsp;<a href='" + b.url() + "'>" + b.text("Click here") + "</a>"
	}
	return apiwrite.M("token", token, "user", user, "title", icon+" "+m.Title, "message", message, "html", 1)
}

// ntfy converts longer messages to files, so stay below its default limit of 4096 bytes.
const ntfyLimit = 4000

// Ntfy is NtfyMessage::toPayload().
func (m Card) Ntfy(topic string) *apiwrite.Map {
	icon := map[string]string{"info": "information_source", "error": "x", "success": "white_check_mark", "warning": "warning"}[m.level()]
	priority := map[string]int{"info": 3, "success": 2, "warning": 4, "error": 5}[m.level()]
	if m.Priority != nil {
		priority = *m.Priority
	}
	message := m.Message
	if len(message) > ntfyLimit {
		cut := ntfyLimit - len("…")
		for !utf8.RuneStart(message[cut]) {
			cut--
		}
		message = message[:cut] + "…"
	}
	payload := apiwrite.M("topic", topic, "title", m.Title, "message", message, "priority", priority, "tags", []any{icon})
	var actions []any
	for _, b := range m.Buttons {
		if url := b.url(); url != "" && len(actions) < 3 {
			actions = append(actions, apiwrite.M("action", "view", "label", b.text("Click here"), "url", url))
		}
	}
	if len(actions) > 0 {
		payload.Set("actions", actions)
	}
	return payload
}

// Gotify is GotifyMessage::toPayload().
func (m Card) Gotify() *apiwrite.Map {
	icon, priority := "ℹ️", 4
	switch m.level() {
	case "error":
		icon, priority = "❌", 8
	case "warning":
		icon, priority = "⚠️", 6
	case "success":
		icon = "✅"
	}
	message, click := m.Message, ""
	for _, b := range m.Buttons {
		if url := b.url(); url != "" {
			if click == "" {
				click = url
			}
			message += "\n\n" + b.text("Open") + ": " + url
		}
	}
	payload := apiwrite.M("title", icon+" "+m.Title, "message", message, "priority", priority)
	if click != "" {
		payload.Set("extras", apiwrite.M("client::notification", apiwrite.M("click", apiwrite.M("url", click))))
	}
	return payload
}

// AppName is config('app.name').
func AppName() string { return env("APP_NAME", "Coolify") }

// AppURL is config('app.url').
func AppURL() string { return env("APP_URL", "http://localhost") }

func env(name, fallback string) string {
	if value, found := os.LookupEnv(name); found {
		return value
	}
	return fallback
}

// TelegramButtons returns the inline keyboard row, and the same links as text.
func TelegramButtons(buttons []Button) (row []any, links string) {
	row = []any{}
	var lines []string
	for _, b := range buttons {
		var url any
		if b.URL != nil {
			url = b.url()
		}
		row = append(row, apiwrite.M("text", b.text("Click here"), "url", url))
		lines = append(lines, b.text("Click here")+": "+b.url())
	}
	return row, strings.Join(lines, "\n")
}
