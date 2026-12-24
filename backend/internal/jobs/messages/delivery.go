// Package messages has the live jobs that send notifications.
package messages

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/outbound"
	"app/internal/phpvalue"
)

func init() {
	options := func(maxExceptions int) live.Options {
		return live.Options{Tries: 5, Backoff: []time.Duration{10 * time.Second}, MaxExceptions: maxExceptions}
	}
	live.Register("SendMessageToDiscordJob", sendDiscord, options(5))
	live.Register("SendMessageToGotifyJob", sendGotify, options(5))
	live.Register("SendMessageToNtfyJob", sendNtfy, options(5))
	live.Register("SendMessageToPushoverJob", sendPushover, options(5))
	live.Register("SendMessageToSlackJob", sendSlack, options(0))
	live.Register("SendMessageToTelegramJob", sendTelegram, options(3))
	live.Register("SendWebhookJob", sendWebhook, options(5))
}

// target is where a message goes. Settings counts its failures and is null for a message without settings.
type target struct {
	channel  string // Column prefix of the settings.
	label    string
	url      string
	header   map[string]string
	checked  bool // A user sets the URL, so it must pass the SSRF rules.
	settings *handoff.ModelRef
}

// errBlocked means that the rules refuse the URL. PHP logs it and ends the job.
var errBlocked = errors.New("blocked URL")

func ignoreBlocked(err error) error {
	if errors.Is(err, errBlocked) {
		return nil
	}
	return err
}

// ready tells whether the settings of the job still exist, which SerializesModels checks before handle().
func (t target) ready(ctx context.Context, d *live.Deps) error {
	if t.settings == nil {
		return nil
	}
	var id int64
	return missing(d.DB.QueryRowContext(ctx, "SELECT id FROM "+t.channel+"_notification_settings WHERE id = $1", t.settings.ID).Scan(&id))
}

func (t target) post(ctx context.Context, d *live.Deps, payload any) (*outbound.Response, error) {
	request := outbound.Request{Method: http.MethodPost, URL: t.url, Header: map[string]string{"Content-Type": "application/json"}}
	for name, value := range t.header {
		request.Header[name] = value
	}
	if t.checked {
		request.Rule = &outbound.Rule{}
		if reason := d.HTTP.Validate(ctx, *request.Rule, "url", t.url, ""); reason != "" {
			log.Printf("messages: blocked the %s URL %s", t.label, outbound.RedactURL(t.url))
			return nil, errBlocked
		}
		if _, err := d.HTTP.Resolve(ctx, *request.Rule, t.url); err != nil {
			log.Printf("messages: blocked the %s URL %s at send time", t.label, outbound.RedactURL(t.url))
			return nil, errBlocked
		}
	}
	var err error
	if request.Body, err = apiwrite.Encode(payload); err != nil {
		return nil, err
	}
	response, err := d.HTTP.Do(ctx, request)
	if err != nil && ctx.Err() == nil {
		return nil, fmt.Errorf("%s notification request to %s failed (ConnectionException).", t.label, outbound.RedactURL(t.url))
	}
	return response, err
}

// statusTexts has the names of Symfony that differ from Go.
var statusTexts = map[int]string{413: "Content Too Large", 414: "URI Too Long", 416: "Range Not Satisfiable", 422: "Unprocessable Content"}

// settle is handleNotificationResponse(). misconfigured means that the same settings fail again.
func (t target) settle(ctx context.Context, d *live.Deps, response *outbound.Response, misconfigured bool) error {
	if response.Successful() {
		if t.settings == nil {
			return nil
		}
		return notify.RecordSuccess(ctx, d, t.channel, t.settings.ID)
	}
	if response.Status == 429 || response.Status >= 500 {
		return fmt.Errorf("%s notification failed with %d status code.", t.label, response.Status)
	}
	text := statusTexts[response.Status]
	if text == "" {
		text = http.StatusText(response.Status)
	}
	if text == "" {
		text = "Client Error"
	}
	// The response body can echo tokens, so it is never part of the reason.
	reason := fmt.Sprintf("%s returned HTTP %d (%s).", t.label, response.Status, text)
	if misconfigured && t.settings != nil {
		return notify.RecordFailure(ctx, d, t.channel, t.settings.ID, reason)
	}
	if !misconfigured {
		log.Printf("messages: %s rejected the notification: %s", t.label, reason)
	}
	return nil
}

// deliver sends one payload. statuses are the replies that mean wrong settings.
func (t target) deliver(ctx context.Context, d *live.Deps, payload any, statuses ...int) error {
	if err := t.ready(ctx, d); err != nil {
		return err
	}
	response, err := t.post(ctx, d, payload)
	if err != nil {
		return ignoreBlocked(err)
	}
	return t.settle(ctx, d, response, slices.Contains(statuses, response.Status))
}

func sendDiscord(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Message    notify.Discord
		WebhookURL string `json:"webhookUrl"`
		Settings   *handoff.ModelRef
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return target{channel: "discord", label: "Discord", url: args.WebhookURL, checked: true, settings: args.Settings}.
		deliver(ctx, d, args.Message.Payload(d), 401, 403, 404)
}

func sendSlack(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Message    notify.Slack
		WebhookURL string `json:"webhookUrl"`
		Settings   *handoff.ModelRef
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	url, _ := phpvalue.ParseURL(args.WebhookURL)
	return target{channel: "slack", label: "Slack", url: args.WebhookURL, checked: true, settings: args.Settings}.
		deliver(ctx, d, args.Message.Payload(url.Scheme == "https" && url.Host == "hooks.slack.com"), 403, 404, 410)
}

func sendWebhook(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Payload       json.RawMessage
		WebhookURL    string `json:"webhookUrl"`
		Settings      *handoff.ModelRef
		Authorization *string `json:"authorizationHeader"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	payload, err := apiwrite.Decode(args.Payload)
	if err != nil {
		return err
	}
	t := target{channel: "webhook", label: "Webhook", url: args.WebhookURL, checked: true, settings: args.Settings}
	if args.Authorization != nil && phpvalue.Filled(*args.Authorization) {
		t.header = map[string]string{"Authorization": *args.Authorization}
	}
	return t.deliver(ctx, d, payload, 401, 403, 404, 410)
}

func sendGotify(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Message    notify.Card
		URL, Token string
		Settings   *handoff.ModelRef
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	return target{
		channel: "gotify", label: "Gotify", url: strings.TrimRight(args.URL, "/") + "/message", checked: true,
		header: map[string]string{"X-Gotify-Key": args.Token}, settings: args.Settings,
	}.deliver(ctx, d, args.Message.Gotify(), 401, 403, 404, 410)
}

func sendPushover(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Message     notify.Card
		Token, User string
		Settings    *handoff.ModelRef
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	t := target{channel: "pushover", label: "Pushover", url: "https://api.pushover.net/1/messages.json", settings: args.Settings}
	if err := t.ready(ctx, d); err != nil {
		return err
	}
	response, err := t.post(ctx, d, args.Message.Pushover(args.Token, args.User))
	if err != nil {
		return err
	}
	wrong := response.Status >= 400 && response.Status < 500 && (response.JSON("token") == "invalid" || response.JSON("user") == "invalid")
	return t.settle(ctx, d, response, wrong)
}

func sendNtfy(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Message  notify.Card
		URL      string  `json:"ntfyUrl"`
		Topic    string  `json:"ntfyTopic"`
		Token    *string `json:"ntfyToken"`
		Username *string `json:"ntfyUsername"`
		Password *string `json:"ntfyPassword"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	t := target{label: "Ntfy", url: strings.TrimRight(args.URL, "/"), checked: true, header: map[string]string{}}
	if truthy(args.Token) {
		t.header["Authorization"] = "Bearer " + strings.TrimSpace(*args.Token)
	} else if truthy(args.Username) && truthy(args.Password) {
		t.header["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(*args.Username+":"+*args.Password))
	}
	response, err := t.post(ctx, d, args.Message.Ntfy(args.Topic))
	if err != nil {
		return ignoreBlocked(err)
	}
	if response.Status >= 400 {
		return fmt.Errorf("Ntfy notification failed with %d status code.", response.Status)
	}
	return nil
}

func truthy(value *string) bool { return value != nil && *value != "" && *value != "0" }

func sendTelegram(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Text          string
		Buttons       []notify.Button
		Token, ChatID string
		ThreadID      *string `json:"threadId"`
		Settings      *handoff.ModelRef
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	t := telegramTarget(args.Token)
	t.settings = args.Settings
	if err := t.ready(ctx, d); err != nil {
		return err
	}
	response, err := t.telegram(ctx, d, args.Text, args.Buttons, args.ChatID, args.ThreadID)
	if err != nil {
		return err
	}
	description := strings.ToLower(response.String("description", ""))
	wrong := slices.Contains([]int{401, 403, 404}, response.Status) || response.Status == 400 && strings.Contains(description, "chat not found")
	return t.settle(ctx, d, response, wrong)
}

// telegram is SendMessageToTelegramJob::sendMessage().
func (t target) telegram(ctx context.Context, d *live.Deps, text string, buttons []notify.Button, chat string, thread *string) (*outbound.Response, error) {
	payload := func(text string) *apiwrite.Map {
		p := apiwrite.M("chat_id", phpvalue.Trim(chat), "text", text)
		if truthy(thread) {
			p.Set("message_thread_id", *thread)
		}
		return p
	}
	keys, links := notify.TelegramButtons(buttons)
	keyboard, err := apiwrite.Encode(apiwrite.M("inline_keyboard", []any{keys}))
	if err != nil {
		return nil, err
	}
	first := payload(text)
	first.Set("reply_markup", string(keyboard))
	response, err := t.post(ctx, d, first)
	if err != nil {
		return nil, err
	}
	description := strings.ToLower(response.String("description", ""))
	// Telegram refuses the whole message for a button that it cannot open, such as an IP address.
	if len(keys) > 0 && response.Status == 400 && (strings.Contains(description, "button url") || strings.Contains(description, "button_url")) {
		if response, err = t.post(ctx, d, payload(text+"\n\n"+links)); err != nil {
			return nil, err
		}
	}
	return response, nil
}

// TestTelegram sends the test message while the user waits. The caller reads the answer of Telegram.
func TestTelegram(ctx context.Context, d *live.Deps, team int64, token, chat string) (*outbound.Response, error) {
	text, buttons, err := notify.TelegramTest(ctx, d, team)
	if err != nil {
		return nil, err
	}
	return telegramTarget(token).telegram(ctx, d, text, buttons, chat, nil)
}

func telegramTarget(token string) target {
	// Telegram answers 404 for a token with the space or the new line of a pasted value.
	return target{channel: "telegram", label: "Telegram", url: "https://api.telegram.org/bot" + phpvalue.Trim(token) + "/sendMessage"}
}

func missing(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return live.ErrMissingModel
	}
	return err
}
