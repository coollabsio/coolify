package notifications

import (
	"net/http"
	"slices"
	"strconv"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/inertia"
	"app/internal/jobs/messages"
	"app/internal/outbound"
	"app/internal/phpvalue"
	"app/internal/webauth"
	"app/internal/webform"
	"app/internal/webshell"
)

// field is a field of a channel besides the switch and the events. A field without required is optional.
type field struct {
	property, label, helper string
	required                string
	wide, always            bool
	kind                    string // Empty is a password.
	autocomplete            any
	placeholder             any
	url                     bool
	notWithSwitch           bool // It is not required by the switch alone.
	checkedBySwitch         bool // The switch checks its format.
	rules                   []any
	messages                apiwrite.Messages
}

// extra is another value of the page. A secret one reaches only users who can update the settings.
type extra struct {
	property    string
	rules       string
	secret      bool
	flag, whole bool
}

type channel struct {
	key, name, description string
	fields                 []field
	extras                 []extra
}

const credential = `nullable|string|max:255`

var channels = []channel{
	{"discord", "Discord", "Send team notifications to a Discord channel through an incoming webhook.", []field{
		{property: "discordWebhookUrl", label: "Webhook URL", helper: "Create an incoming webhook in your Discord server settings.", wide: true, url: true, required: "Discord Webhook URL is required."},
	}, []extra{{property: "discordPingEnabled", rules: "boolean", flag: true}, {property: "discordPingText", rules: "nullable|string|max:500"}}},
	{"telegram", "Telegram", "Deliver team notifications through a Telegram bot and chat.", []field{
		{property: "telegramToken", label: "Bot API token", helper: "Create a bot with BotFather to obtain this token.", autocomplete: "new-password", required: "Telegram Token is required."},
		{property: "telegramChatId", label: "Chat ID", helper: "Add the bot to your chat, then enter that chat ID.", autocomplete: "new-password", required: "Telegram Chat ID is required."},
	}, nil},
	{"slack", "Slack", "Send team notifications to Slack through an incoming webhook.", []field{
		{property: "slackWebhookUrl", label: "Webhook URL", helper: "Create an incoming webhook in your Slack app settings.", wide: true, url: true, required: "Slack Webhook URL is required."},
	}, nil},
	{"pushover", "Pushover", "Deliver team alerts through your Pushover application.", []field{
		{property: "pushoverUserKey", label: "User key", helper: "Find this in the Pushover dashboard.", required: "Pushover User Key is required."},
		{property: "pushoverApiToken", label: "API token", helper: "Create an application in Pushover to generate this token.", required: "Pushover API Token is required."},
	}, nil},
	{"ntfy", "Ntfy", "Publish team alerts to a topic on ntfy.sh or your own ntfy server.", []field{
		{property: "ntfyUrl", label: "Server URL", helper: "Use https://ntfy.sh or the URL of your own ntfy server. A server on a private network must be allowed in Settings → Advanced.", kind: "text",
			placeholder: "https://ntfy.sh", url: true, notWithSwitch: true, checkedBySwitch: true, always: true, required: "Ntfy Server URL is required."},
		{property: "ntfyTopic", label: "Topic", helper: "Letters, numbers, hyphens, and underscores. On a public server, anyone who knows the topic can read it, so pick one that is hard to guess.",
			autocomplete: "new-password", placeholder: "coolify-alerts", rules: []any{"max:64", `regex:/\A[a-zA-Z0-9_-]+\z/`}, notWithSwitch: true, checkedBySwitch: true, always: true,
			required: "Ntfy Topic is required.", messages: apiwrite.Messages{"regex": "Ntfy Topic may only contain letters, numbers, hyphens, and underscores."}},
	}, []extra{
		{property: "ntfyAuthMethod", rules: "string|in:none,token,basic"}, {property: "ntfyToken", rules: credential, secret: true}, {property: "ntfyUsername", rules: credential, secret: true},
		{property: "ntfyPassword", rules: credential, secret: true}, {property: "ntfyPrioritySuccessEvents", rules: "integer|min:1|max:5", whole: true},
		{property: "ntfyPriorityInfoEvents", rules: "integer|min:1|max:5", whole: true}, {property: "ntfyPriorityWarningEvents", rules: "integer|min:1|max:5", whole: true},
		{property: "ntfyPriorityErrorEvents", rules: "integer|min:1|max:5", whole: true},
	}},
	{"gotify", "Gotify", "Deliver team alerts through your self-hosted Gotify server.", []field{
		{property: "gotifyUrl", label: "Server URL", helper: "e.g. https://gotify.example.com", kind: "text", url: true, required: "Gotify Server URL is required."},
		{property: "gotifyToken", label: "Application token", helper: "Create an application in your Gotify server to generate this token.", required: "Gotify Application Token is required."},
	}, nil},
	{"webhook", "Webhook", "Send JSON event payloads to your own HTTP endpoint.", []field{
		{property: "webhookUrl", label: "Webhook URL", helper: "Coolify sends POST requests to this HTTP or HTTPS endpoint.", wide: true, url: true, required: "Webhook URL is required."},
		{property: "webhookAuthorizationHeader", label: "Authorization Header", helper: "Optional. Coolify sends this value in the Authorization header of each request, for example: Bearer your-token.",
			wide: true, placeholder: "Bearer your-token", notWithSwitch: true, rules: []any{"max:4096", `not_regex:/[\r\n]/`}},
	}, nil},
}

func channelOf(key string) channel {
	return channels[slices.IndexFunc(channels, func(ch channel) bool { return ch.key == key })]
}

// Channel is the handler of the page of a channel.
func Channel(key string) webauth.Handler {
	channel := channelOf(key)
	return func(c *webauth.Context) (*webauth.Response, error) { return channel.show(c, nil) }
}

func (ch channel) enabled() string { return ch.key + "Enabled" }

// threads are the topic ID properties of the Telegram events.
func (ch channel) threads() (properties []inertia.Prop) {
	if ch.key != "telegram" {
		return nil
	}
	for _, group := range groups {
		for _, event := range group.events {
			properties = append(properties, inertia.Prop{Name: event.key, Value: "telegramNotifications" + phpvalue.UCFirst(event.key) + "ThreadId"})
		}
	}
	return properties
}

func (f field) format(c *webauth.Context) []any {
	if f.url {
		return append([]any{apiwrite.SafeURL(c, c.App.Write.HTTP, outbound.Rule{}, c.RouteURL("settings.advanced"))}, f.rules...)
	}
	return append([]any{"string"}, f.rules...)
}

func (ch channel) rules(c *webauth.Context) []apiwrite.FieldRules {
	rules := []apiwrite.FieldRules{apiwrite.F(ch.enabled(), "boolean")}
	for _, f := range ch.fields {
		var all []any
		if !f.notWithSwitch {
			all = append(all, "required_if:"+ch.enabled()+",true")
		}
		rules = append(rules, apiwrite.F(f.property, append(append(all, "nullable"), f.format(c)...)...))
	}
	for _, e := range ch.extras {
		all := []any{e.rules}
		if e.secret {
			all = append(all, `not_regex:/[\x00-\x1F\x7F]/`)
		}
		rules = append(rules, apiwrite.F(e.property, all...))
	}
	for _, property := range eventProperties(ch.key) {
		rules = append(rules, apiwrite.F(property, "boolean"))
	}
	for _, thread := range ch.threads() {
		rule := "nullable|string"
		if thread.Name == "restartLimitReached" || thread.Name == "imageVulnerabilities" {
			rule += "|max:255"
		}
		rules = append(rules, apiwrite.F(thread.Value.(string), rule))
	}
	return rules
}

// submitted is the form of the request with only the fields of the channel.
func (ch channel) submitted(c *webauth.Context) *apiwrite.Map {
	in, form := c.Form(), apiwrite.M()
	for _, rule := range ch.rules(c) {
		form.Set(rule.Name, emptyToNil(in.Get(rule.Name)))
	}
	return form
}

func (ch channel) saved(c *webauth.Context, settings *apiwrite.Record) *apiwrite.Map {
	secret := func(property string) any {
		if c.Team.Admin() {
			return settings.Get(column(property))
		}
		return nil
	}
	form := apiwrite.M(ch.enabled(), apiwrite.Bool(settings.Get(ch.key+"_enabled")))
	for _, f := range ch.fields {
		form.Set(f.property, secret(f.property))
	}
	for _, e := range ch.extras {
		value := settings.Get(column(e.property))
		switch {
		case e.secret:
			value = secret(e.property)
		case e.flag:
			value = apiwrite.Bool(value)
		case e.whole:
			value = apiwrite.Int(value)
		case e.property == "ntfyAuthMethod" && value == nil:
			value = "basic"
		}
		form.Set(e.property, value)
	}
	for _, thread := range ch.threads() {
		form.Set(thread.Value.(string), secret(thread.Value.(string)))
	}
	return form
}

// show renders the page. The form is that of the request, or nil for the saved settings. The events are always the saved ones.
func (ch channel) show(c *webauth.Context, form *apiwrite.Map) (*webauth.Response, error) {
	var events []any
	err := read(c, ch.key, func(_ *apiwrite.Unit, settings *apiwrite.Record) error {
		if form == nil {
			form = ch.saved(c, settings)
		}
		for _, property := range eventProperties(ch.key) {
			form.Set(property, apiwrite.Bool(settings.Get(column(property))))
		}
		events = eventGroups(settings, ch.key)
		return nil
	})
	if err != nil {
		return nil, err
	}
	fields := []any{}
	for _, f := range ch.fields {
		kind := f.kind
		if kind == "" {
			kind = "password"
		}
		fields = append(fields, inertia.P("property", f.property, "label", f.label, "helper", f.helper, "wide", f.wide, "autocomplete", f.autocomplete, "type", kind,
			"placeholder", f.placeholder, "required", f.required != "", "alwaysRequired", f.always))
	}
	url := func(action string) string { return c.Path("notifications.channel."+action, "channel", ch.key) }
	urls := inertia.P("save", url("save"), "enabled", url("enabled"), "event", url("event"), "test", url("test"), "ping", nil)
	if ch.key == "discord" {
		urls = urls.With("ping", c.Path("notifications.discord.ping"))
	}
	search, err := searchItems(c)
	if err != nil {
		return nil, err
	}
	return c.Render("Notifications/Channel", inertia.P(
		"title", ch.name+" Notifications | Coolify", "channel", ch.key, "name", ch.name, "description", ch.description, "enabledProperty", ch.enabled(),
		"fields", fields, "form", form, "eventGroups", events, "threadProperties", inertia.Props(ch.threads()), "canUpdate", c.Team.Admin(), "canSendTest", c.Team.Admin(),
		"searchItems", search, "urls", urls,
	))
}

// action answers a form of the page. fn changes the settings with the form, and undo restores the control that failed.
func (ch channel) action(c *webauth.Context, form *apiwrite.Map, fn func(u *apiwrite.Unit, settings *apiwrite.Record) error, undo func(saved *apiwrite.Record)) (*webauth.Response, error) {
	var before *apiwrite.Record
	err := change(c, ch.key, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		var err error
		if before, err = u.Load(ch.key+"_notification_settings", "team_id=$1", c.Team.ID); err != nil {
			return err
		}
		return fn(u, settings)
	})
	if err == nil {
		_, err = c.SwitchTeam(c.Team.ID)
	}
	if err != nil {
		text, ok := webform.CommandErrorText(err)
		if !ok {
			return nil, err
		}
		if undo != nil {
			undo(before)
		}
		webshell.FlashToast(c, webshell.Toast("error", text))
	} else {
		webshell.FlashToast(c, webshell.Toast("success", "Settings saved."))
	}
	c.RenderAs(c.Path("notifications." + ch.key))
	return ch.show(c, form)
}

// store validates every field and saves the settings.
func (ch channel) store(c *webauth.Context, u *apiwrite.Unit, settings *apiwrite.Record, form *apiwrite.Map) error {
	rules := ch.rules(c)
	if err := webform.Refused(apiwrite.Input{Map: form}.Validate(nil, rules...)); err != nil {
		return err
	}
	for _, rule := range rules {
		if err := settings.Set(column(rule.Name), form.Get(rule.Name)); err != nil {
			return err
		}
	}
	if ch.key == "ntfy" {
		unused := map[string][]string{"token": {"ntfy_username", "ntfy_password"}, "basic": {"ntfy_token"}}
		columns, known := unused[settings.Text("ntfy_auth_method")]
		if !known {
			columns = []string{"ntfy_token", "ntfy_username", "ntfy_password"}
		}
		for _, name := range columns {
			if err := settings.Set(name, nil); err != nil {
				return err
			}
		}
	}
	return save(c, u, settings, ch.key)
}

func SaveChannel(c *webauth.Context) (*webauth.Response, error) {
	ch := channelOf(c.Params["channel"])
	form := ch.submitted(c)
	return ch.action(c, form, func(u *apiwrite.Unit, settings *apiwrite.Record) error { return ch.store(c, u, settings, form) }, nil)
}

// ToggleChannel is the button that turns the channel on or off. Its fields are required in both directions.
func ToggleChannel(c *webauth.Context) (*webauth.Response, error) {
	ch := channelOf(c.Params["channel"])
	form := ch.submitted(c)
	return ch.action(c, form, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		var rules []apiwrite.FieldRules
		messages := apiwrite.Messages{}
		for _, f := range ch.fields {
			if f.required == "" {
				continue
			}
			all := []any{"required"}
			if f.checkedBySwitch {
				all = append(all, f.format(c)...)
			}
			rules = append(rules, apiwrite.F(f.property, all...))
			messages[f.property+".required"] = f.required
			for rule, message := range f.messages {
				messages[f.property+"."+rule] = message
			}
		}
		if err := webform.Refused(apiwrite.Input{Map: form}.Validate(messages, rules...)); err != nil {
			return err
		}
		return ch.store(c, u, settings, form)
	}, func(saved *apiwrite.Record) { form.Set(ch.enabled(), apiwrite.Bool(saved.Get(ch.key+"_enabled"))) })
}

func TogglePing(c *webauth.Context) (*webauth.Response, error) {
	const property = "discordPingEnabled"
	ch := channelOf("discord")
	form := ch.submitted(c)
	return ch.action(c, form, func(u *apiwrite.Unit, settings *apiwrite.Record) error {
		if err := webform.Refused(apiwrite.Input{Map: form}.Validate(nil, apiwrite.F(property, "required"))); err != nil {
			return err
		}
		return ch.store(c, u, settings, form)
	}, func(saved *apiwrite.Record) { form.Set(property, apiwrite.Bool(saved.Get(column(property)))) })
}

func ToggleChannelEvent(c *webauth.Context) (*webauth.Response, error) {
	ch := channelOf(c.Params["channel"])
	property, err := toggledEvent(c, ch.key)
	if err != nil {
		return nil, err
	}
	form := ch.submitted(c)
	form.Set(property, !apiwrite.Bool(form.Get(property)))
	return ch.action(c, form, func(u *apiwrite.Unit, settings *apiwrite.Record) error { return ch.store(c, u, settings, form) }, nil)
}

// toggledEvent is the event of the request. The user is checked first.
func toggledEvent(c *webauth.Context, channel string) (string, error) {
	property, _ := c.Form().Get("property").(string)
	return property, change(c, channel, func(*apiwrite.Unit, *apiwrite.Record) error {
		if !slices.Contains(eventProperties(channel), property) {
			return &webauth.Abort{Status: http.StatusNotFound}
		}
		return nil
	})
}

// TestChannel is SendTestNotification: one test in 10 seconds for each team and channel, with the saved settings.
func TestChannel(c *webauth.Context) (*webauth.Response, error) {
	ch := channelOf(c.Params["channel"])
	var token, chat string
	err := change(c, ch.key, func(_ *apiwrite.Unit, settings *apiwrite.Record) error {
		if ch.key == "telegram" {
			token, chat = settings.Text("telegram_token"), settings.Text("telegram_chat_id")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	c.RenderAs(c.Path("notifications." + ch.key))
	rejected := ""
	allowed, err := c.Attempt("test-notification:"+ch.key+":"+strconv.FormatInt(c.Team.ID, 10), 1, 10, func() error {
		if ch.key != "telegram" {
			return c.Write(func(u *apiwrite.Unit) error {
				u.Dispatch(handoff.Job{Class: handoff.Notifications + "Test", Args: handoff.Args{
					"notifiable": handoff.Model("Team", c.Team.ID), "emails": nil, "channel": ch.key, "ping": false,
				}})
				return nil
			})
		}
		response, err := messages.TestTelegram(c, webshell.Jobs(c), c.Team.ID, token, chat)
		if err != nil {
			return webauth.Refusal(err.Error())
		}
		switch {
		case response.Status < 400:
		case response.Status == http.StatusUnauthorized || response.Status == http.StatusNotFound:
			rejected = "The Bot API token is not valid. Copy it again from @BotFather."
		default:
			rejected = response.String("description", "HTTP "+strconv.Itoa(response.Status))
		}
		return nil
	})
	if err == nil && !allowed {
		err = webauth.Refusal("Too many test notifications. Wait a few seconds and try again.")
	}
	text, shown := "", false
	if err != nil {
		if text, shown = webform.CommandErrorText(err); !shown {
			return nil, err
		}
	}
	switch {
	case shown:
		webshell.FlashToast(c, webshell.Toast("error", text))
	case rejected != "":
		webshell.FlashToast(c, webshell.TitledToast("error", "Telegram rejected the test notification.", phpvalue.EscapeHTML(rejected)))
	default:
		webshell.FlashToast(c, webshell.Toast("success", "Test notification sent."))
	}
	return ch.show(c, ch.submitted(c))
}
