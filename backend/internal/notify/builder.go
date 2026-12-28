package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/models"
)

// Notification holds the messages of one notification for every channel.
type Notification struct {
	event string // The event in the notification settings.
	only  string // The channel that a test selects, instead of the channels of the event.

	discord  Discord
	telegram string
	buttons  []Button
	thread   string // The part of telegram_notifications_<thread>_thread_id.
	pushover Card
	ntfy     Card
	gotify   Card
	slack    Slack
	webhook  *apiwrite.Map
	mail     Mail

	about   *subject // mailResource(): who gets the email depends on it.
	ability string   // mailAbility(). Empty is view.
	reduced *Mail    // toMailWithoutOutput()

	throttled *throttle // throttleSubject()
	minutes   int       // throttleIntervalMinutes()

	stale            bool   // shouldSend() refuses it.
	test             bool   // isTestNotification
	recipient        string // emails: the one address of a test.
	transactional    bool   // isTransactionalEmail
	asNotification   *bool  // usesNotificationSender
	personal         string // The address of a user, for TransactionalEmailChannel.
	limiter          string // The key of isEmailRateLimited(). The notification is sent once an hour.
	requiresProvider bool   // The email of a user fails without instance email settings.
}

// throttle is the record that limits how often a notification is sent.
type throttle struct {
	class string
	id    int64
}

func throttleOf[T models.Model](id int64) *throttle {
	return &throttle{apiwrite.ModelOf((*new(T)).RecordKind()).Class, id}
}

// cards sets the message of Pushover, ntfy and Gotify, and the buttons of all channels that have them.
func (n *Notification) cards(title, level, html, plain string, buttons ...Button) {
	n.buttons = buttons
	n.pushover = Card{Title: title, Message: html, Buttons: buttons, Level: level}
	n.ntfy = Card{Title: title, Message: plain, Buttons: buttons, Level: level}
	n.gotify = n.ntfy
}

// alert sets the Discord and Slack messages. The Slack color follows the Discord color.
func (n *Notification) alert(color int, discordTitle, discordText, slackTitle, slackText string) {
	n.discord = Discord{Title: discordTitle, Description: discordText, Color: color}
	n.slack = Slack{slackTitle, slackText, map[int]string{
		DiscordSuccess: SlackSuccess, DiscordWarning: SlackWarning, DiscordError: SlackError, DiscordInfo: SlackInfo,
	}[color]}
}

func (n *Notification) field(name, value string, inline ...bool) {
	n.discord.Fields = append(n.discord.Fields, Field{name, value, len(inline) > 0 && inline[0]})
}

func link(text, url string) Button { return Button{&text, &url} }

// links returns one button, or none without a URL.
func links(text, url string) []Button {
	if url == "" {
		return nil
	}
	return []Button{link(text, url)}
}

// builder reads what a notification needs. Its methods stop the notification with a panic of failure.
type builder struct {
	*apiwrite.Unit
	d        *live.Deps
	args     map[string]json.RawMessage
	base     string           // base_url()
	notified *apiwrite.Record // $notifiable
}

type failure struct{ error }

func check(err error) {
	if err != nil {
		panic(failure{err})
	}
}

// render builds the notification of one class.
func render(ctx context.Context, d *live.Deps, make func(*builder) *Notification, args map[string]json.RawMessage) (n *Notification, notified *apiwrite.Record, err error) {
	err = d.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		defer func() {
			if stopped := recover(); stopped != nil {
				failed, ok := stopped.(failure)
				if !ok {
					panic(stopped)
				}
				err = failed.error
			}
		}()
		b := &builder{Unit: u, d: d, args: args}
		settings := first[models.InstanceSettings](b, "id=0")
		if settings == nil {
			return live.ErrMissingModel
		}
		b.base = BaseURL(settings)
		b.notified = b.model("notifiable")
		notified = b.notified
		n = make(b)
		return nil
	})
	return n, notified, err
}

// read decodes an argument and reports whether it is there and not null.
func (b *builder) read(name string, value any) bool {
	raw, found := b.args[name]
	if !found || string(raw) == "null" {
		return false
	}
	check(json.Unmarshal(raw, value))
	return true
}

func (b *builder) text(name string) string {
	raw, found := b.args[name]
	if !found {
		return ""
	}
	value, err := apiwrite.Decode(raw)
	check(err)
	return apiwrite.String(value)
}

func (b *builder) flag(name string, fallback bool) bool {
	b.read(name, &fallback)
	return fallback
}

// first is one for a fixed kind.
func first[T models.Model](b *builder, where string, args ...any) *T {
	m, err := models.First[T](b.Ctx, "id", where, args...)
	check(err)
	return m
}

func (b *builder) one(kind, where string, args ...any) *apiwrite.Record {
	list, err := b.List(kind, "id", where, args...)
	check(err)
	if len(list) == 0 {
		return nil
	}
	return list[0]
}

// kindOf is the kind in internal/apiwrite of a model class name.
func kindOf(model string) string {
	var out strings.Builder
	for i, c := range model {
		if c >= 'A' && c <= 'Z' && i > 0 {
			out.WriteByte('_')
		}
		out.WriteRune(c)
	}
	return strings.ToLower(out.String())
}

// ref loads a model argument, also when it is soft-deleted, like SerializesModels.
func (b *builder) ref(ref handoff.ModelRef) *apiwrite.Record {
	list, err := b.ListTrashed(kindOf(ref.Model), "id", "id=$1", ref.ID)
	check(err)
	if len(list) == 0 {
		check(live.ErrMissingModel)
	}
	return list[0]
}

// model loads the model of an argument. It is nil when the argument is null.
func (b *builder) model(name string) *apiwrite.Record {
	var ref handoff.ModelRef
	if !b.read(name, &ref) {
		return nil
	}
	return b.ref(ref)
}

// arg is model for an argument of a fixed kind.
func arg[T models.Model](b *builder, name string) *T {
	var ref handoff.ModelRef
	if !b.read(name, &ref) {
		return nil
	}
	m, err := models.Find[T](models.WithTrashed(b.Ctx), ref.ID)
	check(err)
	if m == nil {
		check(live.ErrMissingModel)
	}
	return m
}

// subject is a record with its place in the team.
type subject struct {
	*apiwrite.Record
	owner       *apiwrite.Record // The application of a preview, or the service or application of a part of it.
	environment *models.Environment
	project     *models.Project
}

func (b *builder) subject(name string) *subject { return b.place(b.model(name)) }

func (b *builder) place(rec *apiwrite.Record) *subject {
	if rec == nil {
		return nil
	}
	s := &subject{Record: rec}
	at := rec
	switch rec.Model.Type {
	case "application_preview":
		s.owner = b.one("application", "id=$1", rec.Raw("application_id"))
		at = s.owner
	case "service_application", "service_database":
		if owner := rec.Raw("application_id"); owner != nil {
			s.owner = b.one("application", "id=$1", owner)
		} else {
			s.owner = b.one("service", "id=$1", rec.Raw("service_id"))
		}
		at = s.owner
	}
	if at != nil && at.Has("environment_id") {
		if s.environment = first[models.Environment](b, "id=$1", at.Raw("environment_id")); s.environment != nil {
			s.project = first[models.Project](b, "id=$1", s.environment.ProjectID)
		}
	}
	return s
}

// text reads a column of a record that can be missing, like data_get().
func text(rec *apiwrite.Record, field string) string {
	if rec == nil {
		return ""
	}
	return rec.Text(field)
}

func value(rec *apiwrite.Record, field string) any {
	if rec == nil {
		return nil
	}
	return rec.Get(field)
}

func (s *subject) throttle() *throttle { return &throttle{s.Model.Class, s.ID()} }

// projectName is null for a record without a project.
func (s *subject) projectName() any {
	if s.project == nil {
		return nil
	}
	return s.project.Name
}

// environmentName is null for a record without an environment.
func (s *subject) environmentName() any {
	if s.environment == nil {
		return nil
	}
	return s.environment.Name
}

func (s *subject) environmentURL(base string) string {
	project, environment := "", ""
	if s.project != nil {
		project = s.project.UUID
	}
	if s.environment != nil {
		environment = s.environment.UUID
	}
	return base + "/project/" + project + "/environment/" + environment
}

// kind is the part of the URL that names the type of a resource.
func (s *subject) kind() string {
	switch s.Model.Type {
	case "application", "application_preview":
		return "application"
	case "service", "service_application", "service_database":
		return "service"
	}
	return "database"
}

// page is the page of the resource, or of the resource that it belongs to.
func (s *subject) page(base string) string {
	at := s.Record
	if s.owner != nil {
		at = s.owner
	}
	return s.environmentURL(base) + "/" + s.kind() + "/" + text(at, "uuid")
}

func (s *subject) id() string { return s.Record.UUID() }

// nullable turns an empty text into null.
func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// firstDomain is the first domain of a list.
func firstDomain(fqdn string) string {
	first, _, _ := strings.Cut(fqdn, ",")
	return first
}

func sprint(format string, args ...any) string { return fmt.Sprintf(format, args...) }
