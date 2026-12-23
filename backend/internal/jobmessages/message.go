// Package jobmessages runs the seven notification jobs against synthetic
// provider fixtures. It has no network transport. Captured requests remain in
// memory because their paths, headers and bodies can contain credentials.
package jobmessages

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

type button struct {
	Text *string `json:"text,omitempty"`
	URL  string  `json:"url"`
}

type field struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline"`
}

// The caller supplies the same values the channel DTO received. Version,
// Cloud and Timestamp make Discord rendering independent of the worker clock.
type message struct {
	Title, Body, Level                string
	Buttons                           []button
	AppURL, AppName                   string
	Endpoint, Topic, ChatID, ThreadID string
	Priority                          *int
	SlackColor                        string
	DiscordColor                      int
	Fields                            []field
	Critical, Cloud                   bool
	Ping                              *string
	Version                           string
	Timestamp                         int64
	Payload                           json.RawMessage
}

type credentials struct {
	token, user, password, authorization string
}

type request struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    any               `json:"body"`
}

type body = map[string]any

func filled(s string) bool { return s != "" && s != "0" }

func (b button) label(defaultText string) string {
	if b.Text == nil {
		return defaultText
	}
	return *b.Text
}

func (m message) link(b button) string {
	return strings.ReplaceAll(b.URL, "http://localhost", m.AppURL)
}

// This offline transport only accepts the fixed test hosts. It never resolves
// hostnames and cannot replace SafeWebhookUrl for a live transport.
func fixtureEndpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	return err == nil && u.User == nil && (u.Scheme == "https" || u.Scheme == "http") &&
		(u.Host == "example.com" || u.Host == "hooks.slack.com") && !strings.ContainsAny(endpoint, "{} \r\n")
}

func (m message) render(channel string, auth credentials) (request, error) {
	out := request{Method: "POST", URL: m.Endpoint, Headers: map[string]string{}}
	if channel != "Telegram" && channel != "Pushover" && !fixtureEndpoint(m.Endpoint) {
		return request{}, nil
	}
	switch channel {
	case "Discord":
		footer := "Coolify v" + m.Version
		if m.Cloud {
			footer = "Coolify Cloud"
		}
		fields := append(m.Fields, field{"Time", fmt.Sprintf("<t:%d:R>", m.Timestamp), true})
		payload := body{"embeds": []body{{"title": m.Title, "description": m.Body, "color": m.DiscordColor, "fields": fields, "footer": body{"text": footer}}}}
		if m.Critical {
			payload["content"] = "@here"
			if m.Ping != nil {
				payload["content"] = *m.Ping
			}
		}
		out.Body = payload
	case "Gotify", "Pushover":
		icon, priority := "ℹ️", 4
		switch m.Level {
		case "success":
			icon = "✅"
		case "warning":
			icon, priority = "⚠️", 6
		case "error":
			icon, priority = "❌", 8
		}
		text := m.Body
		if channel == "Gotify" {
			out.URL = strings.TrimRight(m.Endpoint, "/") + "/message"
			out.Headers["X-Gotify-Key"] = auth.token
			payload := body{"title": icon + " " + m.Title, "priority": priority}
			for _, b := range m.Buttons {
				if !filled(b.URL) {
					continue
				}
				link := m.link(b)
				if _, exists := payload["extras"]; !exists {
					payload["extras"] = body{"client::notification": body{"click": body{"url": link}}}
				}
				text += "\n\n" + b.label("Open") + ": " + link
			}
			payload["message"] = text
			out.Body = payload
		} else {
			out.URL = "https://api.pushover.net/1/messages.json"
			// PushoverMessage includes a trailing space in the success icon.
			if m.Level == "success" {
				icon += " "
			}
			for _, b := range m.Buttons {
				text += "&nbsp;<a href='" + m.link(b) + "'>" + b.label("Click here") + "</a>"
			}
			out.Body = body{"token": auth.token, "user": auth.user, "html": 1, "title": icon + " " + m.Title, "message": text}
		}
	case "Ntfy":
		out.URL = strings.TrimRight(m.Endpoint, "/")
		if filled(auth.token) {
			out.Headers["Authorization"] = "Bearer " + auth.token
		} else if filled(auth.user) && filled(auth.password) {
			out.Headers["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(auth.user+":"+auth.password))
		}
		var tag string
		var priority int
		switch m.Level {
		case "info", "":
			tag, priority = "information_source", 3
		case "success":
			tag, priority = "white_check_mark", 2
		case "warning":
			tag, priority = "warning", 4
		case "error":
			tag, priority = "x", 5
		default:
			return request{}, errors.New("invalid ntfy level")
		}
		if m.Priority != nil {
			priority = *m.Priority
		}
		text := m.Body
		if len(text) > 4000 {
			end := 4000 - len("…")
			for !utf8.RuneStart(text[end]) {
				end--
			}
			text = text[:end] + "…"
		}
		payload := body{"topic": m.Topic, "title": m.Title, "message": text, "priority": priority, "tags": []string{tag}}
		var actions []body
		for _, b := range m.Buttons {
			if !filled(b.URL) {
				continue
			}
			actions = append(actions, body{"action": "view", "label": b.label("Click here"), "url": m.link(b)})
			if len(actions) == 3 {
				break
			}
		}
		if len(actions) > 0 {
			payload["actions"] = actions
		}
		out.Body = payload
	case "Slack":
		color := m.SlackColor
		if color == "" {
			color = "#0099ff"
		}
		if strings.HasPrefix(m.Endpoint, "https://hooks.slack.com/") || m.Endpoint == "https://hooks.slack.com" {
			block := func(kind, format, text string) body {
				return body{"type": kind, "text": body{"type": format, "text": text}}
			}
			out.Body = body{
				"text":        m.Title,
				"blocks":      []body{block("section", "plain_text", "Coolify Notification")},
				"attachments": []body{{"color": color, "blocks": []body{block("header", "plain_text", m.Title), block("section", "mrkdwn", m.Body)}}},
			}
		} else {
			out.Body = body{"username": m.AppName, "attachments": []body{{"title": m.Title, "color": color, "text": m.Body, "footer": m.AppName}}}
		}
	case "Telegram":
		out.URL = "https://api.telegram.org/bot" + strings.TrimSpace(auth.token) + "/sendMessage"
		row := make([]button, 0, len(m.Buttons))
		for _, b := range m.Buttons {
			label := b.label("Click here")
			row = append(row, button{&label, m.link(b)})
		}
		keyboard, err := json.Marshal(body{"inline_keyboard": [][]button{row}})
		if err != nil {
			return request{}, err
		}
		payload := m.telegramPayload(m.Body)
		payload["reply_markup"] = strings.ReplaceAll(string(keyboard), "/", `\/`)
		out.Body = payload
	case "Webhook":
		if strings.TrimSpace(auth.authorization) != "" {
			out.Headers["Authorization"] = auth.authorization
		}
		if !json.Valid(m.Payload) {
			return request{}, errors.New("missing webhook payload")
		}
		out.Body = m.Payload
	default:
		return request{}, errors.New("unsupported notification channel")
	}
	return out, nil
}

func (m message) telegramPayload(text string) body {
	payload := body{"chat_id": strings.TrimSpace(m.ChatID), "text": text}
	if filled(m.ThreadID) {
		payload["message_thread_id"] = m.ThreadID
	}
	return payload
}
