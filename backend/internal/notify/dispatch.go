package notify

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/phpvalue"
	"app/internal/runtimestore"
)

// classes has every notification by its class below App\Notifications.
var classes = map[string]func(*builder) *Notification{}

func class(name string, make func(*builder) *Notification) { classes[name] = make }

// Classes returns the ported classes below App\Notifications.
func Classes() []string {
	names := []string{}
	for name := range classes {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Options are the queue properties of a notification class.
func Options(name string) live.Options {
	switch name {
	case `Internal\GeneralNotification`:
		return live.Options{Tries: 1}
	case `TransactionalEmails\ResetPassword`: // It has no queue.
		return live.Options{Tries: 1}
	case "Test":
		return live.Options{Tries: 5}
	}
	second := time.Second
	return live.Options{Tries: 5, MaxExceptions: 5, Backoff: []time.Duration{10 * second, 20 * second, 30 * second, 40 * second, 50 * second}}
}

const namespace = handoff.Notifications

// onlyChannel is an argument that selects one channel. PHP gives each channel its own queued job. Go does that only
// for the email, because the other channels just queue a message. A job that waited in Horizon can select any channel.
const onlyChannel = "onlyChannel"

// Notify is $notifiable->notify(new $class(...)). It queues the messages of the channels that are on, and one more
// job of the same class for the email.
func Notify(ctx context.Context, d *live.Deps, name string, raw json.RawMessage) error {
	var args map[string]json.RawMessage
	if err := json.Unmarshal(raw, &args); err != nil {
		return live.Fail(err)
	}
	only := args[onlyChannel]
	delete(args, onlyChannel)
	make, found := classes[name]
	if !found {
		return live.Fail(errors.New("unknown notification " + name))
	}
	n, notified, err := render(ctx, d, make, args)
	if err != nil {
		return err
	}
	if only != nil {
		var channel string
		if err := json.Unmarshal(only, &channel); err != nil {
			return live.Fail(err)
		}
		if n.personal != "" {
			return n.sendPersonal(ctx, d)
		}
		if n.stale {
			return nil
		}
		if channel == "email" {
			return n.sendEmail(ctx, d, name, notified.ID())
		}
		settings, err := teamSettings(ctx, d, notified.ID())
		if err != nil {
			return err
		}
		if job := n.message(channel, settings[channel]); job != nil {
			return d.Queue.Push(ctx, *job)
		}
		return nil
	}
	if err := n.fanOut(ctx, d, name, notified, args); err != nil {
		return live.Fail(err) // A second run could send a message again.
	}
	return nil
}

// channelNames has the order of getEnabledChannels().
var channelNames = []string{"email", "discord", "telegram", "slack", "pushover", "webhook", "ntfy", "gotify"}

var alwaysSent = []string{
	"server_force_enabled", "server_force_disabled", "general", "test", "ssl_certificate_renewal",
	"hetzner_deletion_failure", "api_token_expiring", "api_token_failing", "project_config",
}

func isEnabled(channel string, settings *apiwrite.Record) bool {
	if channel == "email" {
		return apiwrite.Bool(settings.Get("resend_enabled")) || apiwrite.Bool(settings.Get("smtp_enabled")) || apiwrite.Bool(settings.Get("use_instance_email_settings"))
	}
	return apiwrite.Bool(settings.Get(channel + "_enabled"))
}

type channelSettings map[string]*apiwrite.Record

func teamSettings(ctx context.Context, d *live.Deps, team int64) (channelSettings, error) {
	all := channelSettings{}
	err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		for _, channel := range channelNames {
			list, err := u.List(settingsKind(channel), "id", "team_id=$1", team)
			if err != nil {
				return err
			}
			if len(list) > 0 {
				all[channel] = list[0]
			}
		}
		return nil
	})
	return all, err
}

// HasChannel checks whether a team can receive an event before a job records it as sent.
func HasChannel(ctx context.Context, d *live.Deps, team int64, event string) (bool, error) {
	settings, err := teamSettings(ctx, d, team)
	if err != nil {
		return false, err
	}
	n := Notification{event: event}
	return len(n.via(settings)) > 0, nil
}

// via returns the channels of the notification.
func (n *Notification) via(settings channelSettings) (channels []string) {
	if n.only != "" {
		return []string{n.only}
	}
	for _, channel := range channelNames {
		s := settings[channel]
		if s == nil || !isEnabled(channel, s) || n.event == "general" && channel == "email" {
			continue
		}
		if slices.Contains(alwaysSent, n.event) || apiwrite.Bool(s.Get(n.event+"_"+channel+"_notifications")) {
			channels = append(channels, channel)
		}
	}
	return channels
}

func (n *Notification) fanOut(ctx context.Context, d *live.Deps, name string, notified *apiwrite.Record, args map[string]json.RawMessage) error {
	if n.stale {
		return nil
	}
	if n.limiter != "" {
		if limited, err := isRateLimited(ctx, d, n.limiter); err != nil || limited {
			return err
		}
	}
	email := func() error {
		again := handoff.Args{onlyChannel: "email"}
		for key, value := range args {
			again[key] = value
		}
		return d.Queue.Push(ctx, handoff.Job{Class: namespace + name, Args: again})
	}
	if n.personal != "" {
		return email()
	}
	settings, err := teamSettings(ctx, d, notified.ID())
	if err != nil {
		return err
	}
	channels := n.via(settings)
	if len(channels) == 0 {
		return nil
	}
	if n.throttled != nil {
		claimed, err := claim(ctx, d, n.throttled, namespace+name, n.minutes)
		if err != nil || !claimed {
			return err
		}
	}
	for _, channel := range channels {
		if channel == "email" {
			err = email()
		} else if job := n.message(channel, settings[channel]); job != nil {
			err = d.Queue.Push(ctx, *job)
		}
		if err != nil {
			if n.throttled != nil {
				_, _ = d.DB.ExecContext(context.WithoutCancel(ctx), "DELETE FROM notification_throttles WHERE notifiable_type=$1 AND notifiable_id=$2 AND notification=$3",
					n.throttled.class, n.throttled.id, namespace+name)
			}
			return err
		}
	}
	return nil
}

// firstInWindow is RateLimiter::attempt() without attempts that are left. Laravel stores numbers without serialization.
var firstInWindow = runtimestore.NewScript(`
if redis.call('EXISTS', KEYS[2]) == 1 then return 0 end
redis.call('SET', KEYS[2], ARGV[1], 'EX', ARGV[2])
redis.call('SET', KEYS[1], 1, 'EX', ARGV[2])
return 1`, func(tx *runtimestore.Tx, keys, args []string) any {
	if tx.Exists(keys[1]) == 1 {
		return int64(0)
	}
	window := runtimestore.Seconds(args[1])
	tx.Set(keys[1], args[0], window)
	tx.Set(keys[0], 1, window)
	return int64(1)
})

// isRateLimited is isEmailRateLimited(). The first call in a window starts the window.
func isRateLimited(ctx context.Context, d *live.Deps, key string) (bool, error) {
	window := int64(3600)
	if config.Get().Local() {
		window = 120
	}
	first, err := firstInWindow.Run(ctx, d.Redis, []string{d.CachePrefix + key, d.CachePrefix + key + ":timer"}, d.Now().Unix()+window, window).Int()
	return first == 0, err
}

// claim is NotificationThrottle::claim().
func claim(ctx context.Context, d *live.Deps, subject *throttle, notification string, minutes int) (bool, error) {
	now := d.Now().UTC()
	result, err := d.DB.ExecContext(ctx, `INSERT INTO notification_throttles (notifiable_type, notifiable_id, notification, sent_at) VALUES ($1, $2, $3, $4)
 ON CONFLICT (notifiable_type, notifiable_id, notification) DO UPDATE SET sent_at = excluded.sent_at WHERE notification_throttles.sent_at < $5`,
		subject.class, subject.id, notification, now.Format(time.DateTime), now.Add(-time.Duration(minutes)*time.Minute).Format(time.DateTime))
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed == 1, err
}

// message is send() of the channel classes. It is nil when the settings are not complete.
func (n *Notification) message(channel string, s *apiwrite.Record) *handoff.Job {
	if s == nil || channel != "telegram" && !isEnabled(channel, s) {
		return nil
	}
	truthy := func(fields ...string) bool {
		return !slices.ContainsFunc(fields, func(field string) bool { return s.Text(field) == "" || s.Text(field) == "0" })
	}
	args := handoff.Args{}
	if !n.test {
		args["settings"] = s.Ref()
	} else {
		args["settings"] = nil
	}
	class := ""
	switch channel {
	case "discord":
		if !truthy("discord_webhook_url") {
			return nil
		}
		message := n.discord
		if message.Critical = message.Critical && apiwrite.Bool(s.Get("discord_ping_enabled")); apiwrite.Bool(s.Get("discord_ping_enabled")) {
			if message.Ping = phpvalue.StrTrim(s.Text("discord_ping_text")); message.Ping == "" {
				message.Ping = "@here"
			}
		}
		if message.Fields == nil {
			message.Fields = []Field{}
		}
		class, args["message"], args["webhookUrl"] = "SendMessageToDiscordJob", message, s.Get("discord_webhook_url")
	case "slack":
		if !truthy("slack_webhook_url") {
			return nil
		}
		class, args["message"], args["webhookUrl"] = "SendMessageToSlackJob", n.slack, s.Get("slack_webhook_url")
	case "telegram":
		if !truthy("telegram_token", "telegram_chat_id") || n.telegram == "" || n.telegram == "0" {
			return nil
		}
		class, args["text"], args["buttons"] = "SendMessageToTelegramJob", n.telegram, list(n.buttons)
		args["token"], args["chatId"], args["threadId"] = s.Get("telegram_token"), s.Get("telegram_chat_id"), nil
		if n.thread != "" {
			args["threadId"] = s.Get("telegram_notifications_" + n.thread + "_thread_id")
		}
	case "pushover":
		if !truthy("pushover_user_key", "pushover_api_token") {
			return nil
		}
		class, args["message"] = "SendMessageToPushoverJob", n.pushover.filled()
		args["token"], args["user"] = s.Get("pushover_api_token"), s.Get("pushover_user_key")
	case "gotify":
		if !truthy("gotify_url", "gotify_token") {
			return nil
		}
		class, args["message"] = "SendMessageToGotifyJob", n.gotify.filled()
		args["url"], args["token"] = s.Get("gotify_url"), s.Get("gotify_token")
	case "webhook":
		if !truthy("webhook_url") {
			return nil
		}
		class, args["payload"] = "SendWebhookJob", n.webhook
		args["webhookUrl"], args["authorizationHeader"] = s.Get("webhook_url"), s.Get("webhook_authorization_header")
	case "ntfy":
		if !truthy("ntfy_url", "ntfy_topic") {
			return nil
		}
		delete(args, "settings")
		card := n.ntfy.filled()
		priority := map[string]int{"success": 2, "info": 3, "warning": 4, "error": 5}[card.Level]
		if stored := s.Raw("ntfy_priority_" + card.Level + "_events"); stored != nil {
			priority = int(apiwrite.Int(stored))
		}
		card.Priority = &priority
		class, args["message"], args["ntfyUrl"], args["ntfyTopic"] = "SendMessageToNtfyJob", card, s.Get("ntfy_url"), s.Get("ntfy_topic")
		args["ntfyToken"], args["ntfyUsername"], args["ntfyPassword"] = nil, nil, nil
		switch s.Text("ntfy_auth_method") {
		case "token":
			args["ntfyToken"] = s.Get("ntfy_token")
		case "basic":
			args["ntfyUsername"], args["ntfyPassword"] = s.Get("ntfy_username"), s.Get("ntfy_password")
		}
	}
	return &handoff.Job{Class: `App\Jobs\` + class, Args: args}
}

func list(buttons []Button) []Button { return append([]Button{}, buttons...) }

// filled replaces the empty values that JSON would write as null or omit.
func (m Card) filled() Card {
	m.Buttons, m.Level = list(m.Buttons), m.level()
	return m
}
